package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// These tests port the LiveChatClient behaviour that ServiceIRCClient must
// also guarantee, so T-048 can delete LiveChatClient and live_chat_test.go.
// Most run in a synctest bubble: chatservice's goroutines and timers run on
// fake time and synctest.Wait replaces sleeps and polling.
//
// Not ported, needs-check before T-048 deletes the originals:
//   - needs-check: TestReconnectFailureNamesTheKindOfReconnect. A failed
//     ServiceChatSource.Reconnect reports only credentialSafeDetail(err); it
//     does not say whether the reconnect was manual or automatic.
//   - needs-check: TestStaleAutoReconnectLeavesRestoredSessionAlone. Automatic
//     reconnect lives inside chatservice; a manual Reconnect replaces the whole
//     generation, so the stale-goroutine race has no ServiceIRCClient seam.
//   - needs-check: TestLiveChatDebugLogsUseSanitizedTransportEventFields.
//     ServiceIRCClient takes no debug logger (SHELL-008 step 4).
//   - Intentional divergences, pinned elsewhere: LiveChatClient drops a new
//     state when its buffer is full, ServiceChatSource evicts the oldest for
//     critical states (TestServiceCriticalStateSurvivesSaturatedQueue);
//     LiveChatClient drops moderations at once, ServiceChatSource waits
//     moderationDeliveryTimeout first
//     (TestServiceChatSourceModerationWaitIsBounded, SHELL-007).

// transportQueue hands out transports in order, then fails.
type transportQueue struct {
	mu         sync.Mutex
	transports []twitch.ChatClient
}

var errNoTransportLeft = errors.New("dial failed for oauth:abcdefghijklmnopqrstuvwxyz0123")

func (q *transportQueue) next(context.Context) (twitch.ChatClient, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.transports) == 0 {
		return nil, errNoTransportLeft
	}
	next := q.transports[0]
	q.transports = q.transports[1:]
	return next, nil
}

func startServiceIRCClient(t *testing.T, recorder ChatRecorder, transports ...twitch.ChatClient) *ServiceIRCClient {
	t.Helper()
	queue := &transportQueue{transports: transports}
	client, err := NewServiceIRCClient(context.Background(), queue.next, []string{"alpha"}, recorder)
	if err != nil {
		t.Fatalf("NewServiceIRCClient error = %v", err)
	}
	return client
}

// drainStates returns the queued states as status|channel|detail.
func drainStates(client *ServiceIRCClient) []string {
	var states []string
	for len(client.ConnectionStates()) > 0 {
		state := <-client.ConnectionStates()
		states = append(states, string(state.Status)+"|"+state.Channel+"|"+state.Detail)
	}
	return states
}

func TestServiceIRCClientSendRedactsAndClassifiesTransportErrors(t *testing.T) {
	tests := []struct {
		name            string
		sendErr         error
		wantRateLimited bool
		wantInError     []string
		notInError      []string
	}{
		{
			name:        "auth failure points at chat:edit and hides the token",
			sendErr:     errors.Join(twitch.ErrAuthFailed, errors.New("missing scope for oauth:secret-token")),
			wantInError: []string{"send failed", "chat:edit"},
			notInError:  []string{"oauth:secret-token", "chat:read"},
		},
		{name: "rate limited", sendErr: twitch.ErrRateLimited, wantRateLimited: true},
		{name: "duplicate message counts as rate limited", sendErr: twitch.ErrDuplicateMessage, wantRateLimited: true},
		{name: "not connected is not rate limited", sendErr: twitch.ErrNotConnected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := newFakeTwitchTransport(4)
			transport.sendErr = tt.sendErr
			client := startServiceIRCClient(t, nil, transport)
			defer client.Close()

			result, err := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "hello"})

			if err == nil || result.RateLimited != tt.wantRateLimited || result.Detail == "" {
				t.Fatalf("Send = %+v, %v; want an error, RateLimited %v and a detail", result, err, tt.wantRateLimited)
			}
			for _, want := range tt.wantInError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Send error %q missing %q", err, want)
				}
			}
			for _, leak := range tt.notInError {
				if strings.Contains(err.Error(), leak) || strings.Contains(result.Detail, leak) {
					t.Errorf("Send error %q / detail %q contains %q", err, result.Detail, leak)
				}
			}
		})
	}
}

func TestServiceIRCClientSendCarriesReplyAndActionAndOnlyQueues(t *testing.T) {
	transport := newFakeTwitchTransport(4)
	client := startServiceIRCClient(t, nil, transport)
	defer client.Close()

	reply, err := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "  thanks  ", ReplyToMessageID: "parent-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "waves", Action: true}); err != nil {
		t.Fatal(err)
	}
	_, emptyErr := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "   "})

	if got := transport.repliesSent(); len(got) != 1 || got[0] != (SendRequest{Channel: "alpha", Text: "thanks", ReplyToMessageID: "parent-1"}) {
		t.Errorf("replies = %+v, want one trimmed reply to parent-1", got)
	}
	if got := transport.sendsSent(); len(got) != 1 || !got[0].Action || got[0].Text != "waves" {
		t.Errorf("sends = %+v, want one unwrapped action", got)
	}
	if !reply.AcceptedAt.IsZero() || reply.QueuedAt.IsZero() || reply.Detail != "queued (delivery unconfirmed)" {
		t.Errorf("reply result = %+v, want queued and unconfirmed", reply)
	}
	if emptyErr == nil || emptyErr.Error() != "message text cannot be empty" {
		t.Errorf("blank send error = %v, want message text cannot be empty", emptyErr)
	}
}

func TestServiceIRCClientTransportFailuresAreRedactedAndTerminal(t *testing.T) {
	authErr := errors.Join(twitch.ErrAuthFailed, errors.New("login authentication failed for oauth:secret-token"))
	tests := []struct {
		name       string
		events     []twitch.Event
		closeAfter bool
		wantFailed string
	}{
		{name: "auth error is actionable", events: []twitch.Event{{Kind: twitch.EventError, Err: authErr}}, wantFailed: authFailedDetail},
		{name: "generic error is redacted", events: []twitch.Event{{Kind: twitch.EventError, Err: errors.New("server rejected oauth:secret-token before welcome")}}, wantFailed: "server rejected <redacted> before welcome"},
		{
			name:       "auth disconnect survives the stream closing",
			events:     []twitch.Event{{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, Err: authErr}}},
			closeAfter: true,
			wantFailed: authFailedDetail,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := newFakeTwitchTransport(4)
				client := startServiceIRCClient(t, nil, transport)
				defer client.Close()

				for _, event := range tt.events {
					transport.emit(event)
				}
				if tt.closeAfter {
					transport.Close()
				}
				synctest.Wait()

				want := []string{"connecting||connecting to Twitch irc", "failed||" + tt.wantFailed}
				if got := drainStates(client); !slices.Equal(got, want) {
					t.Fatalf("states = %q, want exactly %q", got, want)
				}
			})
		})
	}
}

// TestServiceIRCClientNothingEmitsAfterClose ports the no-send-on-closed-
// channel guarantee: Close stops the transport and closes every stream, and
// later calls fail instead of panicking.
func TestServiceIRCClientNothingEmitsAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := newFakeTwitchTransport(4)
		client := startServiceIRCClient(t, nil, transport)
		transport.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "unread", Channel: "alpha"}})

		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		if err := client.Close(); err != nil {
			t.Fatalf("second Close = %v, want nil", err)
		}

		if !transport.closedCalled() {
			t.Error("Close left the transport open")
		}
		for range client.Messages() {
		}
		for range client.ConnectionStates() {
		}
		if _, ok := <-client.Moderations(); ok {
			t.Error("moderation stream still open after Close")
		}
		if err := client.Reconnect(context.Background()); !errors.Is(err, ErrLiveChatClientClosed) {
			t.Errorf("Reconnect after Close = %v, want %v", err, ErrLiveChatClientClosed)
		}
		if _, err := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "late"}); !errors.Is(err, ErrLiveChatDisconnected) {
			t.Errorf("Send after Close = %v, want %v", err, ErrLiveChatDisconnected)
		}
		if err := client.JoinChannel(context.Background(), "beta"); !errors.Is(err, ErrLiveChatDisconnected) {
			t.Errorf("JoinChannel after Close = %v, want %v", err, ErrLiveChatDisconnected)
		}
	})
}

func TestServiceIRCClientReplaysOnlyTheLatestRuntimeChannelAction(t *testing.T) {
	tests := []struct {
		name         string
		steps        []string // "+name" joins, "-name" parts
		wantJoined   []string
		wantDeparted []string
	}{
		{name: "join, part, join replays the join", steps: []string{"+flipflop", "-flipflop", "+flipflop"}, wantJoined: []string{"flipflop"}},
		{name: "part then join replays the join", steps: []string{"-flipflop", "+flipflop"}, wantJoined: []string{"flipflop"}},
		{name: "join then part replays the part", steps: []string{"+flipflop", "-flipflop"}, wantDeparted: []string{"flipflop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, second := newFakeTwitchTransport(4), newFakeTwitchTransport(4)
			client := startServiceIRCClient(t, nil, first, second)
			defer client.Close()
			for _, step := range tt.steps {
				change := client.JoinChannel
				if step[0] == '-' {
					change = client.PartChannel
				}
				if err := change(context.Background(), step[1:]); err != nil {
					t.Fatalf("%s: %v", step, err)
				}
			}

			if err := client.Reconnect(context.Background()); err != nil {
				t.Fatal(err)
			}

			if got := second.joinedChannels(); !slices.Equal(got, tt.wantJoined) {
				t.Errorf("replayed joins = %v, want %v", got, tt.wantJoined)
			}
			if got := second.departedChannels(); !slices.Equal(got, tt.wantDeparted) {
				t.Errorf("replayed parts = %v, want %v", got, tt.wantDeparted)
			}
		})
	}
}

// signallingTransport reports each Join on joined after recording it.
type signallingTransport struct {
	*fakeTwitchTransport
	joined chan string
}

func (t *signallingTransport) Join(ctx context.Context, channels ...string) error {
	err := t.fakeTwitchTransport.Join(ctx, channels...)
	for _, channel := range channels {
		t.joined <- channel
	}
	return err
}

// TestServiceIRCClientAutomaticReconnectReplaysRuntimeJoins ports
// TestAutoReconnectRestartsAfterTransportEnds plus the replay: when the
// transport ends, chatservice dials a replacement after its backoff and the
// runtime-joined channel is joined again.
func TestServiceIRCClientAutomaticReconnectReplaysRuntimeJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newFakeTwitchTransport(4)
		second := &signallingTransport{fakeTwitchTransport: newFakeTwitchTransport(4), joined: make(chan string, 1)}
		client := startServiceIRCClient(t, nil, first, second)
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}

		first.Close()

		if got := <-second.joined; got != "beta" {
			t.Fatalf("replacement joined %q, want beta", got)
		}
	})
}

// droppingTransport reports upstream drops the way the IRC client does.
type droppingTransport struct {
	*fakeTwitchTransport
	dropped atomic.Uint64
}

func (t *droppingTransport) DroppedEvents() uint64 { return t.dropped.Load() }

// TestServiceIRCClientCountsDropsAndRecordsBeforeDisplay ports the drop
// accounting and TestNativeRecordingPrecedesDisplayOverflow: every message
// reaches the recorder, the display keeps its 128-message buffer, and both
// display overflow and upstream drops are counted.
func TestServiceIRCClientCountsDropsAndRecordsBeforeDisplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &droppingTransport{fakeTwitchTransport: newFakeTwitchTransport(256)}
		recorder := &callRecorder{}
		client := startServiceIRCClient(t, recorder, transport)
		defer client.Close()
		transport.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		const sent = 130
		for i := range sent {
			transport.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: string(rune('a' + i%26)), Channel: "alpha", Text: "observed"}})
		}
		synctest.Wait()
		if got, want := client.DroppedMessages(), uint64(sent-cap(client.source.messages)); got != want {
			t.Fatalf("dropped after display overflow = %d, want %d", got, want)
		}

		transport.dropped.Store(5)
		transport.emit(twitch.Event{Kind: twitch.EventRaw})
		synctest.Wait()

		if got, want := client.DroppedMessages(), uint64(sent-cap(client.source.messages)+5); got != want {
			t.Errorf("dropped after upstream loss of 5 = %d, want %d", got, want)
		}
		if got := countPrefix(recorder.recorded(), "submit:message:alpha"); got != sent {
			t.Errorf("recorder saw %d messages, want all %d", got, sent)
		}
	})
}

func countPrefix(calls []string, prefix string) int {
	n := 0
	for _, call := range calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

// TestServiceIRCClientFailedReconnectDoesNotBlockClose ports
// TestCloseDoesNotDeadlockAgainstAFailingReconnect: with the state stream
// full and unread, a failed reconnect still reports a redacted failure and
// Close returns.
func TestServiceIRCClientFailedReconnectDoesNotBlockClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4))
		for len(client.source.states) < cap(client.source.states) {
			client.source.states <- ConnectionState{Status: ConnectionConnected}
		}

		err := client.Reconnect(context.Background())
		if !errors.Is(err, errNoTransportLeft) {
			t.Fatalf("Reconnect = %v, want the dial failure", err)
		}
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}

		var last ConnectionState
		for state := range client.ConnectionStates() {
			last = state
		}
		if last.Status != ConnectionFailed || last.Detail != "dial failed for <redacted>" {
			t.Fatalf("last state = %s %q, want failed with redacted detail", last.Status, last.Detail)
		}
	})
}

// blockingFactory blocks its call number blockAt until release closes.
type blockingFactory struct {
	transportQueue
	calls   atomic.Int32
	blockAt int32
	entered chan struct{}
	release chan struct{}
}

func (f *blockingFactory) next(ctx context.Context) (twitch.ChatClient, error) {
	if f.calls.Add(1) == f.blockAt {
		close(f.entered)
		<-f.release
	}
	return f.transportQueue.next(ctx)
}

// TestServiceIRCClientRejectsReconnectWhileOneIsInFlight ports
// TestRestartableLiveChatClientRejectsRepeatedReconnectWhileInProgress.
func TestServiceIRCClientRejectsReconnectWhileOneIsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		factory := &blockingFactory{blockAt: 2, entered: make(chan struct{}), release: make(chan struct{})}
		factory.transports = []twitch.ChatClient{newFakeTwitchTransport(4), newFakeTwitchTransport(4)}
		client, err := NewServiceIRCClient(context.Background(), factory.next, []string{"alpha"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		first := make(chan error, 1)
		go func() { first <- client.Reconnect(context.Background()) }()
		<-factory.entered

		if err := client.Reconnect(context.Background()); !errors.Is(err, ErrReconnectInProgress) {
			t.Fatalf("second Reconnect = %v, want %v", err, ErrReconnectInProgress)
		}
		close(factory.release)
		if err := <-first; err != nil {
			t.Fatalf("first Reconnect = %v, want nil", err)
		}
	})
}

// hangingJoinTransport blocks every Join until its context ends.
type hangingJoinTransport struct{ *fakeTwitchTransport }

func (t hangingJoinTransport) Join(ctx context.Context, _ ...string) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestServiceIRCClientRejoinBlocksReconnectAndSwallowsTheError pins
// SHELL-028 and SHELL-008 as they stand: readerChanged replays joins on
// chatservice's goroutine under a 30s timeout from the constructor context,
// so a hanging join holds Reconnect for the full 30s, and the failure is
// dropped without a ConnectionFailed state. T-039 changes both.
func TestServiceIRCClientRejoinBlocksReconnectAndSwallowsTheError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newFakeTwitchTransport(4)
		client := startServiceIRCClient(t, nil, first, hangingJoinTransport{newFakeTwitchTransport(4)})
		defer client.Close()
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}
		drainStates(client)
		start := time.Now()

		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatalf("Reconnect = %v, want nil: the rejoin error is swallowed", err)
		}

		if waited := time.Since(start); waited != 30*time.Second {
			t.Errorf("Reconnect waited %v, want the 30s rejoin timeout", waited)
		}
		for _, state := range drainStates(client) {
			if strings.HasPrefix(state, string(ConnectionFailed)) {
				t.Errorf("state %q: the rejoin failure surfaced, want it swallowed (SHELL-008)", state)
			}
		}
	})
}
