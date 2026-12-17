package app

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// batchReadWait is how long a batch read may block before the test treats
// it as stuck. A correct drain returns as soon as the channel has nothing
// further waiting.
const batchReadWait = time.Second

func TestChatMessageBatchMatchesSingleUpdates(t *testing.T) {
	messages := batchPinMessages()
	t.Run("tail", func(t *testing.T) {
		single := applyPinSingles(t, newBatchPinModel(), messages)
		batch := applyPinBatch(t, newBatchPinModel(), messages)
		assertPinBaseline(t, single)
		if pinChannel(t, single, "alpha").timeline.revealQueue.Len() == 0 {
			t.Fatal("tail pin queued no reveals")
		}
		assertSameChatPin(t, single, batch)
	})
	t.Run("scrolled", func(t *testing.T) {
		single := applyPinSingles(t, scrolledBatchPinModel(), messages)
		batch := applyPinBatch(t, scrolledBatchPinModel(), messages)
		assertPinBaseline(t, single)
		if got := pinChannel(t, single, "alpha").timeline.scrollOffset; got <= 4 {
			t.Fatalf("scrollOffset = %d, want the scrolled place kept", got)
		}
		assertSameChatPin(t, single, batch)
	})
}

func assertPinBaseline(t *testing.T, single shellModel) {
	t.Helper()
	if len(single.activity.Entries) == 0 {
		t.Fatal("single updates recorded no activity")
	}
	if got := pinChannel(t, single, "beta").timeline.unread; got != 2 {
		t.Fatalf("beta unread = %d, want 2", got)
	}
}

func TestChatMessageBatchRearmsOnce(t *testing.T) {
	const queued = chatMessageBatchLimit + 6
	client := livechattest.NewFake(queued)
	cfg := config.Default()
	cfg.UI.AnimationMode = display.MotionOff
	h := newLiveHarness(t, "example", cfg, client)
	for i := range queued {
		message := twitch.ChatMessage{
			ID:      fmt.Sprintf("m-%02d", i),
			Channel: "example",
			Text:    "line",
			Type:    twitch.MessageTypeChat,
		}
		if err := client.FeedMessage(message); err != nil {
			t.Fatal(err)
		}
	}

	first, ok := runBatchCmd(t, nextClientMessageCommand(h.m)).(chatClientMessageBatchMsg)
	if !ok || !first.ok || len(first.messages) != chatMessageBatchLimit {
		t.Fatalf("first read = %+v, want an open batch of %d", first, chatMessageBatchLimit)
	}
	cmd := h.send(first)
	if got := len(h.messages()); got != chatMessageBatchLimit {
		t.Fatalf("settled messages = %d, want %d", got, chatMessageBatchLimit)
	}
	second, ok := runBatchCmd(t, cmd).(chatClientMessageBatchMsg)
	if !ok || !second.ok || len(second.messages) != queued-chatMessageBatchLimit {
		t.Fatalf("re-arm = %+v, want one batch of the %d still queued", second, queued-chatMessageBatchLimit)
	}
}

func TestChatMessageBatchIngestsThenCloses(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = display.MotionOff
	h := newLiveHarness(t, "example", cfg, nil)

	cmd := h.send(chatClientMessageBatchMsg{
		messages: []twitch.ChatMessage{mockIncomingMessage("example", "last", "still shown")},
		ok:       false,
	})

	if cmd != nil {
		t.Fatal("closed stream returned a command, want none")
	}
	if len(h.messages()) != 1 || h.messages()[0].ID != "last" {
		t.Fatalf("messages = %+v, want the message read before close", h.messages())
	}
	if got := h.status().Status; got != livechat.ConnectionDisconnected {
		t.Fatalf("status = %s, want disconnected", got)
	}
}

func TestReceiveBatchDrainsReadyMessages(t *testing.T) {
	t.Run("one ready does not wait", func(t *testing.T) {
		ch := make(chan int, 1)
		ch <- 7
		got := readIntBatch(t, ch, 64)
		if !got.ok || !slices.Equal(got.numbers, []int{7}) {
			t.Fatalf("batch = %+v, want [7] still open", got)
		}
	})

	t.Run("stops at max", func(t *testing.T) {
		const queued = 5
		ch := make(chan int, queued)
		for n := range queued {
			ch <- n
		}
		got := readIntBatch(t, ch, 3)
		if !got.ok || !slices.Equal(got.numbers, []int{0, 1, 2}) || len(ch) != 2 {
			t.Fatalf("batch = %+v, left %d, want [0 1 2] and 2 left", got, len(ch))
		}
	})

	t.Run("close after ready values", func(t *testing.T) {
		ch := make(chan int, 3)
		ch <- 1
		ch <- 2
		ch <- 3
		close(ch)
		got := readIntBatch(t, ch, 64)
		if got.ok || !slices.Equal(got.numbers, []int{1, 2, 3}) {
			t.Fatalf("batch = %+v, want [1 2 3] closed", got)
		}
	})

	t.Run("close with nothing waiting", func(t *testing.T) {
		ch := make(chan int)
		close(ch)
		got := readIntBatch(t, ch, 64)
		if got.ok || len(got.numbers) != 0 {
			t.Fatalf("batch = %+v, want closed and empty", got)
		}
	})

	t.Run("nil channel", func(t *testing.T) {
		if cmd := receiveBatch[int](context.Background(), nil, chatMessageBatchLimit, intBatchMsg); cmd != nil {
			t.Fatal("nil channel returned a command")
		}
	})
}

type openStreamsClient struct {
	messages    chan twitch.ChatMessage
	states      chan livechat.ConnectionState
	memberships chan twitch.MembershipEvent
	userStates  chan twitch.UserState
	moderations chan twitch.ModerationEvent
}

func (c *openStreamsClient) Messages() <-chan twitch.ChatMessage               { return c.messages }
func (c *openStreamsClient) ConnectionStates() <-chan livechat.ConnectionState { return c.states }
func (c *openStreamsClient) Memberships() <-chan twitch.MembershipEvent        { return c.memberships }
func (c *openStreamsClient) UserStates() <-chan twitch.UserState               { return c.userStates }
func (c *openStreamsClient) Moderations() <-chan twitch.ModerationEvent        { return c.moderations }
func (c *openStreamsClient) Close() error                                      { return nil }

func TestStreamCommandsExitImmediatelyOnLifetimeCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &openStreamsClient{
			messages:    make(chan twitch.ChatMessage),
			states:      make(chan livechat.ConnectionState),
			memberships: make(chan twitch.MembershipEvent),
			userStates:  make(chan twitch.UserState),
			moderations: make(chan twitch.ModerationEvent),
		}
		lifetime, cancel := context.WithCancel(t.Context())
		defer cancel()
		model := newLiveModelWithClockAndOptions("alpha", config.Default(), client, nil, ClientOptions{})
		model.lifetime = lifetime

		cmds := []struct {
			name string
			cmd  tea.Cmd
		}{
			{"messages", nextClientMessageCommand(model)},
			{"connection", nextConnectionStateCommand(model)},
			{"membership", nextClientMembershipCommand(model)},
			{"userstate", nextClientUserStateCommand(model)},
			{"moderation", nextClientModerationCommand(model)},
		}
		results := make(chan tea.Msg, len(cmds))
		for _, item := range cmds {
			if item.cmd == nil {
				t.Fatalf("%s command is nil", item.name)
			}
			go func(cmd tea.Cmd) { results <- cmd() }(item.cmd)
		}
		synctest.Wait()
		select {
		case msg := <-results:
			t.Fatalf("command returned before cancel: %T", msg)
		default:
		}
		cancel()
		synctest.Wait()
		for range cmds {
			if msg := <-results; msg != nil {
				t.Fatalf("command returned %T after cancel, want nil", msg)
			}
		}
	})
}

// TestReceiveBatchSizesForBurstsOnlyWhenOneArrives pins the allocation
// receiveBatch makes: a lone value gets a one-slot batch, and only a second
// ready value sizes it for max.
func TestReceiveBatchSizesForBurstsOnlyWhenOneArrives(t *testing.T) {
	t.Run("lone value", func(t *testing.T) {
		ch := make(chan int, 1)
		ch <- 7
		if got := readIntBatch(t, ch, 64); cap(got.numbers) != 1 {
			t.Fatalf("lone batch cap = %d, want 1", cap(got.numbers))
		}
	})

	t.Run("burst", func(t *testing.T) {
		ch := make(chan int, 2)
		ch <- 1
		ch <- 2
		if got := readIntBatch(t, ch, 64); !slices.Equal(got.numbers, []int{1, 2}) || cap(got.numbers) != 64 {
			t.Fatalf("burst batch = %v cap %d, want [1 2] cap 64", got.numbers, cap(got.numbers))
		}
	})

	t.Run("max one reads only the first", func(t *testing.T) {
		ch := make(chan int, 2)
		ch <- 1
		ch <- 2
		got := readIntBatch(t, ch, 1)
		if !got.ok || !slices.Equal(got.numbers, []int{1}) || len(ch) != 1 {
			t.Fatalf("batch = %+v, left %d, want [1] and 1 left", got, len(ch))
		}
	})

	t.Run("close right after one value", func(t *testing.T) {
		ch := make(chan int, 1)
		ch <- 4
		close(ch)
		got := readIntBatch(t, ch, 64)
		if got.ok || !slices.Equal(got.numbers, []int{4}) {
			t.Fatalf("batch = %+v, want [4] closed", got)
		}
	})
}

type intBatch struct {
	numbers []int
	ok      bool
}

func intBatchMsg(numbers []int, ok bool) tea.Msg {
	return intBatch{numbers: numbers, ok: ok}
}

func readIntBatch(t *testing.T, ch <-chan int, max int) intBatch {
	t.Helper()
	msg := runBatchCmd(t, receiveBatch(context.Background(), ch, max, intBatchMsg))
	got, ok := msg.(intBatch)
	if !ok {
		t.Fatalf("message = %T, want intBatch", msg)
	}
	return got
}

func runBatchCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("command is nil")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		return msg
	case <-time.After(batchReadWait):
		t.Fatal("batch read blocked")
		return nil
	}
}

func newBatchPinModel() shellModel {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newShellModel("alpha", cfg, clock)
	model.width = 120
	model.height = 40
	model.frames.lastFrameAt = clock.now
	return model
}

func scrolledBatchPinModel() shellModel {
	model := newBatchPinModel()
	state := model.channels.ensure("alpha")
	state.timeline.seedSettled(numberedMockMessages("alpha", 80))
	state.timeline.scrollOffset = 4
	return model
}

func batchPinMessages() []twitch.ChatMessage {
	messages := make([]twitch.ChatMessage, chatMessageBatchLimit)
	at := time.Date(2026, 7, 2, 20, 0, 10, 0, time.UTC)
	for i := range messages {
		channel := "alpha"
		kind := twitch.MessageTypeChat
		text := fmt.Sprintf("line %d", i)
		var bits int
		var eventID string
		switch i {
		case chatMessageBatchLimit - 4:
			bits = 100
			text = "cheer"
		case chatMessageBatchLimit - 3:
			kind = twitch.MessageTypeNotice
			eventID = "raid"
			text = "15 raiders from raider joined"
		case chatMessageBatchLimit - 2, chatMessageBatchLimit - 1:
			channel = "beta"
		}
		messages[i] = twitch.ChatMessage{
			ID:            fmt.Sprintf("pin-%02d", i),
			Channel:       channel,
			Timestamp:     at.Add(time.Duration(i) * time.Second),
			AuthorLogin:   "viewer",
			DisplayName:   "viewer",
			Text:          text,
			Type:          kind,
			Bits:          bits,
			SystemEventID: eventID,
		}
	}
	return messages
}

func applyPinSingles(t *testing.T, model shellModel, messages []twitch.ChatMessage) shellModel {
	t.Helper()
	h := &shellHarness{t: t, m: model}
	for _, message := range messages {
		h.send(chatClientMessageMsg{message: message, ok: true})
	}
	return h.m
}

func applyPinBatch(t *testing.T, model shellModel, messages []twitch.ChatMessage) shellModel {
	t.Helper()
	h := &shellHarness{t: t, m: model}
	h.send(chatClientMessageBatchMsg{messages: messages, ok: true})
	return h.m
}

func assertSameChatPin(t *testing.T, single, batch shellModel) {
	t.Helper()
	for _, name := range []string{"alpha", "beta"} {
		left := chatPinOf(pinChannel(t, single, name))
		right := chatPinOf(pinChannel(t, batch, name))
		if left != right {
			t.Errorf("%s single = %+v, batch = %+v", name, left, right)
		}
	}
	if !slices.Equal(single.activity.Entries, batch.activity.Entries) {
		t.Errorf("activity single = %+v, batch = %+v", single.activity.Entries, batch.activity.Entries)
	}
}

type chatPin struct {
	settled   string
	revealing string
	unread    int
	scroll    int
	revealLen int
	overflows int
}

func chatPinOf(state *channelState) chatPin {
	return chatPin{
		settled:   messageIdentities(state.timeline.messages),
		revealing: revealingIdentities(state),
		unread:    state.timeline.unread,
		scroll:    state.timeline.scrollOffset,
		revealLen: state.timeline.revealQueue.Len(),
		overflows: state.timeline.revealQueue.OverflowCount(),
	}
}

func pinChannel(t *testing.T, model shellModel, name string) *channelState {
	t.Helper()
	state := model.channels.states[twitch.ChannelKey(name)]
	if state == nil {
		t.Fatalf("channel %s is not open", name)
	}
	return state
}

func messageIdentities(messages []twitch.ChatMessage) string {
	parts := make([]string, len(messages))
	for i, message := range messages {
		parts[i] = fmt.Sprintf(
			"%s %s %s bits=%d event=%s",
			message.ID, message.Channel, message.Text, message.Bits, message.SystemEventID,
		)
	}
	return fmt.Sprint(parts)
}

func revealingIdentities(state *channelState) string {
	parts := make([]string, len(state.timeline.activeOrder))
	for i, id := range state.timeline.activeOrder {
		message := state.timeline.activeMessages[id]
		parts[i] = fmt.Sprintf("%s %s", id, message.ID)
	}
	return fmt.Sprint(parts)
}
