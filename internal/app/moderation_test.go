package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func moderationTestModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", cfg, clock)

	state := activeChannelState(model)
	state.timeline.seedSettled([]twitch.ChatMessage{
		{ID: "a1", Channel: "example", AuthorLogin: "alice", DisplayName: "Alice", Text: "hello everyone", Type: twitch.MessageTypeChat},
		{ID: "b1", Channel: "example", AuthorLogin: "badactor", DisplayName: "BadActor", Text: "an abusive slur goes here", Type: twitch.MessageTypeChat},
		{ID: "b2", Channel: "example", AuthorLogin: "badactor", DisplayName: "BadActor", Text: "and another one", Type: twitch.MessageTypeChat},
		{ID: "a2", Channel: "example", AuthorLogin: "alice", DisplayName: "Alice", Text: "unrelated chatter", Type: twitch.MessageTypeChat},
	})
	return model
}

// TestModerationDeleteDoesNotReprintRemovedText is the regression this whole
// path exists for. Twitch's CLEARMSG carries the deleted message body, and
// the previous implementation rendered it into a fresh visible notice - so
// deleting a message put its text on screen a second time, on a terminal that
// is frequently being streamed.
func TestModerationDeleteDoesNotReprintRemovedText(t *testing.T) {
	model := moderationTestModel(t)
	const removed = "an abusive slur goes here"
	applyModeration(&model, twitch.ModerationEvent{
		Type:            twitch.ModerationMessageDeleted,
		Channel:         "example",
		TargetLogin:     "badactor",
		TargetMessageID: "b1",
		Text:            removed,
		Timestamp:       time.Now(),
	})

	state := activeChannelState(model)
	occurrences := 0
	for _, msg := range state.timeline.messages {
		if strings.Contains(msg.Text, removed) {
			occurrences++
		}
	}
	if occurrences != 1 {
		t.Fatalf("removed text appears in %d retained messages, want exactly 1 (the original, now flagged deleted)", occurrences)
	}
	if len(state.timeline.messages) != 4 {
		t.Fatalf("len(messages) = %d, want 4; a moderation action must not append a message", len(state.timeline.messages))
	}
	for _, msg := range state.timeline.messages {
		if msg.ID == "b1" && !msg.Deleted {
			t.Fatal("target message b1 was not flagged deleted")
		}
		if msg.ID != "b1" && msg.Deleted {
			t.Fatalf("message %s was flagged deleted but was not the target", msg.ID)
		}
	}
}

// TestModerationDeleteRemovesTextFromRenderedOutput closes the loop: flagging
// the message is only useful if the words actually leave the screen.
func TestModerationDeleteRemovesTextFromRenderedOutput(t *testing.T) {
	model := moderationTestModel(t)
	const removed = "an abusive slur goes here"

	if !strings.Contains(ansi.Strip(strings.Join(chatRows(model, model.layout()), "\n")), removed) {
		t.Fatal("test setup: the message under test is not on screen before deletion")
	}
	applyModeration(&model, twitch.ModerationEvent{
		Type:            twitch.ModerationMessageDeleted,
		Channel:         "example",
		TargetMessageID: "b1",
		Text:            removed,
	})

	rendered := ansi.Strip(strings.Join(chatRows(model, model.layout()), "\n"))
	if strings.Contains(rendered, removed) {
		t.Fatal("deleted message text is still rendered on screen")
	}
	if !strings.Contains(rendered, "message deleted") {
		t.Fatal("no deletion marker rendered in place of the removed message")
	}
	if !strings.Contains(rendered, "unrelated chatter") {
		t.Fatal("deleting one message removed unrelated messages from the view")
	}
}

func TestModerationBanRedactsEveryMessageFromTarget(t *testing.T) {
	for _, kind := range []twitch.ModerationType{twitch.ModerationUserBanned, twitch.ModerationUserTimedOut} {
		t.Run(string(kind), func(t *testing.T) {
			model := moderationTestModel(t)
			applyModeration(&model, twitch.ModerationEvent{
				Type:        kind,
				Channel:     "example",
				TargetLogin: "BadActor",
			})

			state := activeChannelState(model)
			for _, msg := range state.timeline.messages {
				wantDeleted := msg.AuthorLogin == "badactor"
				if msg.Deleted != wantDeleted {
					t.Fatalf("message %s (author %s) Deleted = %v, want %v",
						msg.ID, msg.AuthorLogin, msg.Deleted, wantDeleted)
				}
			}
		})
	}
}

func TestModerationChatClearedEmptiesBuffer(t *testing.T) {
	model := moderationTestModel(t)
	state := activeChannelState(model)
	state.timeline.scrollOffset = 12
	applyModeration(&model, twitch.ModerationEvent{
		Type:    twitch.ModerationChatCleared,
		Channel: "example",
	})

	if len(state.timeline.messages) != 0 {
		t.Fatalf("len(messages) = %d, want 0 after a chat clear", len(state.timeline.messages))
	}
	if state.timeline.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want 0 after a chat clear", state.timeline.scrollOffset)
	}
}

// TestModerationTargetsNamedChannelNotActive guards the multi-channel case: a
// deletion in a background channel must not redact the channel on screen.
func TestModerationTargetsNamedChannelNotActive(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"example", "other"}
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", cfg, clock)

	active := model.channels.ensure("example")
	active.timeline.seedSettled([]twitch.ChatMessage{
		{ID: "keep", Channel: "example", AuthorLogin: "badactor", Text: "here"},
	})
	other := model.channels.ensure("other")
	other.timeline.seedSettled([]twitch.ChatMessage{
		{ID: "gone", Channel: "other", AuthorLogin: "badactor", Text: "there"},
	})
	applyModeration(&model, twitch.ModerationEvent{
		Type:        twitch.ModerationUserBanned,
		Channel:     "other",
		TargetLogin: "badactor",
	})

	if active.timeline.messages[0].Deleted {
		t.Fatal("a ban in #other redacted a message in #example")
	}
	if !other.timeline.messages[0].Deleted {
		t.Fatal("a ban in #other did not redact that channel's message")
	}
}

func TestModerationUserMessagesClearedAndTargetUserID(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.channel("example").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "m1", Channel: "example", AuthorID: "42", AuthorLogin: "alice", DisplayName: "Alice", Text: "first bad", Type: twitch.MessageTypeChat},
		{ID: "m2", Channel: "example", AuthorID: "99", AuthorLogin: "bob", DisplayName: "Bob", Text: "safe text", Type: twitch.MessageTypeChat},
	})

	h.send(chatClientModerationMsg{ok: true, event: twitch.ModerationEvent{
		Type:         twitch.ModerationUserMessagesCleared,
		Channel:      "example",
		TargetUserID: "42",
	}})

	msgs := h.messages()
	if !msgs[0].Deleted || msgs[1].Deleted {
		t.Fatalf("Deleted flags = [%v, %v], want [true, false]", msgs[0].Deleted, msgs[1].Deleted)
	}
	rendered := ansi.Strip(strings.Join(h.chatRows(), "\n"))
	if strings.Contains(rendered, "first bad") || !strings.Contains(rendered, "message deleted") || !strings.Contains(rendered, "safe text") {
		t.Fatalf("unexpected rendered output after clear-user-messages:\n%s", rendered)
	}
}

func TestModerationRedactsAnimatingRevealInActiveChannel(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.channel("example").timeline.Clear()
	h.resize(80, 14)

	const removed = "active forbidden phrase repeated to wrap across multiple lines in chat window right now"
	h.send(chatArrived(twitch.ChatMessage{
		ID: "act1", Channel: "example", AuthorID: "20", AuthorLogin: "troll", DisplayName: "Troll", Text: removed, Type: twitch.MessageTypeChat,
	}))
	for range 12 {
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
	}
	if len(h.channel("example").timeline.activeOrder) != 1 {
		t.Fatal("test setup: reveal already settled before moderation")
	}
	h.channel("example").timeline.scrollOffset = 50

	h.send(chatClientModerationMsg{ok: true, event: twitch.ModerationEvent{
		Type: twitch.ModerationMessageDeleted, Channel: "example", TargetMessageID: "act1", Text: removed,
	}})
	rendered := ansi.Strip(strings.Join(h.chatRows(), "\n"))
	if strings.Contains(rendered, "forbidden") || !strings.Contains(rendered, "message deleted") {
		t.Fatalf("active chat rows after moderation = %q, want redacted row", rendered)
	}
	if h.scroll() != 0 {
		t.Fatalf("active scrollOffset = %d, want clamped to 0", h.scroll())
	}

	clock.Add(time.Minute)
	h.send(revealTickMsg{})
	msgs := h.messages()
	if len(msgs) != 1 || !msgs[0].Deleted || msgs[0].Text != removed {
		t.Fatalf("settled active messages = %+v, want deleted message with intact Text", msgs)
	}
}

func TestModerationRedactsAnimatingRevealInBackgroundChannel(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	cfg.Chat.DefaultChannels = []string{"example", "other"}
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.channel("example").timeline.Clear()
	h.resize(80, 14)

	const bgBad = "background forbidden phrase that should vanish immediately"
	h.send(chatArrived(twitch.ChatMessage{
		ID: "bg1", Channel: "example", AuthorID: "10", AuthorLogin: "troll", DisplayName: "Troll", Text: bgBad, Type: twitch.MessageTypeChat,
	}))
	for range 12 {
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
	}
	if len(h.channel("example").timeline.activeOrder) != 1 {
		t.Fatal("test setup: background reveal already settled before switching channels")
	}

	h.m.channels.setActive("other")
	h.send(chatClientModerationMsg{ok: true, event: twitch.ModerationEvent{
		Type: twitch.ModerationUserMessagesCleared, Channel: "example", TargetUserID: "10",
	}})
	bgID := h.channel("example").timeline.activeOrder[0]
	bgFrame, ok := h.channel("example").timeline.revealQueue.FrameOf(bgID)
	if !ok {
		t.Fatal("background reveal missing from queue")
	}
	var parts []string
	for _, row := range bgFrame {
		parts = append(parts, row.Plain())
	}
	bgPlain := strings.Join(parts, "\n")
	if strings.Contains(bgPlain, "forbidden") || !strings.Contains(bgPlain, "message deleted") {
		t.Fatalf("background reveal frame = %q, want redacted row", bgPlain)
	}
}
