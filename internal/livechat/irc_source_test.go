package livechat

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
)

// These tests port the behaviour of the old live chat client (deleted by
// T-048) that IRCSource must also guarantee. Most run in a synctest
// bubble: chatservice's goroutines and timers run on fake time and
// synctest.Wait replaces sleeps and polling.
//
// Not ported, because IRCSource differs or offers no seam:
//   - A failed ServiceSource.Reconnect reports only
//     SafeDetail(err); it does not say whether the reconnect was
//     manual or automatic.
//   - Automatic reconnect lives inside chatservice; a manual Reconnect
//     replaces the whole generation, so the stale-goroutine race has no
//     IRCSource seam.
//   - IRCSource does not log transport events; it logs only failed
//     rejoins and re-parts (SHELL-008).
//   - Reconnect with an already-cancelled context stops the running session
//     before it fails; the old client left that session running.
//   - Intentional divergences, pinned elsewhere: the old client dropped a new
//     state when its buffer was full, ServiceSource evicts the oldest for
//     critical states (TestServiceCriticalStateSurvivesSaturatedQueue); it
//     dropped moderations at once, ServiceSource waits
//     moderationDeliveryTimeout first
//     (TestServiceChatSourceModerationWaitIsBounded, SHELL-007); it dropped
//     the oldest queued message on overflow, ServiceSource drops the
//     newest (TestServiceChatSourceHandle).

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

func startServiceIRCClient(t *testing.T, recorder Recorder, transports ...twitch.ChatClient) *IRCSource {
	t.Helper()
	queue := &transportQueue{transports: transports}
	client, err := NewIRCSource(context.Background(), queue.next, []string{"alpha"}, recorder, debuglog.Logger{})
	if err != nil {
		t.Fatalf("NewIRCSource error = %v", err)
	}
	return client
}

// drainStates returns the queued states as status|channel|detail.
func drainStates(client *IRCSource) []string {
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
		{
			name:            "full send queue counts as rate limited",
			sendErr:         twitch.ErrSendQueueFull,
			wantRateLimited: true,
			wantInError:     []string{"too many messages waiting to send"},
		},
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
		if err := client.Reconnect(context.Background()); !errors.Is(err, ErrClosed) {
			t.Errorf("Reconnect after Close = %v, want %v", err, ErrClosed)
		}
		if _, err := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "late"}); !errors.Is(err, ErrDisconnected) {
			t.Errorf("Send after Close = %v, want %v", err, ErrDisconnected)
		}
		if err := client.JoinChannel(context.Background(), "beta"); !errors.Is(err, ErrDisconnected) {
			t.Errorf("JoinChannel after Close = %v, want %v", err, ErrDisconnected)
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
			synctest.Test(t, func(t *testing.T) {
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
				synctest.Wait()

				if got := second.joinedChannels(); !slices.Equal(got, tt.wantJoined) {
					t.Errorf("replayed joins = %v, want %v", got, tt.wantJoined)
				}
				if got := second.departedChannels(); !slices.Equal(got, tt.wantDeparted) {
					t.Errorf("replayed parts = %v, want %v", got, tt.wantDeparted)
				}
			})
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
		if got, want := client.DroppedMessages(), uint64(sent-cap(client.source.streams.messages)); got != want {
			t.Fatalf("dropped after display overflow = %d, want %d", got, want)
		}

		transport.dropped.Store(5)
		transport.emit(twitch.Event{Kind: twitch.EventRaw})
		synctest.Wait()

		if got, want := client.DroppedMessages(), uint64(sent-cap(client.source.streams.messages)+5); got != want {
			t.Errorf("dropped after upstream loss of 5 = %d, want %d", got, want)
		}
		if got := countPrefix(recorder.recorded(), "message:alpha"); got != sent {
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
		for len(client.source.streams.states) < cap(client.source.streams.states) {
			client.source.streams.states <- ConnectionState{Status: ConnectionConnected}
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
		client, err := NewIRCSource(context.Background(), factory.next, []string{"alpha"}, nil, debuglog.Logger{})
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

// TestServiceIRCClientRejoinRunsOffReconnectAndReportsTimeout flips the
// SHELL-028 and SHELL-008 pin. T-008 pinned that readerChanged replayed joins
// on chatservice's goroutine, so a hanging join held Reconnect for the full
// 30s and the failure was dropped. The replay now runs on its own goroutine:
// Reconnect and event delivery do not wait, and when rejoinTimeout expires
// the channel reports ConnectionFailed.
func TestServiceIRCClientRejoinRunsOffReconnectAndReportsTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second := hangingJoinTransport{newFakeTwitchTransport(4)}
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4), second)
		defer client.Close()
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}
		start := time.Now()

		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatalf("Reconnect = %v, want nil", err)
		}
		second.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		second.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "during-rejoin", Channel: "alpha"}})
		synctest.Wait()

		if waited := time.Since(start); waited != 0 {
			t.Errorf("Reconnect and delivery waited %v on the hanging rejoin, want 0 (SHELL-028)", waited)
		}
		select {
		case message := <-client.Messages():
			if message.ID != "during-rejoin" {
				t.Errorf("delivered %q, want during-rejoin", message.ID)
			}
		default:
			t.Error("no message delivered while the rejoin hung (SHELL-028)")
		}
		drainStates(client)
		synctest.Sleep(rejoinTimeout)
		want := "failed|beta|rejoin failed: context deadline exceeded"
		if got := drainStates(client); !slices.Contains(got, want) {
			t.Errorf("states after rejoinTimeout = %q, want %q (SHELL-008)", got, want)
		}
	})
}

// TestServiceIRCClientCloseDuringRejoinLeavesNoGoroutines is the leak check
// for a replay still blocked in Join. Restartable live chat is gone; this
// rejoin goroutine is the owner that Close must stop. The bubble deadlocks
// if that goroutine is still blocked after Close.
func TestServiceIRCClientCloseDuringRejoinLeavesNoGoroutines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4), hangingJoinTransport{newFakeTwitchTransport(4)})
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}
		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		// Close closes this stream. A send still blocked on it deadlocks the bubble.
		for range client.ConnectionStates() {
		}
	})
}

// TestServiceIRCClientCloseDoesNotWaitForAHangingRejoin: Close cancels the
// replay through the source lifetime instead of waiting out rejoinTimeout,
// and the cancelled replay reports nothing.
func TestServiceIRCClientCloseDoesNotWaitForAHangingRejoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4), hangingJoinTransport{newFakeTwitchTransport(4)})
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}
		reconnected := make(chan error, 1)
		go func() { reconnected <- client.Reconnect(context.Background()) }()
		synctest.Wait()
		start := time.Now()

		if err := client.Close(); err != nil {
			t.Fatal(err)
		}

		if waited := time.Since(start); waited >= time.Second {
			t.Errorf("Close waited %v for the hanging rejoin, want under 1s (SHELL-028)", waited)
		}
		if err := <-reconnected; err != nil {
			t.Errorf("Reconnect = %v, want nil", err)
		}
		for state := range client.ConnectionStates() {
			if state.Status == ConnectionFailed {
				t.Errorf("Close reported failure %q, want the cancelled replay silent", state.Detail)
			}
		}
	})
}

// refusingJoinTransport fails every Join with a token in the error text.
type refusingJoinTransport struct{ *fakeTwitchTransport }

func (t refusingJoinTransport) Join(context.Context, ...string) error {
	return errors.New("join refused for oauth:abcdefghijklmnopqrstuvwxyz0123")
}

// TestServiceIRCClientReportsAndLogsAFailedRejoin covers SHELL-008 steps 3-4:
// a failed rejoin marks that channel failed with a redacted detail, and the
// debug log records live_chat.rejoin_failed without the token.
func TestServiceIRCClientReportsAndLogsAFailedRejoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		logger := debuglog.New(&logs, debuglog.Options{Enabled: true})
		queue := &transportQueue{transports: []twitch.ChatClient{newFakeTwitchTransport(4), refusingJoinTransport{newFakeTwitchTransport(4)}}}
		client, err := NewIRCSource(context.Background(), queue.next, []string{"alpha"}, nil, logger)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}

		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		want := "failed|beta|rejoin failed: join refused for <redacted>"
		if got := drainStates(client); !slices.Contains(got, want) {
			t.Errorf("states = %q, want %q", got, want)
		}
		_ = client.Close() // waits for the replay, so logs is safe to read
		log := logs.String()
		if !strings.Contains(log, "live_chat.rejoin_failed") || !strings.Contains(log, `"channel":"beta"`) {
			t.Errorf("debug log %q lacks live_chat.rejoin_failed for beta", log)
		}
		if strings.Contains(log, "abcdefghijklmnopqrstuvwxyz0123") {
			t.Errorf("debug log %q leaks the token", log)
		}
	})
}

// TestServiceIRCClientSupersededRejoinStaysSilent: a replay abandoned because
// its transport was replaced reports nothing, and the replacement replays.
func TestServiceIRCClientSupersededRejoinStaysSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		third := newFakeTwitchTransport(4)
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4), hangingJoinTransport{newFakeTwitchTransport(4)}, third)
		defer client.Close()
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}

		for range 2 {
			if err := client.Reconnect(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		third.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Sleep(rejoinTimeout)

		for _, state := range drainStates(client) {
			if strings.HasPrefix(state, string(ConnectionFailed)) {
				t.Errorf("state %q: the superseded replay reported, want it silent", state)
			}
		}
		if got := third.joinedChannels(); !slices.Equal(got, []string{"beta"}) {
			t.Errorf("replacement joined %v, want [beta]", got)
		}
	})
}

// TestServiceIRCClientReconnectClosesOldTransportFirstAndCanRetry ports the
// restartable-client reconnect tests: the old transport is closed before the
// replacement is dialled, a failed dial reports a redacted failure and leaves
// sends disconnected, and the next reconnect dials and connects again.
func TestServiceIRCClientReconnectClosesOldTransportFirstAndCanRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		factory := &fakeRestartTransportFactory{}
		first := factory.queueTransport(newFakeTwitchTransport(4))
		factory.queueError(errors.New("dial failed access_token=secret-token&client_secret=super-secret"))
		second := factory.queueTransport(newFakeTwitchTransport(4))
		client, err := NewIRCSource(context.Background(), factory.newTransport, []string{"alpha"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		failed := client.Reconnect(context.Background())
		synctest.Wait()
		states := drainStates(client)
		_, sendErr := client.Send(context.Background(), SendRequest{Channel: "alpha", Text: "hello"})
		retried := client.Reconnect(context.Background())
		synctest.Wait()

		if failed == nil || !first.closedCalled() || factory.createdBeforePreviousClose() {
			t.Fatalf("failed Reconnect = %v, first closed %v, dialled before close %v; want an error after closing first", failed, first.closedCalled(), factory.createdBeforePreviousClose())
		}
		last := states[len(states)-1]
		if !strings.HasPrefix(last, string(ConnectionFailed)+"|") || strings.Contains(last, "secret-token") || strings.Contains(last, "super-secret") {
			t.Errorf("last state = %q, want a redacted failure", last)
		}
		if !errors.Is(sendErr, ErrDisconnected) {
			t.Errorf("Send after failed Reconnect = %v, want %v", sendErr, ErrDisconnected)
		}
		if retried != nil || !second.connectCalled() {
			t.Errorf("second Reconnect = %v, replacement connected %v; want nil and connected", retried, second.connectCalled())
		}
	})
}

// TestServiceIRCClientPartEndsOnlyThatChannelsCoverage pins SHELL-005 and
// DATA-036: parting one channel ends its capture with PartChannel, not Stop,
// so the coverage of the other channels stays open.
func TestServiceIRCClientPartEndsOnlyThatChannelsCoverage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := newFakeTwitchTransport(4)
		recorder := &callRecorder{}
		client := startServiceIRCClient(t, recorder, transport)
		defer client.Close()
		transport.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Wait()
		before := len(recorder.recorded())

		if err := client.PartChannel(context.Background(), "alpha"); err != nil {
			t.Fatalf("PartChannel error = %v", err)
		}

		if got, want := recorder.recorded()[before:], []string{"part:alpha"}; !slices.Equal(got, want) {
			t.Fatalf("recorder calls after PartChannel = %v, want %v", got, want)
		}
	})
}

type hookedJoinTransport struct {
	*fakeTwitchTransport
	onJoin func()
	onPart func()
}

func (t *hookedJoinTransport) Join(ctx context.Context, channels ...string) error {
	if t.onJoin != nil {
		t.onJoin()
	}
	return t.fakeTwitchTransport.Join(ctx, channels...)
}

func (t *hookedJoinTransport) Part(ctx context.Context, channel string) error {
	if t.onPart != nil {
		t.onPart()
	}
	return t.fakeTwitchTransport.Part(ctx, channel)
}

func TestIRCSourceReplaysJoinAndPartAcrossRacedTransportSwap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &hookedJoinTransport{fakeTwitchTransport: newFakeTwitchTransport(4)}
		second := newFakeTwitchTransport(4)
		client := startServiceIRCClient(t, nil, first)
		defer client.Close()
		synctest.Wait()

		joinEntered, joinRelease := make(chan struct{}), make(chan struct{})
		first.onJoin = func() { close(joinEntered); <-joinRelease }
		joinDone := make(chan error, 1)
		go func() { joinDone <- client.JoinChannel(t.Context(), "beta") }()
		<-joinEntered
		client.readerChanged(second)
		close(joinRelease)
		if err := <-joinDone; err != nil {
			t.Fatalf("JoinChannel err = %v", err)
		}
		synctest.Wait()
		if !slices.Contains(second.joinedChannels(), "beta") {
			t.Fatalf("replacement transport joined = %v, want beta replayed", second.joinedChannels())
		}

		third := newFakeTwitchTransport(4)
		partEntered, partRelease := make(chan struct{}), make(chan struct{})
		hookedSecond := &hookedJoinTransport{fakeTwitchTransport: second, onPart: func() { close(partEntered); <-partRelease }}
		client.readerChanged(hookedSecond)
		partDone := make(chan error, 1)
		go func() { partDone <- client.PartChannel(t.Context(), "alpha") }()
		<-partEntered
		client.readerChanged(third)
		close(partRelease)
		if err := <-partDone; err != nil {
			t.Fatalf("PartChannel err = %v", err)
		}
		synctest.Wait()
		if !slices.Contains(third.departedChannels(), "alpha") {
			t.Fatalf("replacement transport departed = %v, want alpha replayed", third.departedChannels())
		}
	})
}

func TestNewIRCSourceRejectsNilFactory(t *testing.T) {
	t.Parallel()
	client, err := NewIRCSource(context.Background(), nil, []string{"alpha"}, nil, debuglog.Logger{})
	if err == nil || client != nil {
		t.Fatalf("NewIRCSource(nil factory) = %v, %v; want error", client, err)
	}
}
