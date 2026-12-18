package app

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// streamingFakeSource is a livechattest.Fake that also offers the optional
// membership, user-state and moderation streams, so Init subscribes to every
// stream the shell knows.
type streamingFakeSource struct {
	*livechattest.Fake
	memberships chan twitch.MembershipEvent
	userStates  chan twitch.UserState
	moderations chan twitch.ModerationEvent
}

func newStreamingFakeSource(buffer int) *streamingFakeSource {
	return &streamingFakeSource{
		Fake:        livechattest.NewFake(buffer),
		memberships: make(chan twitch.MembershipEvent, buffer),
		userStates:  make(chan twitch.UserState, buffer),
		moderations: make(chan twitch.ModerationEvent, buffer),
	}
}

func (s *streamingFakeSource) Memberships() <-chan twitch.MembershipEvent { return s.memberships }
func (s *streamingFakeSource) UserStates() <-chan twitch.UserState        { return s.userStates }
func (s *streamingFakeSource) Moderations() <-chan twitch.ModerationEvent { return s.moderations }

func (s *streamingFakeSource) Close() error {
	err := s.Fake.Close()
	close(s.memberships)
	close(s.userStates)
	close(s.moderations)
	return err
}

// feedOneOfEach queues one value on every stream Init subscribes to.
func (s *streamingFakeSource) feedOneOfEach(t *testing.T, channel string) {
	t.Helper()
	if err := s.FeedMessage(twitch.ChatMessage{ID: "m1", Channel: channel, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FeedConnectionState(livechat.ConnectionState{Status: livechat.ConnectionConnected, Channel: channel}); err != nil {
		t.Fatal(err)
	}
	s.memberships <- twitch.MembershipEvent{Channel: channel, Login: "viewer"}
	s.userStates <- twitch.UserState{Channel: channel}
	s.moderations <- twitch.ModerationEvent{Channel: channel, TargetMessageID: "m0"}
}

// TestInitReturnsSubscriptionBatchForLiveSource pins which commands Init
// starts for a live source: one read per chat stream plus the frame tick. A
// move that drops a subscription changes the set of message types. Without a
// recorder or Helix services the recorder, stream-status and channel-metrics
// commands are nil and drop out of the batch.
func TestInitReturnsSubscriptionBatchForLiveSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newStreamingFakeSource(4)
		source.feedOneOfEach(t, "example")
		h := newLiveHarness(t, "example", config.Default(), source)

		batch, ok := h.m.Init()().(tea.BatchMsg)
		if !ok {
			t.Fatal("Init did not return a tea.BatchMsg")
		}
		got := runConcurrently(batch)
		source.Close()

		want := []string{
			"app.chatClientConnectionStateMsg",
			"app.chatClientMembershipMsg",
			"app.chatClientMessageBatchMsg",
			"app.chatClientModerationMsg",
			"app.chatClientUserStateMsg",
			"app.frameMsg",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("Init message types = %v, want %v", got, want)
		}
	})
}

// runConcurrently runs each command on its own goroutine, as the runtime
// does for a batch, and returns the sorted type names of every message. It
// must run inside a synctest bubble so timer commands fire on fake time.
func runConcurrently(cmds []tea.Cmd) []string {
	results := make(chan string, len(cmds))
	for _, cmd := range cmds {
		go func() { results <- fmt.Sprintf("%T", cmd()) }()
	}
	names := make([]string, 0, len(cmds))
	for range cmds {
		names = append(names, <-results)
	}
	slices.Sort(names)
	return names
}

func TestNextClientMessageCommandDeliversFedMessage(t *testing.T) {
	client := livechattest.NewFake(1)
	h := newLiveHarness(t, "example", config.Default(), client)
	if err := client.FeedMessage(twitch.ChatMessage{ID: "fed", Channel: "example"}); err != nil {
		t.Fatal(err)
	}

	got, ok := nextClientMessageCommand(h.m)().(chatClientMessageBatchMsg)

	if !ok || !got.ok || len(got.messages) != 1 || got.messages[0].ID != "fed" {
		t.Fatalf("msg = %#v, want one open batch carrying fed", got)
	}
}

func TestNextClientMessageCommandReportsClosedStream(t *testing.T) {
	client := livechattest.NewFake(1)
	h := newLiveHarness(t, "example", config.Default(), client)
	client.Close()

	got, ok := nextClientMessageCommand(h.m)().(chatClientMessageBatchMsg)

	if !ok || got.ok || len(got.messages) != 0 {
		t.Fatalf("msg = %#v, want chatClientMessageBatchMsg{ok: false}", got)
	}
}

func TestNextClientModerationCommandIsNilForSourcesWithoutModeration(t *testing.T) {
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))

	if cmd := nextClientModerationCommand(h.m); cmd != nil {
		t.Fatal("livechattest.Fake has no moderation stream, want no command")
	}
}

// RunClientWithOptions without a terminal prints one frame and returns; it
// still owns and closes the client.
func TestRunClientWithoutTerminalPrintsOneFrameAndClosesClient(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"example"}
	client := livechattest.NewFake(1)
	var out bytes.Buffer

	if err := RunClientWithOptions(&out, cfg.Shell(), client, ClientOptions{}); err != nil {
		t.Fatalf("RunClientWithOptions error = %v", err)
	}

	if !strings.Contains(out.String(), "example") {
		t.Fatalf("frame does not name the channel:\n%s", out.String())
	}
	if err := client.FeedMessage(twitch.ChatMessage{}); err != livechattest.ErrClosed {
		t.Fatalf("FeedMessage after RunClientWithOptions = %v, want client closed", err)
	}
}

func TestRunClientRejectsNilClient(t *testing.T) {
	err := RunClientWithOptions(&bytes.Buffer{}, defaultShell(), nil, ClientOptions{})

	if err == nil || err.Error() != "missing chat client" {
		t.Fatalf("error = %v, want missing chat client", err)
	}
}
