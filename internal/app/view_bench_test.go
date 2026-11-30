package app

import (
	"fmt"
	"testing"
	"time"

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

// benchStaticShell is a sized, animation-off shell. Animation off keeps the
// frame on the static list and redact work instead of reveal progress.
func benchStaticShell(b *testing.B) shellModel {
	b.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("example", cfg)
	model.width, model.height = 120, 40
	model.focus = focusComposer
	return model
}

func seedMentionRoster(model shellModel) {
	roster := activeChannelState(model).roster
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
	model := benchStaticShell(b)
	seedMentionRoster(model)
	activeChannelState(model).composer.text = "@a"
	if len(mentionSuggestions(model)) == 0 {
		b.Fatal("fixture offers no mention suggestions")
	}
	benchView(b, model)
}

func BenchmarkCommandPaletteView(b *testing.B) {
	model := benchStaticShell(b)
	model.overlays.active = overlayPalette
	if len(visibleCommandPaletteCommands(model)) == 0 {
		b.Fatal("fixture palette is empty")
	}
	benchView(b, model)
}

func BenchmarkChannelPickerView(b *testing.B) {
	model := benchStaticShell(b)
	model.overlays.active = overlayChannels
	model.followedChannels.Channels = benchFollowedChannels()
	if got := len(channelPickerEntries(model)); got < benchFollowCount {
		b.Fatalf("picker entries = %d, want at least %d follows", got, benchFollowCount)
	}
	benchView(b, model)
}

func BenchmarkInspectView(b *testing.B) {
	model := benchStaticShell(b)
	message := benchInspectMessage()
	state := activeChannelState(model)
	state.timeline.seedSettled([]twitch.ChatMessage{message})
	state.composer.replyTo = &composerReplyContext{MessageID: message.ID, Author: message.DisplayName, Text: message.Text}
	model.overlays.active = overlayInspect
	if _, ok := selectedInspectMessage(model); !ok {
		b.Fatal("fixture has no selected inspect message")
	}
	benchView(b, model)
}
