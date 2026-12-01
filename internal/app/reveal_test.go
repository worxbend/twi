package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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
	model := newMockModelWithClock("example", config.Default(), clock)
	message := mockIncomingMessage("example", "animated-fast", "animated text arrives")

	updated, cmd := model.Update(chatArrived(message))
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("incoming fast message returned nil command, want reveal tick")
	}
	if got, want := activeChannelState(model).timeline.revealQueue.Len(), 1; got != want {
		t.Fatalf("reveal queue len = %d, want %d", got, want)
	}
	if strings.Contains(ansi.Strip(model.View().Content), "animated text arrives") {
		t.Fatalf("incoming message rendered fully before ticks:\n%s", ansi.Strip(model.View().Content))
	}

	initial := ansi.Strip(model.View().Content)
	clock.Add(revealTickInterval)
	updated, _ = model.Update(revealTickMsg{})
	model = updated.(shellModel)
	if got := ansi.Strip(model.View().Content); got == initial {
		t.Fatalf("first animation tick did not change view:\n%s", got)
	}

	driveRevealToCompletion(t, &model, clock)
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 0 {
		t.Fatalf("reveal queue len after completion = %d, want 0", got)
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "animated text arrives") {
		t.Fatalf("completed reveal missing full message:\n%s", ansi.Strip(model.View().Content))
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
	model := newMockModelWithClock("example", cfg, clock)
	message := mockIncomingMessage("example", "animated-off", "off mode is immediate")

	updated, cmd := model.Update(chatArrived(message))
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("off mode incoming message returned command %#v, want nil reveal tick", cmd)
	}
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 0 {
		t.Fatalf("off mode reveal queue len = %d, want 0", got)
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "off mode is immediate") {
		t.Fatalf("off mode view missing full message:\n%s", ansi.Strip(model.View().Content))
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
	model := newMockModelWithClock("example", config.Default(), clock)
	activeChannelState(model).timeline.seedSettled(numberedMockMessages("example", 12))
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 72, Height: 12})
	model = updated.(shellModel)

	updated, _ = model.Update(chatArrived(mockIncomingMessage("example", "active-reveal", "animation keeps running")))
	model = updated.(shellModel)
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 1 {
		t.Fatalf("reveal queue len = %d, want 1", got)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	if activeChannelState(model).timeline.scrollOffset == 0 {
		t.Fatal("page up during animation left scrollOffset at 0")
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'o', 'k'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("composer input during animation returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelState(model).composer.text, "ok"; got != want {
		t.Fatalf("composer text during animation = %q, want %q", got, want)
	}
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 1 {
		t.Fatalf("reveal queue len after input/scroll = %d, want 1", got)
	}
}

func TestLiveShellHighThroughputChatStressHarness(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: clock.Now(), Detail: "accepted during burst"}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, clock)

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 72, Height: 12})
	model = updated.(shellModel)
	maxQueued := reveal.DefaultConfig().MaxQueued
	burstSize := maxQueued + 8
	burst := highThroughputBurstMessages("example", burstSize, clock.Now())
	assertHighThroughputFallbackRendering(t, model, burst)
	for i := 0; i < burstSize; i++ {
		updated, _ = model.Update(chatClientMessageMsg{
			message: burst[i],
			ok:      true,
		})
		model = updated.(shellModel)
		if activeChannelState(model).timeline.revealQueue.Len() > maxQueued {
			t.Fatalf("after burst message %02d reveal queue len = %d, want <= %d", i, activeChannelState(model).timeline.revealQueue.Len(), maxQueued)
		}
	}

	if got, want := activeChannelState(model).timeline.revealQueue.Len(), maxQueued; got != want {
		t.Fatalf("reveal queue len after burst = %d, want %d", got, want)
	}
	if got, want := len(activeChannelState(model).timeline.messages), burstSize-maxQueued; got != want {
		t.Fatalf("static overflow messages = %d, want %d", got, want)
	}
	for _, want := range []string{"burst message 00 fallback", "burst message 07 unicode"} {
		if !messagesContainText(activeChannelState(model).timeline.messages, want) {
			t.Fatalf("overflowed static messages missing %q: %#v", want, activeChannelState(model).timeline.messages)
		}
	}
	if messagesContainText(activeChannelState(model).timeline.messages, "burst message 08 fallback") {
		t.Fatalf("non-overflowed burst message rendered statically too early: %#v", activeChannelState(model).timeline.messages)
	}
	if got, want := activeChannelState(model).timeline.revealQueue.OverflowCount(), burstSize-maxQueued; got != want {
		t.Fatalf("reveal overflow count = %d, want %d", got, want)
	}
	if got, want := len(activeChannelState(model).timeline.activeOrder), maxQueued; got != want {
		t.Fatalf("active reveal order length = %d, want %d", got, want)
	}

	updated, _ = model.Update(tea.WindowSizeMsg{Width: 36, Height: 9})
	model = updated.(shellModel)
	view := ansi.Strip(model.View().Content)
	assertViewFits(t, view, 36, 9)

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	if activeChannelState(model).timeline.scrollOffset == 0 {
		t.Fatal("page up during burst left scrollOffset at 0")
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune("still responsive"))})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("composer input during burst returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelState(model).composer.text, "still responsive"; got != want {
		t.Fatalf("composer text during burst = %q, want %q", got, want)
	}
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("Enter during burst returned nil command, want send command")
	}
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)
	if got, want := activeChannelState(model).sending.state, composerSendSucceeded; got != want {
		t.Fatalf("sendState after burst send = %q, want %q", got, want)
	}
	if !strings.Contains(activeChannelState(model).sending.feedback, "accepted during burst") {
		t.Fatalf("send feedback after burst = %q, want accepted detail", activeChannelState(model).sending.feedback)
	}
}

func TestMockShellScrolledBurstRendersStaticallyWithoutRevealBacklog(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", config.Default(), clock)
	activeChannelState(model).timeline.seedSettled(numberedMockMessages("example", 30))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 72, Height: 12})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	if activeChannelState(model).timeline.scrollOffset == 0 {
		t.Fatal("test setup failed: scrollOffset = 0 after page up")
	}
	// Compare visible chat rows, not the whole view: the chat pane title
	// carries a live active-chatter count that correctly moves as the burst's
	// distinct authors arrive, while the scrolled page must stay put.
	beforeVisible := visibleChatPage(model)
	beforeOffset := activeChannelState(model).timeline.scrollOffset

	for i := 0; i < 12; i++ {
		updated, cmd := model.Update(chatArrived(mockIncomingMessage("example", fmt.Sprintf("offscreen-%02d", i), fmt.Sprintf("offscreen burst %02d", i))))
		model = updated.(shellModel)
		if cmd != nil {
			t.Fatalf("off-screen burst message %02d returned command %#v, want no reveal tick", i, cmd)
		}
	}

	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 0 {
		t.Fatalf("off-screen burst reveal queue len = %d, want 0", got)
	}
	if got := len(activeChannelState(model).timeline.activeOrder); got != 0 {
		t.Fatalf("off-screen active reveal count = %d, want 0", got)
	}
	if got, want := len(activeChannelState(model).timeline.messages), 42; got != want {
		t.Fatalf("messages after off-screen burst = %d, want %d", got, want)
	}
	if activeChannelState(model).timeline.scrollOffset <= beforeOffset {
		t.Fatalf("scrollOffset after off-screen burst = %d, want > %d to preserve visible page", activeChannelState(model).timeline.scrollOffset, beforeOffset)
	}
	afterVisible := visibleChatPage(model)
	if afterVisible != beforeVisible {
		t.Fatalf("off-screen static burst changed visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeVisible, afterVisible)
	}
	if strings.Contains(afterVisible, "offscreen burst") {
		t.Fatalf("off-screen burst appeared in current scrolled viewport:\n%s", afterVisible)
	}
}

func TestMockShellCompletingActiveRevealPreservesScrolledViewport(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", config.Default(), clock)
	activeChannelState(model).timeline.seedSettled(numberedMockMessages("example", 30))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 72, Height: 12})
	model = updated.(shellModel)
	updated, _ = model.Update(chatArrived(mockIncomingMessage("example", "active-while-scrolled", "active reveal finishes while scrolled")))
	model = updated.(shellModel)
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 1 {
		t.Fatalf("reveal queue len = %d, want 1", got)
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	if activeChannelState(model).timeline.scrollOffset == 0 {
		t.Fatal("test setup failed: scrollOffset = 0 after page up")
	}
	beforeView := ansi.Strip(model.View().Content)
	beforeOffset := activeChannelState(model).timeline.scrollOffset

	driveRevealToCompletion(t, &model, clock)

	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 0 {
		t.Fatalf("reveal queue len after completion = %d, want 0", got)
	}
	if !messagesContainText(activeChannelState(model).timeline.messages, "active reveal finishes while scrolled") {
		t.Fatalf("completed reveal missing from static messages: %#v", activeChannelState(model).timeline.messages)
	}
	if got := activeChannelState(model).timeline.scrollOffset; got != beforeOffset {
		t.Fatalf("scrollOffset after active completion = %d, want %d", got, beforeOffset)
	}
	if afterView := ansi.Strip(model.View().Content); afterView != beforeView {
		t.Fatalf("active reveal completion changed visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeView, afterView)
	}
}

func TestMockShellDuplicateIncomingMessageIDsCompleteIndependently(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", config.Default(), clock)

	for _, text := range []string{"first duplicate", "second duplicate"} {
		updated, _ := model.Update(chatArrived(mockIncomingMessage("example", "duplicate-id", text)))
		model = updated.(shellModel)
	}
	if got := activeChannelState(model).timeline.revealQueue.Len(); got != 2 {
		t.Fatalf("reveal queue len = %d, want 2", got)
	}

	driveRevealToCompletion(t, &model, clock)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"first duplicate", "second duplicate"} {
		if !strings.Contains(view, want) {
			t.Fatalf("completed duplicate-ID reveal missing %q:\n%s", want, view)
		}
	}
}

func TestMockShellResizeDuringAnimationStaysWithinBounds(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", config.Default(), clock)
	updated, _ := model.Update(chatArrived(mockIncomingMessage("example", "resize-active", "active reveal survives a narrow resize without overflowing")))
	model = updated.(shellModel)

	clock.Add(revealTickInterval)
	updated, _ = model.Update(revealTickMsg{})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.WindowSizeMsg{Width: 24, Height: 8})
	view := ansi.Strip(updated.View().Content)

	assertViewFits(t, view, 24, 8)
}

func TestMockShellResizeReflowsActiveRevealInBothDirections(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", config.Default(), clock)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	model = updated.(shellModel)
	updated, _ = model.Update(chatArrived(mockIncomingMessage("example", "resize-reflow", strings.Repeat("active reveal wraps responsively ", 8))))
	model = updated.(shellModel)
	clock.Add(45 * revealTickInterval)
	updated, _ = model.Update(revealTickMsg{})
	model = updated.(shellModel)
	revealID := activeChannelState(model).timeline.activeOrder[0]

	wideRows := revealFrameRows(activeChannelState(model).timeline.revealQueue, revealID)
	updated, _ = model.Update(tea.WindowSizeMsg{Width: 24, Height: 8})
	model = updated.(shellModel)
	narrowRows := revealFrameRows(activeChannelState(model).timeline.revealQueue, revealID)
	if narrowRows <= wideRows {
		t.Fatalf("narrow active rows = %d, want more than wide rows %d", narrowRows, wideRows)
	}

	updated, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	model = updated.(shellModel)
	restoredRows := revealFrameRows(activeChannelState(model).timeline.revealQueue, revealID)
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
	model := newMockModelWithClock("example", cfg, clock)
	updated, _ := model.Update(chatArrived(mockIncomingMessage("example", "animated-"+mode, text)))
	model = updated.(shellModel)

	changed := 0
	for activeChannelState(model).timeline.revealQueue.Len() > 0 {
		before := ansi.Strip(model.View().Content)
		clock.Add(revealTickInterval)
		updated, _ = model.Update(revealTickMsg{})
		model = updated.(shellModel)
		if after := ansi.Strip(model.View().Content); after != before {
			changed++
		}
		if changed > 1000 {
			t.Fatal("reveal did not complete")
		}
	}
	return changed
}

func driveRevealToCompletion(t *testing.T, model *shellModel, clock *appFakeClock) {
	t.Helper()

	for i := 0; activeChannelState(*model).timeline.revealQueue.Len() > 0; i++ {
		if i > 1000 {
			t.Fatal("reveal did not complete")
		}
		clock.Add(revealTickInterval)
		updated, _ := model.Update(revealTickMsg{})
		*model = updated.(shellModel)
	}
}
