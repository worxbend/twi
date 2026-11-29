package app

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// channelPickerKeyHint names the key that opens the picker. It appears in
	// the empty state, the help strip, and the picker's own header, so the
	// three can never drift apart.
	channelPickerKeyHint = "space c"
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
	// filterList holds the typed query and the highlighted row, shared with
	// the other searchable overlays so they cannot drift apart.
	filterList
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
	channels []broadcast.FollowedChannel
	err      error
}

// openChannelPicker opens the overlay and, the first time it is used in a
// session, kicks off the follow-list fetch. The list is cached for the rest
// of the session: follows change rarely, and re-fetching on every open would
// make the picker feel slow for no benefit.
func (m *shellModel) openChannelPicker() tea.Cmd {
	if m.overlays.active == overlayChannels {
		m.closeOverlay(overlayChannels)
		return nil
	}
	m.openOverlay(overlayChannels)
	m.overlays.channelPicker = channelPickerState{}
	return m.scheduleFollowedChannelsLookup()
}

// scheduleFollowedChannelsLookup fetches the follow list once per session.
// A missing lookup (no credentials) or a failed request is not an error the
// user has to act on: the picker still lists open and configured channels
// and accepts any typed name, so the failure is reported inline and the
// request is not retried on every open.
func (m *shellModel) scheduleFollowedChannelsLookup() tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureFollowedChannels) || m.followedChannelsRequested {
		return nil
	}
	m.followedChannelsRequested = true
	m.overlays.channelPicker.loading = true
	return helixCommand(m.lifetimeContext(), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		channels, err := session.FollowedChannels(ctx)
		return followedChannelsResolvedMsg{channels: channels, err: err}
	})
}

func (m *shellModel) applyFollowedChannels(msg followedChannelsResolvedMsg) {
	m.overlays.channelPicker.loading = false
	if msg.err != nil {
		// Tokens issued before user:read:follows existed land here; say so
		// rather than leaving an unexplained short list.
		m.overlays.channelPicker.err = helixUserMessage(msg.err, "follow list unavailable (run `twi login` to grant user:read:follows)")
		return
	}
	m.overlays.channelPicker.err = ""
	m.followedChannelList = msg.channels
	// Sorted once here rather than on every channelPickerEntries call: the
	// list changes only when this message arrives, while the entries are
	// rebuilt on every keystroke and render.
	slices.SortStableFunc(m.followedChannelList, func(a, b broadcast.FollowedChannel) int {
		return strings.Compare(strings.ToLower(a.BroadcasterLogin), strings.ToLower(b.BroadcasterLogin))
	})
	m.clampChannelPickerSelection()
}

func (m shellModel) handleChannelPickerKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeOverlay(overlayChannels)
		return m, nil
	case "enter":
		return m.commitChannelPickerSelection()
	}
	// The rest are the keys every searchable overlay shares. Space is one of
	// them here: display names can contain spaces even though logins cannot,
	// so it types rather than acting as the leader key.
	//
	// Note that, unlike the command palette, this picker does not re-clamp the
	// highlight afterwards. That is what it has always done, and changing it
	// would change what the user sees; see
	// TestChannelPickerLeavesAnOutOfRangeSelectionAlone.
	handleFilterListKey(msg, &m.overlays.channelPicker.filterList, len(m.channelPickerEntries()))
	return m, nil
}

// pasteIntoChannelPicker adds pasted text to the typed channel name.
func pasteIntoChannelPicker(m shellModel, text string) (shellModel, tea.Cmd) {
	m.overlays.channelPicker.insert([]rune(text))
	return m, nil
}

// clampChannelPickerSelection pulls the highlight back into range after the
// follow list arrives and lengthens (or, on a failed retry, shortens) the row
// list underneath it.
func (m *shellModel) clampChannelPickerSelection() {
	m.overlays.channelPicker.clamp(len(m.channelPickerEntries()))
}

// commitChannelPickerSelection opens the highlighted channel (or closes an
// already-open one, so the picker doubles as a switcher) and dismisses the
// overlay.
func (m shellModel) commitChannelPickerSelection() (shellModel, tea.Cmd) {
	entries := m.channelPickerEntries()
	index := m.overlays.channelPicker.selected
	if index < 0 || index >= len(entries) {
		m.closeOverlay(overlayChannels)
		return m, nil
	}
	login := entries[index].login
	m.closeOverlay(overlayChannels)
	return m.openChannel(login)
}

// channelPickerEntries builds the filtered, ordered row list: open channels
// first (they are the switch targets), then followed channels, then the
// literal typed name when it matches nothing already listed.
func (m shellModel) channelPickerEntries() []channelPickerEntry {
	query := strings.ToLower(strings.TrimSpace(m.overlays.channelPicker.query))
	query = strings.TrimPrefix(query, "#")

	entries := make([]channelPickerEntry, 0, len(m.followedChannelList)+len(m.channels.channelNames())+1)
	seen := make(map[string]bool)
	add := func(entry channelPickerEntry) {
		key := twitch.ChannelKey(entry.login)
		if key == "" || seen[key] {
			return
		}
		if query != "" && !strings.Contains(strings.ToLower(entry.login), query) &&
			!strings.Contains(strings.ToLower(entry.display), query) {
			return
		}
		seen[key] = true
		entries = append(entries, entry)
	}

	// Open channels borrow the follow list's display name when it is known, so
	// a query matching only the display name still surfaces the open row
	// first (with its "open" label) instead of the lower-priority follow row.
	displayNames := make(map[string]string, len(m.followedChannelList))
	for _, channel := range m.followedChannelList {
		displayNames[twitch.ChannelKey(channel.BroadcasterLogin)] = channel.BroadcasterName
	}
	for _, name := range m.channels.channelNames() {
		display := name
		if followed := displayNames[twitch.ChannelKey(name)]; followed != "" {
			display = followed
		}
		add(channelPickerEntry{login: name, display: display, open: true})
	}
	for _, channel := range m.followedChannelList {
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

	// The literal row goes last and only when the typed name is not already
	// listed: enter should default to the best real match, not to a partial
	// name that happens to be a prefix of one.
	if query != "" && !seen[twitch.ChannelKey(query)] {
		entries = append(entries, channelPickerEntry{login: query, display: query, literal: true})
	}
	return entries
}

func (m shellModel) channelPickerView(layout shellLayout) string {
	return m.renderOverlayPane(overlayPaneSpec{
		icon:   "📡",
		title:  "Open Channel",
		accent: m.theme.Success,
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			lines := m.channelPickerLines(width, height)
			selectedLine := pickerSelectedLine(m.overlays.channelPicker.selected, len(m.channelPickerEntries()), height)
			return m.stylePickerLines(lines, width, selectedLine)
		},
	})
}

func (m shellModel) channelPickerLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	header := " Open channel (enter=open, esc=cancel)"
	switch {
	case m.overlays.channelPicker.loading:
		header = " Open channel: loading follows..."
	case m.overlays.channelPicker.err != "":
		header = " Open channel: " + m.overlays.channelPicker.err
	case m.overlays.channelPicker.query != "":
		header = " Open channel: " + m.overlays.channelPicker.query
	}
	lines := []string{termtext.Fit(header, width)}
	if height == 1 {
		return lines
	}

	entries := m.channelPickerEntries()
	start, selected := pickerWindow(m.overlays.channelPicker.selected, len(entries), height)
	for i := start; i < len(entries) && len(lines) < height; i++ {
		prefix := "  "
		if i == selected {
			prefix = "> "
		}
		lines = append(lines, termtext.Fit(prefix+channelPickerEntryLabel(entries[i]), width))
	}
	for len(lines) < height {
		lines = append(lines, termtext.Fit("", width))
	}
	return lines[:height]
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
