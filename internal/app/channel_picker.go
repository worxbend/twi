package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// channelPickerKeyHint names the key that opens the picker, the leader
	// chord handleLeaderKey dispatches. The empty chat state, the no-channel
	// notice, the command palette and the sidebar's footer share it; the
	// footer reads its wording from widget.KeyBindings by this name. The
	// picker header does not: it always shows the prompt and the typed query.
	channelPickerKeyHint = "space " + string(leaderChannelPickerRune)
	// channelPickerTallHeight is two rows taller than the other strips: the
	// picker lists channels rather than a few commands, so it takes the extra
	// rows where the terminal can spare them.
	channelPickerTallHeight = overlayTallHeight + 2
)

// channelPickerState drives the /channels overlay: a searchable list of
// channels to open. Unlike the category picker there is no per-keystroke
// Twitch search - the follow list is fetched once per session and filtered
// locally, and any name can be typed even if it is not followed.
type channelPickerState struct {
	// widget.FilterList holds the typed query and the highlighted row,
	// shared with the other searchable overlays so they cannot drift apart.
	widget.FilterList
	loading bool
	err     string
}

// channelPickerEntry is one row in the picker. Entries come from three
// sources, in this order: channels already open, the user's follow list, and
// a synthetic "open exactly what was typed" row for anything else.
type channelPickerEntry struct {
	login    string
	display  string
	open     bool
	followed bool
	// literal marks the synthetic row offering the typed name verbatim, so
	// an unfollowed channel is still one keystroke away.
	literal bool
}

type followedChannelsResolvedMsg struct {
	follows broadcast.FollowedChannelList
	err     error
}

// openChannelPicker opens the overlay and, the first time it is used in a
// session, kicks off the follow-list fetch. The list is cached for the rest
// of the session: follows change rarely, and re-fetching on every open would
// make the picker feel slow for no benefit.
func openChannelPicker(m *shellModel) tea.Cmd {
	if m.overlays.active == overlayChannels {
		closeOverlay(m, overlayChannels)
		return nil
	}
	openOverlay(m, overlayChannels)
	m.overlays.channelPicker = channelPickerState{}
	return scheduleFollowedChannelsLookup(m)
}

// scheduleFollowedChannelsLookup fetches the follow list once per session.
// A missing lookup (no credentials) or a failed request is not an error the
// user has to act on: the picker still lists open and configured channels
// and accepts any typed name, so the failure is reported inline. A failed
// request is retried on the next open, not while the picker stays open, so
// fixing the cause (`twi login`) needs no restart.
func scheduleFollowedChannelsLookup(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureFollowedChannels) || m.followedChannelsRequested {
		return nil
	}
	m.followedChannelsRequested = true
	m.overlays.channelPicker.loading = true
	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		follows, err := session.FollowedChannels(ctx)
		return followedChannelsResolvedMsg{follows: follows, err: err}
	})
}

func applyFollowedChannels(m *shellModel, msg followedChannelsResolvedMsg) {
	m.overlays.channelPicker.loading = false
	if msg.err != nil {
		// Tokens issued before user:read:follows existed land here; say so
		// rather than leaving an unexplained short list.
		m.overlays.channelPicker.err = widget.HelixUserMessage(msg.err, "follow list unavailable (run `twi login` to grant user:read:follows)")
		m.followedChannelsRequested = false
		return
	}
	m.overlays.channelPicker.err = ""
	m.followedChannels = msg.follows
	// Sorted once here rather than on every channelPickerEntries call: the
	// list changes only when this message arrives, while the entries are
	// rebuilt on every keystroke and render.
	slices.SortStableFunc(m.followedChannels.Channels, func(a, b broadcast.FollowedChannel) int {
		return strings.Compare(strings.ToLower(a.BroadcasterLogin), strings.ToLower(b.BroadcasterLogin))
	})
	clampChannelPickerSelection(m)
}

func handleChannelPickerKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		closeOverlay(m, overlayChannels)
		return nil
	case "enter":
		return commitChannelPickerSelection(m)
	}
	// The rest are the keys every searchable overlay shares. Space is one of
	// them here: display names can contain spaces even though logins cannot,
	// so it types rather than acting as the leader key.
	picker := &m.overlays.channelPicker
	page := chrome.FilterListPage(m.layout().overlay.contentHeight, chrome.FilterListHeaderRows(picker.status(m.followedChannels)))
	widget.HandleFilterListKey(msg, &picker.FilterList, func() int { return len(channelPickerEntries(*m)) }, page)
	return nil
}

// pasteIntoChannelPicker adds pasted text to the typed channel name.
func pasteIntoChannelPicker(m *shellModel, text string) tea.Cmd {
	m.overlays.channelPicker.Paste(text, func() int { return len(channelPickerEntries(*m)) })
	return nil
}

// clampChannelPickerSelection pulls the highlight back into range after the
// follow list arrives and lengthens (or, on a failed retry, shortens) the row
// list underneath it.
func clampChannelPickerSelection(m *shellModel) {
	m.overlays.channelPicker.Clamp(len(channelPickerEntries(*m)))
}

// commitChannelPickerSelection opens the highlighted channel (or closes an
// already-open one, so the picker doubles as a switcher) and dismisses the
// overlay. With no rows to open it only dismisses.
func commitChannelPickerSelection(m *shellModel) tea.Cmd {
	entries := channelPickerEntries(*m)
	if len(entries) == 0 {
		closeOverlay(m, overlayChannels)
		return nil
	}
	login := entries[widget.DrawnSelection(m.overlays.channelPicker.Selected, len(entries))].login
	closeOverlay(m, overlayChannels)
	return openChannel(m, login)
}

// channelPickerEntries builds the filtered, ranked row list: open channels,
// then followed channels, then configured defaults, ranked by exact > prefix >
// word start > substring (preserving open > followed > default on ties), with
// the literal typed name last when it matches nothing already listed.
func channelPickerEntries(m shellModel) []channelPickerEntry {
	query := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m.overlays.channelPicker.Query)), "#")
	q := widget.NewMatchQuery(query)

	open := m.channels.channelNames()
	follows := m.followedChannels.Channels
	entries := make([]channelPickerEntry, 0, len(follows)+len(open)+len(m.settings.identity.Channels)+1)
	seen := make(map[string]bool, cap(entries))
	add := func(entry channelPickerEntry) {
		key := twitch.ChannelKey(entry.login)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		entries = append(entries, entry)
	}

	// Open channels borrow the follow list's display name when it is known, so
	// a query matching only the display name still surfaces the open row
	// first (with its "open" label) instead of the lower-priority follow row.
	displays := openDisplayNames(open, follows)
	for i, name := range open {
		add(channelPickerEntry{login: name, display: cmp.Or(displays[i], name), open: true})
	}
	for _, channel := range follows {
		add(channelPickerEntry{
			login:    channel.BroadcasterLogin,
			display:  channel.BroadcasterName,
			followed: true,
		})
	}
	// The configured defaults are worth offering even after being closed:
	// they are the channels this install is set up for.
	for _, name := range m.settings.identity.Channels {
		add(channelPickerEntry{login: name, display: name})
	}
	if !q.Empty() {
		entries = widget.RankBy(entries, func(entry channelPickerEntry) widget.MatchTier {
			return q.MatchAny(entry.login, entry.display)
		})
	}

	// The literal row goes last and only when the typed name is not already
	// listed: enter should default to the best real match, not to a partial
	// name that happens to be a prefix of one.
	if query != "" && !seen[twitch.ChannelKey(query)] {
		entries = append(entries, channelPickerEntry{login: query, display: query, literal: true})
	}
	return entries
}

// openDisplayNames is the display name the last follow-list entry for each
// open channel carries, or "", from one walk over the follow list.
func openDisplayNames(open []string, follows []broadcast.FollowedChannel) []string {
	keys, names := make([]string, len(open)), make([]string, len(open))
	for i, name := range open {
		keys[i] = twitch.ChannelKey(name)
	}
	for _, channel := range follows {
		if i := slices.Index(keys, twitch.ChannelKey(channel.BroadcasterLogin)); i >= 0 {
			names[i] = channel.BroadcasterName
		}
	}
	return names
}

func channelPickerView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   chrome.PaneIcon(chrome.PaneChannels),
		title:  "Open Channel",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return chrome.StylePickerLines(tokens(m), channelPickerRows(m, width, height), width)
		},
	})
}

func channelPickerRows(m shellModel, width, height int) chrome.FilterListRows {
	picker := m.overlays.channelPicker
	entries := channelPickerEntries(m)
	view := chrome.FilterListView{
		Query:       picker.Query,
		Placeholder: "channel name",
		Count:       widget.Count(len(entries), "channel", "channels"),
		Status:      picker.status(m.followedChannels),
		Labels:      make([]string, len(entries)),
		Selected:    picker.Selected,
		// Any typed name gets a row of its own, so the list is empty only
		// before anything is typed.
		Empty: "no open or followed channels - type a name",
	}
	// Only the drawn labels are formatted: the follow list can be long.
	start, end := view.LabelWindow(len(entries), height)
	for i := start; i < end; i++ {
		view.Labels[i] = channelPickerEntryLabel(entries[i])
	}
	return view.Rows(width, height)
}

// status is the note the picker draws under its header while the follow list
// loads, after it failed, or when follows holds only part of the list, so the
// typed query stays in the header. follows lives on the model, not here: the
// list is cached for the session while this state resets on every open.
func (s channelPickerState) status(follows broadcast.FollowedChannelList) string {
	switch {
	case s.loading:
		return "loading follows..."
	case s.err != "":
		return s.err
	case follows.Partial:
		return fmt.Sprintf("showing first %d followed channels", len(follows.Channels))
	}
	return ""
}

func channelPickerEntryLabel(entry channelPickerEntry) string {
	label := "#" + entry.login
	if entry.display != "" && !strings.EqualFold(entry.display, entry.login) {
		label += " (" + entry.display + ")"
	}
	switch {
	case entry.open:
		label += " · open"
	case entry.followed:
		label += " · followed"
	case entry.literal:
		label += " · open by name"
	}
	return label
}
