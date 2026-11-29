package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

type broadcasterIDResolvedMsg struct {
	channel string
	userID  string
}

type emoteIndexResolvedMsg struct {
	channel string
	entries []assets.EmoteEntry
	err     error
}

// scheduleBroadcasterIDLookup resolves the active channel's broadcaster user
// ID via the broadcast session's user lookup, so channel-specific emote
// lookup (which Twitch Helix keys by broadcaster ID, not login) needs no
// separate credential plumbing. A missing/failed lookup just means emote
// search falls back to global emotes only.
func scheduleBroadcasterIDLookup(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureUsers) {
		return nil
	}
	channel := activeChannelName(*m)
	state := m.channels.ensure(channel)
	if state == nil || state.broadcaster.id != "" || state.broadcaster.requested {
		return nil
	}
	state.broadcaster.requested = true
	key := twitch.ChannelKey(channel)
	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		// An unresolved channel leaves userID empty, which the apply step
		// ignores; the error itself is not surfaced.
		userID, _ := session.UserID(ctx, channel)
		return broadcasterIDResolvedMsg{channel: key, userID: userID}
	})
}

func applyBroadcasterIDResult(m *shellModel, msg broadcasterIDResolvedMsg) {
	if msg.userID == "" {
		return
	}
	if state, ok := m.channels.states[msg.channel]; ok && state != nil {
		state.broadcaster.id = msg.userID
	}
}

// scheduleEmoteIndexLookup fetches the active channel's searchable emote set
// (global + channel-specific) once per channel; the EmoteIndex itself
// handles TTL-based refresh, so this only needs to guard against re-issuing
// a redundant in-flight request for a channel already resolved this session.
func scheduleEmoteIndexLookup(m *shellModel) tea.Cmd {
	if m.emotes.emoteIndex == nil {
		return nil
	}
	channel := activeChannelName(*m)
	key := twitch.ChannelKey(channel)
	if _, ok := m.emotes.emoteEntries[key]; ok {
		return nil
	}
	if m.emotes.emoteEntriesRequested == nil {
		m.emotes.emoteEntriesRequested = make(map[string]bool)
	}
	if m.emotes.emoteEntriesRequested[key] {
		return nil
	}
	m.emotes.emoteEntriesRequested[key] = true
	broadcasterID := activeChannelState(*m).broadcaster.id
	index := m.emotes.emoteIndex
	lifetime := lifetimeContext(*m)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()

		entries, err := index.Load(ctx, broadcasterID)
		return emoteIndexResolvedMsg{channel: key, entries: entries, err: err}
	}
}

func applyEmoteIndexResult(m *shellModel, msg emoteIndexResolvedMsg) {
	if msg.err != nil {
		delete(m.emotes.emoteEntriesRequested, msg.channel)
		return
	}
	activeChannel := msg.channel == twitch.ChannelKey(activeChannelName(*m))
	pickerSelection := ""
	if activeChannel {
		pickerSelection = selectedEmoteName(visibleEmotePickerEntries(*m), m.overlays.emotePicker.selected)
	}
	if m.emotes.emoteEntries == nil {
		m.emotes.emoteEntries = make(map[string][]assets.EmoteEntry)
	}
	m.emotes.emoteEntries[msg.channel] = msg.entries
	if activeChannel {
		m.overlays.emotePicker.selected = emoteIndexByName(visibleEmotePickerEntries(*m), pickerSelection, m.overlays.emotePicker.selected)
	}
}

func selectedEmoteName(entries []assets.EmoteEntry, selected int) string {
	if selected < 0 || selected >= len(entries) {
		return ""
	}
	return entries[selected].Name
}

func emoteIndexByName(entries []assets.EmoteEntry, name string, fallback int) int {
	if name != "" {
		for index, entry := range entries {
			if entry.Name == name {
				return index
			}
		}
	}
	if len(entries) == 0 {
		return 0
	}
	if fallback < 0 {
		return 0
	}
	if fallback >= len(entries) {
		return len(entries) - 1
	}
	return fallback
}

// activeEmoteEntries returns the searchable emote list for the active
// channel. Terminal-native emoji remain available before Twitch emotes resolve
// or when that lookup is disabled; resolved entries are merged without
// duplicates and retain their provider ordering.
func activeEmoteEntries(m shellModel) []assets.EmoteEntry {
	resolved := m.emotes.emoteEntries[twitch.ChannelKey(activeChannelName(m))]
	entries := make([]assets.EmoteEntry, 0, len(resolved)+10)
	seen := make(map[string]bool, len(resolved)+10)
	for _, entry := range resolved {
		if entry.Name == "" || seen[entry.Name] {
			continue
		}
		entries = append(entries, entry)
		seen[entry.Name] = true
	}
	for _, entry := range builtInEmojiEntries() {
		if seen[entry.Name] {
			continue
		}
		entries = append(entries, entry)
		seen[entry.Name] = true
	}
	return entries
}

// emoteIndexState is the emote metadata behind autocomplete and the emote
// picker.
//
// emoteEntriesRequested is tracked separately from emoteEntries so a channel
// whose lookup legitimately returned nothing is not re-fetched on every
// keystroke.
type emoteIndexState struct {
	emoteIndex            *assets.EmoteIndex
	emoteEntries          map[string][]assets.EmoteEntry
	emoteEntriesRequested map[string]bool
}
