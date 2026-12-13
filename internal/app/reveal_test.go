package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMockShellFastModeRevealsIncomingMessage(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	message := mockIncomingMessage("example", "animated-fast", "animated text arrives")

	cmd := h.send(chatArrived(message))
	if cmd == nil {
		t.Fatal("incoming fast message returned nil command, want reveal tick")
	}
	if got, want := h.revealLen(), 1; got != want {
		t.Fatalf("reveal queue len = %d, want %d", got, want)
	}
	if strings.Contains(h.view(), "animated text arrives") {
		t.Fatalf("incoming message rendered fully before ticks:\n%s", h.view())
	}

	initial := h.view()
	clock.Add(revealTickInterval)
	h.send(revealTickMsg{})
	if got := h.view(); got == initial {
		t.Fatalf("first animation tick did not change view:\n%s", got)
	}

	driveRevealToCompletion(t, h, clock)
	if got := h.revealLen(); got != 0 {
		t.Fatalf("reveal queue len after completion = %d, want 0", got)
	}
	if !strings.Contains(h.view(), "animated text arrives") {
		t.Fatalf("completed reveal missing full message:\n%s", h.view())
	}
}

// TestRevealOptionsMatchMessageRenderOptions pins the options a reveal is
// painted with to the options the settled row cache looks up. They are
// renderOptions plus the message's group flag and author meta; if they
// drift, a finished reveal is painted a second time or stored under a key
// the viewport will not hit.
func TestRevealOptionsMatchMessageRenderOptions(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(100, 30)
	message := mockIncomingMessage("example", "m-1", "hello")
	width := chatMessageContentWidth(h.m, h.m.layout())
	continues := continuesActiveGroup(h.m, message)

	got := messageRenderOptions(h.m, width, message, continues)
	want := renderOptions(h.m, width)
	want.ContinuesGroup = continues
	want.Meta = authorMeta(h.m, message)
	if got != want {
		t.Fatalf("messageRenderOptions = %+v, want %+v", got, want)
	}
}

func TestMockShellOffModeRendersIncomingMessageWithoutRevealTick(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	message := mockIncomingMessage("example", "animated-off", "off mode is immediate")

	cmd := h.send(chatArrived(message))
	if cmd != nil {
		t.Fatalf("off mode incoming message returned command %#v, want nil reveal tick", cmd)
	}
	if got := h.revealLen(); got != 0 {
		t.Fatalf("off mode reveal queue len = %d, want 0", got)
	}
	if !strings.Contains(h.view(), "off mode is immediate") {
		t.Fatalf("off mode view missing full message:\n%s", h.view())
	}
}

func TestMockShellReducedModeUsesFewerChangedFramesThanFastMode(t *testing.T) {
	text := "same animated message takes fewer visible frames in reduced mode"
	fastFrames := changedRevealFrames(t, "fast", text)
	reducedFrames := changedRevealFrames(t, "reduced", text)

	if reducedFrames >= fastFrames {
		t.Fatalf("reduced changed frames = %d, want fewer than fast frames %d", reducedFrames, fastFrames)
	}
}

// TestRevealTickFollowsTheMotionModeStep checks that the reveal timer ticks
// at the reveal step of the chosen motion mode, so reduced motion does not
// wake the model on ticks with nothing new to show (PERF-008).
func TestRevealTickFollowsTheMotionModeStep(t *testing.T) {
	for mode, want := range map[string]time.Duration{
		"fast":    reveal.DefaultConfig().FastInterval,
		"reduced": reveal.DefaultConfig().ReducedInterval,
	} {
		cfg := config.Default()
		cfg.UI.AnimationMode = display.MotionMode(mode)
		h := newMockHarness(t, "example", cfg, &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)})
		if _, pending := revealTickStep(revealQueueStates(h.m)); pending {
			t.Fatalf("%s: tick step pending before any message", mode)
		}
		h.send(chatArrived(mockIncomingMessage("example", "tick-"+mode, "a message to type out")))
		if got, pending := revealTickStep(revealQueueStates(h.m)); !pending || got != want {
			t.Fatalf("%s: tick step = %v, %v; want %v, true", mode, got, pending, want)
		}
	}
}

func TestMockShellInputAndScrollRemainResponsiveDuringAnimation(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.channel("example").timeline.seedSettled(numberedMockMessages("example", 12))
	h.resize(72, 12)

	h.send(chatArrived(mockIncomingMessage("example", "active-reveal", "animation keeps running")))
	if got := h.revealLen(); got != 1 {
		t.Fatalf("reveal queue len = %d, want 1", got)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("page up during animation left scrollOffset at 0")
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	cmd := h.typeText("ok")
	if cmd != nil {
		t.Fatalf("composer input during animation returned command %#v, want nil", cmd)
	}
	if got, want := h.composer(), "ok"; got != want {
		t.Fatalf("composer text during animation = %q, want %q", got, want)
	}
	if got := h.revealLen(); got != 1 {
		t.Fatalf("reveal queue len after input/scroll = %d, want 1", got)
	}
}

func TestLiveShellHighThroughputChatStressHarness(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: clock.Now(), Detail: "accepted during burst"}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarnessWithClock(t, "example", config.Default(), client, clock)
	h.resize(72, 12)

	maxQueued := reveal.DefaultConfig().MaxQueued
	burstSize := maxQueued + 8
	burst := highThroughputBurstMessages("example", burstSize, clock.Now())
	assertHighThroughputFallbackRendering(t, h.m, burst)
	feedHighThroughputBurst(t, h, burst, maxQueued)

	t.Run("bounds queue and overflows oldest statically", func(t *testing.T) {
		assertHighThroughputOverflow(t, h, maxQueued, burstSize)
	})
	t.Run("keeps resize scroll and composer responsive", func(t *testing.T) {
		assertHighThroughputInteractive(t, h)
	})
}

func feedHighThroughputBurst(t *testing.T, h *shellHarness, burst []twitch.ChatMessage, maxQueued int) {
	t.Helper()
	for i, msg := range burst {
		h.send(chatClientMessageMsg{message: msg, ok: true})
		if got := h.revealLen(); got > maxQueued {
			t.Fatalf("after burst message %02d reveal queue len = %d, want <= %d", i, got, maxQueued)
		}
	}
}

func assertHighThroughputOverflow(t *testing.T, h *shellHarness, maxQueued, burstSize int) {
	t.Helper()
	if got, want := h.revealLen(), maxQueued; got != want {
		t.Fatalf("reveal queue len after burst = %d, want %d", got, want)
	}
	messages := h.messages()
	if got, want := len(messages), burstSize-maxQueued; got != want {
		t.Fatalf("static overflow messages = %d, want %d", got, want)
	}
	for _, want := range []string{"burst message 00 fallback", "burst message 07 unicode"} {
		if !messagesContainText(messages, want) {
			t.Fatalf("overflowed static messages missing %q: %#v", want, messages)
		}
	}
	if messagesContainText(messages, "burst message 08 fallback") {
		t.Fatalf("non-overflowed burst message rendered statically too early: %#v", messages)
	}
	tl := &h.channel("example").timeline
	if got, want := tl.revealQueue.OverflowCount(), burstSize-maxQueued; got != want {
		t.Fatalf("reveal overflow count = %d, want %d", got, want)
	}
	if got, want := len(tl.activeOrder), maxQueued; got != want {
		t.Fatalf("active reveal order length = %d, want %d", got, want)
	}
}

func assertHighThroughputInteractive(t *testing.T, h *shellHarness) {
	t.Helper()
	h.resize(36, 9)
	h.assertFits()

	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("page up during burst left scrollOffset at 0")
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if cmd := h.typeText("still responsive"); cmd != nil {
		t.Fatalf("composer input during burst returned command %#v, want nil", cmd)
	}
	if got, want := h.composer(), "still responsive"; got != want {
		t.Fatalf("composer text during burst = %q, want %q", got, want)
	}
	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter during burst returned nil command, want send command")
	}
	h.send(cmd().(composerSendCompletedMsg))
	if got, want := h.sending().state, composerSendSucceeded; got != want {
		t.Fatalf("sendState after burst send = %q, want %q", got, want)
	}
	if !strings.Contains(h.sending().feedback, "accepted during burst") {
		t.Fatalf("send feedback after burst = %q, want accepted detail", h.sending().feedback)
	}
}

func TestMockShellScrolledBurstRendersStaticallyWithoutRevealBacklog(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.channel("example").timeline.seedSettled(numberedMockMessages("example", 30))

	h.resize(72, 12)
	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("test setup failed: scrollOffset = 0 after page up")
	}
	// Compare visible chat rows, not the whole view: the chat pane title
	// carries a live active-chatter count that correctly moves as the burst's
	// distinct authors arrive, while the scrolled page must stay put.
	beforeVisible := visibleChatPage(h.m)
	beforeOffset := h.scroll()

	for i := 0; i < 12; i++ {
		cmd := h.send(chatArrived(mockIncomingMessage("example", fmt.Sprintf("offscreen-%02d", i), fmt.Sprintf("offscreen burst %02d", i))))
		if cmd != nil {
			t.Fatalf("off-screen burst message %02d returned command %#v, want no reveal tick", i, cmd)
		}
	}

	if got := h.revealLen(); got != 0 {
		t.Fatalf("off-screen burst reveal queue len = %d, want 0", got)
	}
	if got := len(h.channel("example").timeline.activeOrder); got != 0 {
		t.Fatalf("off-screen active reveal count = %d, want 0", got)
	}
	if got, want := len(h.messages()), 42; got != want {
		t.Fatalf("messages after off-screen burst = %d, want %d", got, want)
	}
	if h.scroll() <= beforeOffset {
		t.Fatalf("scrollOffset after off-screen burst = %d, want > %d to preserve visible page", h.scroll(), beforeOffset)
	}
	afterVisible := visibleChatPage(h.m)
	if afterVisible != beforeVisible {
		t.Fatalf("off-screen static burst changed visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeVisible, afterVisible)
	}
	if strings.Contains(afterVisible, "offscreen burst") {
		t.Fatalf("off-screen burst appeared in current scrolled viewport:\n%s", afterVisible)
	}
}

func TestMockShellCompletingActiveRevealPreservesScrolledViewport(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.channel("example").timeline.seedSettled(numberedMockMessages("example", 30))

	h.resize(72, 12)
	h.send(chatArrived(mockIncomingMessage("example", "active-while-scrolled", "active reveal finishes while scrolled")))
	if got := h.revealLen(); got != 1 {
		t.Fatalf("reveal queue len = %d, want 1", got)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("test setup failed: scrollOffset = 0 after page up")
	}
	beforeView := h.view()
	beforeOffset := h.scroll()

	driveRevealToCompletion(t, h, clock)

	if got := h.revealLen(); got != 0 {
		t.Fatalf("reveal queue len after completion = %d, want 0", got)
	}
	if !messagesContainText(h.messages(), "active reveal finishes while scrolled") {
		t.Fatalf("completed reveal missing from static messages: %#v", h.messages())
	}
	if got := h.scroll(); got != beforeOffset {
		t.Fatalf("scrollOffset after active completion = %d, want %d", got, beforeOffset)
	}
	if afterView := h.view(); afterView != beforeView {
		t.Fatalf("active reveal completion changed visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeView, afterView)
	}
}

func TestMockShellDuplicateIncomingMessageIDsCompleteIndependently(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)

	for _, text := range []string{"first duplicate", "second duplicate"} {
		h.send(chatArrived(mockIncomingMessage("example", "duplicate-id", text)))
	}
	if got := h.revealLen(); got != 2 {
		t.Fatalf("reveal queue len = %d, want 2", got)
	}

	driveRevealToCompletion(t, h, clock)
	view := h.view()
	for _, want := range []string{"first duplicate", "second duplicate"} {
		if !strings.Contains(view, want) {
			t.Fatalf("completed duplicate-ID reveal missing %q:\n%s", want, view)
		}
	}
}

func TestMockShellResizeDuringAnimationStaysWithinBounds(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.send(chatArrived(mockIncomingMessage("example", "resize-active", "active reveal survives a narrow resize without overflowing")))

	clock.Add(revealTickInterval)
	h.send(revealTickMsg{})
	h.resize(24, 8)
	h.assertFits()
}

func TestMockShellResizeReflowsActiveRevealInBothDirections(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.resize(80, 16)
	h.send(chatArrived(mockIncomingMessage("example", "resize-reflow", strings.Repeat("active reveal wraps responsively ", 8))))
	clock.Add(45 * revealTickInterval)
	h.send(revealTickMsg{})
	tl := &h.channel("example").timeline
	revealID := tl.activeOrder[0]

	wideRows := revealFrameRows(tl.revealQueue, revealID)
	h.resize(24, 8)
	narrowRows := revealFrameRows(tl.revealQueue, revealID)
	if narrowRows <= wideRows {
		t.Fatalf("narrow active rows = %d, want more than wide rows %d", narrowRows, wideRows)
	}

	h.resize(80, 16)
	restoredRows := revealFrameRows(tl.revealQueue, revealID)
	if restoredRows != wideRows {
		t.Fatalf("restored active rows = %d, want original wide rows %d", restoredRows, wideRows)
	}
}

func highThroughputBurstMessages(channel string, count int, startedAt time.Time) []twitch.ChatMessage {
	messages := make([]twitch.ChatMessage, 0, count)
	for i := 0; i < count; i++ {
		text := fmt.Sprintf("burst message %02d", i)
		message := twitch.ChatMessage{
			ID:          fmt.Sprintf("burst-%02d", i),
			Channel:     channel,
			ChannelID:   "room-42",
			Timestamp:   startedAt.Add(time.Duration(i) * time.Millisecond),
			AuthorID:    fmt.Sprintf("user-%02d", i%6),
			AuthorLogin: fmt.Sprintf("viewer_%02d", i%6),
			DisplayName: fmt.Sprintf("viewer_%02d", i%6),
			AuthorColor: "#00d1ff",
			Text:        text,
			Type:        twitch.MessageTypeChat,
		}

		switch i % 8 {
		case 0:
			message.Text = text + " fallback @twi_bot Kappa 😀"
			message.Badges = []twitch.Badge{{SetID: "moderator", ID: "1"}}
			message.Fragments = []twitch.MessageFragment{
				{Type: twitch.FragmentText, Text: text + " fallback "},
				{Type: twitch.FragmentMention, Text: "@twi_bot"},
				{Type: twitch.FragmentText, Text: " "},
				{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: twitch.AssetKindTwitchEmote, ID: "25"}},
				{Type: twitch.FragmentText, Text: " "},
				{Type: twitch.FragmentEmoji, Text: "😀"},
			}
		case 1:
			message.Text = text + " reply wraps around the viewport while keeping the parent summary visible"
			message.Reply = &twitch.Reply{
				ParentMessageID: "parent-1",
				ParentAuthor:    "origin",
				ParentText:      "parent text also wraps",
			}
		case 2:
			message.Text = text + " action waves at chat"
			message.Type = twitch.MessageTypeAction
		case 3:
			message.Text = text + " notice reconnecting without credentials"
			message.Type = twitch.MessageTypeNotice
		case 4:
			message.Text = text + " deleted fallback"
			message.Deleted = true
		case 5:
			message.Text = text + " Kappa wraps with fallback token"
			message.Emotes = []twitch.Emote{{ID: "25", Name: "Kappa", Start: 17, End: 21}}
		case 6:
			message.Text = text + " system error stays readable"
			message.Type = twitch.MessageTypeSystem
			message.RawTags = map[string]string{"level": "error"}
		default:
			message.Text = text + " unicode keeps 👨‍👩‍👧‍👦 and ありがとう together @viewer"
		}
		messages = append(messages, message)
	}
	return messages
}

func assertHighThroughputFallbackRendering(t *testing.T, model shellModel, messages []twitch.ChatMessage) {
	t.Helper()

	seenKinds := map[render.FragmentKind]bool{}
	var fallbackText strings.Builder
	for _, width := range []int{36, 72} {
		options := renderOptions(model, width)
		for _, message := range messages {
			rows := render.Rows(message, options)
			if len(rows) == 0 {
				t.Fatalf("render rows for %s at width %d are empty", message.ID, width)
			}
			for _, row := range rows {
				if got := row.Width(); got > width {
					t.Fatalf("row width for %s at width %d = %d, want <= %d: %#v", message.ID, width, got, width, row.Plain())
				}
				if terminal := row.TerminalString(); strings.Contains(terminal, "\x1b_G") {
					t.Fatalf("fallback render for %s emitted Kitty image command: %q", message.ID, terminal)
				}
				fallbackText.WriteString(row.Plain())
				fallbackText.WriteByte('\n')
				for _, fragment := range row.Fragments {
					seenKinds[fragment.Kind] = true
				}
			}
		}
	}

	for _, kind := range []render.FragmentKind{
		render.FragmentBadge,
		render.FragmentMention,
		render.FragmentEmoteFallback,
		render.FragmentEmojiFallback,
		render.FragmentReply,
		render.FragmentAction,
		render.FragmentNotice,
		render.FragmentDeleted,
	} {
		if !seenKinds[kind] {
			t.Fatalf("fallback stress did not render fragment kind %q; saw %#v", kind, seenKinds)
		}
	}
	plain := fallbackText.String()
	for _, want := range []string{"Kappa", "😀", "reply to origin", "[notice]", "[message deleted]", "ありがとう"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("fallback stress output missing %q:\n%s", want, plain)
		}
	}
}

// revealTickInterval is one fast-mode reveal step, the period the reveal
// timer runs at in these tests.
var revealTickInterval = reveal.DefaultConfig().FastInterval

// revealFrameRows counts the rows of the queued reveal id's current frame.
func revealFrameRows(queue *reveal.Queue, id string) int {
	rows, _ := queue.FrameOf(id)
	return len(rows)
}

func changedRevealFrames(t *testing.T, mode, text string) int {
	t.Helper()

	cfg := config.Default()
	cfg.UI.AnimationMode = display.MotionMode(mode)
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.send(chatArrived(mockIncomingMessage("example", "animated-"+mode, text)))

	changed := 0
	for h.revealLen() > 0 {
		before := h.view()
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
		if after := h.view(); after != before {
			changed++
		}
		if changed > 1000 {
			t.Fatal("reveal did not complete")
		}
	}
	return changed
}

func driveRevealToCompletion(t *testing.T, h *shellHarness, clock *appFakeClock) {
	t.Helper()

	for i := 0; h.revealLen() > 0; i++ {
		if i > 1000 {
			t.Fatal("reveal did not complete")
		}
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
	}
}
