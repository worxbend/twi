package app

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// benchMentionRosterSize is the roster cap Completions scans. Every login
	// matches the draft, so the frame ranks the whole roster down to the strip.
	benchMentionRosterSize = 4096
	// benchFollowCount is the follow list the channel picker rebuilds per frame.
	benchFollowCount = 500
)

// benchInsertKey is vim's insert key: from the chat view it focuses the
// composer, where the composer and overlay benchmarks draw their frames.
var benchInsertKey = tea.KeyPressMsg{Text: "i"}

// benchStaticShell is a sized, animation-off shell with the chat view
// focused. Animation off keeps the frame on the static list and redact work
// instead of reveal progress.
func benchStaticShell(b *testing.B) *shellHarness {
	b.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(b, "example", cfg, nil)
	h.resize(120, 40)
	return h
}

// benchFocusComposer presses the insert key and checks that it landed.
func benchFocusComposer(b *testing.B, h *shellHarness) {
	b.Helper()
	h.press(benchInsertKey)
	if got := h.focus(); got != focusComposer {
		b.Fatalf("focus after insert key = %v, want composer", got)
	}
}

func seedMentionRoster(h *shellHarness) {
	roster := harnessActiveRoster(h)
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	for i := range benchMentionRosterSize {
		roster.ObserveMessage(twitch.ChatMessage{
			AuthorLogin: fmt.Sprintf("a%04d", i),
			DisplayName: fmt.Sprintf("A%04d", i),
			Timestamp:   base.Add(time.Duration(i) * time.Second),
		})
	}
}

func benchFollowedChannels() []broadcast.FollowedChannel {
	follows := make([]broadcast.FollowedChannel, benchFollowCount)
	for i := range follows {
		login := fmt.Sprintf("follow%03d", i)
		follows[i] = broadcast.FollowedChannel{BroadcasterLogin: login, BroadcasterName: "Follow " + login}
	}
	return follows
}

func benchInspectMessage() twitch.ChatMessage {
	return twitch.ChatMessage{
		ID:          "bench-inspect",
		Channel:     "example",
		AuthorLogin: "chatter",
		AuthorID:    "123",
		DisplayName: "Chatter",
		AuthorColor: "#9146ff",
		Text:        "hello chat oauth:abcdefghijklmnopqrstuvwxyz012345",
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC),
		Type:        twitch.MessageTypeChat,
		Badges:      []twitch.Badge{{SetID: "moderator", ID: "1", Info: "12"}},
		Reply:       &twitch.Reply{ParentMessageID: "parent", ParentLogin: "parent", ParentText: "earlier line"},
		Fragments:   []twitch.MessageFragment{{Type: twitch.FragmentText, Text: "hello chat"}},
		Emotes:      []twitch.Emote{{Name: "Kappa", ID: "25", Start: 0, End: 4}},
		RawTags: map[string]string{
			"display-name": "Chatter",
			"id":           "bench-inspect",
			"user-id":      "123",
		},
	}
}

func benchView(b *testing.B, model shellModel) {
	b.Helper()
	warmRenderCaches(model)
	b.ReportAllocs()
	for b.Loop() {
		_ = model.View().Content
	}
}

func BenchmarkComposerViewWithMentions(b *testing.B) {
	h := benchStaticShell(b)
	benchFocusComposer(b, h)
	seedMentionRoster(h)
	h.setComposer("@a")
	if len(mentionSuggestions(h.m)) == 0 {
		b.Fatal("fixture offers no mention suggestions")
	}
	benchView(b, h.m)
}

func BenchmarkCommandPaletteView(b *testing.B) {
	h := benchStaticShell(b)
	benchFocusComposer(b, h)
	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayPalette) || len(visibleCommandPaletteCommands(h.m)) == 0 {
		b.Fatal("fixture palette is closed or empty")
	}
	benchView(b, h.m)
}

// BenchmarkChannelPickerView opens the picker with /channels, which keeps
// the composer focused, then delivers the follow list as Helix would.
func BenchmarkChannelPickerView(b *testing.B) {
	h := benchStaticShell(b)
	benchFocusComposer(b, h)
	h.setComposer("/channels")
	h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(followedChannelsResolvedMsg{follows: broadcast.FollowedChannelList{Channels: benchFollowedChannels()}})
	if !h.overlayOpen(overlayChannels) {
		b.Fatal("fixture channel picker is closed")
	}
	if got := len(channelPickerEntries(h.m)); got < benchFollowCount {
		b.Fatalf("picker entries = %d, want at least %d follows", got, benchFollowCount)
	}
	benchView(b, h.m)
}

// BenchmarkInspectView inspects the reply target. K opens the panel from the
// chat view; the panel takes no keys, so the insert key then reaches it.
func BenchmarkInspectView(b *testing.B) {
	h := benchStaticShell(b)
	message := benchInspectMessage()
	harnessSeedSettled(h, []twitch.ChatMessage{message})
	h.setReply(&composerReplyContext{MessageID: message.ID, Author: message.DisplayName, Text: message.Text})
	h.press(tea.KeyPressMsg{Text: "K"})
	benchFocusComposer(b, h)
	if !h.overlayOpen(overlayInspect) {
		b.Fatal("fixture inspect panel is closed")
	}
	if _, ok := selectedInspectMessage(h.m); !ok {
		b.Fatal("fixture has no selected inspect message")
	}
	benchView(b, h.m)
}
