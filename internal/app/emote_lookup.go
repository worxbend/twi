package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

type broadcasterIDResolvedMsg struct {
	channel string
	userID  string
}

type emoteIndexResolvedMsg struct {
	channel       string
	broadcasterID string
	entries       []assets.EmoteEntry
	err           error
}

// scheduleBroadcasterIDLookup resolves the active channel's broadcaster user
// ID so channel-specific emote lookup can fetch channel emotes.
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

// scheduleEmoteIndexLookup fetches the active channel's searchable emotes for
// its current broadcaster ID (global-only before ID resolution, then refreshed
// once the broadcaster ID arrives).
func scheduleEmoteIndexLookup(m *shellModel) tea.Cmd {
	if m.emotes.emoteIndex == nil {
		return nil
	}
	key := twitch.ChannelKey(activeChannelName(*m))
	if key == "" {
		return nil
	}
	broadcasterID := activeChannelState(*m).broadcaster.id
	if loadedID, ok := m.emotes.emoteLoadedID[key]; ok && loadedID == broadcasterID {
		return nil
	}
	if pendingID, ok := m.emotes.emotePendingID[key]; ok && pendingID == broadcasterID {
		return nil
	}
	if m.emotes.emotePendingID == nil {
		m.emotes.emotePendingID = make(map[string]string)
	}
	m.emotes.emotePendingID[key] = broadcasterID
	index := m.emotes.emoteIndex
	lifetime := lifetimeContext(*m)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()
		entries, err := index.Load(ctx, broadcasterID)
		return emoteIndexResolvedMsg{channel: key, broadcasterID: broadcasterID, entries: entries, err: err}
	}
}

func applyEmoteIndexResult(m *shellModel, msg emoteIndexResolvedMsg) {
	if pendingID, ok := m.emotes.emotePendingID[msg.channel]; ok && pendingID == msg.broadcasterID {
		delete(m.emotes.emotePendingID, msg.channel)
	}
	if msg.err != nil {
		return
	}
	if _, open := m.channels.states[msg.channel]; !open {
		m.emotes.forget(msg.channel)
		return
	}
	if loadedID, ok := m.emotes.emoteLoadedID[msg.channel]; ok && loadedID != "" && msg.broadcasterID == "" {
		return
	}
	activeChannel := msg.channel == twitch.ChannelKey(activeChannelName(*m))
	pickerSelection := ""
	if activeChannel {
		pickerSelection = selectedEmoteName(visibleEmotePickerEntries(*m), m.overlays.emotePicker.Selected)
	}
	if m.emotes.emoteLoadedID == nil {
		m.emotes.emoteLoadedID = make(map[string]string)
	}
	m.emotes.store(msg.channel, msg.entries)
	m.emotes.emoteLoadedID[msg.channel] = msg.broadcasterID
	if activeChannel {
		m.overlays.emotePicker.Selected = emoteIndexByName(visibleEmotePickerEntries(*m), pickerSelection, m.overlays.emotePicker.Selected)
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
	for _, entry := range widget.BuiltInEmojiEntries() {
		if seen[entry.Name] {
			continue
		}
		entries = append(entries, entry)
		seen[entry.Name] = true
	}
	return entries
}

// emoteIndexState holds searchable emote metadata per channel, tracking the
// broadcaster ID behind both cached and in-flight lookups. emoteNames is
// each channel's entries as the set chat draws plain-text emotes from.
type emoteIndexState struct {
	emoteIndex     *assets.EmoteIndex
	emoteEntries   map[string][]assets.EmoteEntry
	emoteNames     map[string]*render.EmoteNames
	emoteLoadedID  map[string]string
	emotePendingID map[string]string
}

// store keeps entries as channel key's emotes, for search and for chat.
func (s *emoteIndexState) store(key string, entries []assets.EmoteEntry) {
	if s.emoteEntries == nil {
		s.emoteEntries = make(map[string][]assets.EmoteEntry)
	}
	if s.emoteNames == nil {
		s.emoteNames = make(map[string]*render.EmoteNames)
	}
	s.emoteEntries[key] = entries
	s.emoteNames[key] = widget.EmoteNames(entries)
}

func (s *emoteIndexState) forget(key string) {
	delete(s.emoteEntries, key)
	delete(s.emoteNames, key)
	delete(s.emoteLoadedID, key)
	delete(s.emotePendingID, key)
}
