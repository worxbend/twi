package livechat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestSharedIRCServiceReconnectReplaysRuntimeChannels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		first, second := newFakeTwitchTransport(16), newFakeTwitchTransport(16)
		count := 0
		var mu sync.Mutex
		factory := func(context.Context) (twitch.ChatClient, error) {
			mu.Lock()
			defer mu.Unlock()
			count++
			if count == 1 {
				return first, nil
			}
			return second, nil
		}
		client, err := NewIRCSource(context.Background(), factory, []string{"alpha"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		first.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "before", Channel: "alpha", Text: "observed"}})
		synctest.Wait()
		select {
		case message := <-client.Messages():
			if message.ID != "before" {
				t.Fatal(message)
			}
		default:
			t.Fatal("shared service did not receive")
		}
		if err := client.JoinChannel(context.Background(), "#Beta"); err != nil {
			t.Fatal(err)
		}
		if err := client.PartChannel(context.Background(), "alpha"); err != nil {
			t.Fatal(err)
		}
		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !first.closedCalled() {
			t.Fatal("replacement started before prior transport closed")
		}
		if got := second.joinedChannels(); len(got) != 1 || got[0] != "beta" {
			t.Fatalf("joins=%v", got)
		}
		if got := second.departedChannels(); len(got) != 1 || got[0] != "alpha" {
			t.Fatalf("parts=%v", got)
		}
		if result, err := client.Send(context.Background(), SendRequest{Channel: "beta", Text: "hello", Action: true}); err != nil || !result.AcceptedAt.IsZero() || result.QueuedAt.IsZero() {
			t.Fatalf("IRC result=%+v err=%v", result, err)
		}
	})
}

// nativeRecorder signals ready events and the end of a generation.
type nativeRecorder struct {
	ready chan string
	lost  chan struct{}
}

func (r *nativeRecorder) Offer(e chatservice.Event) {
	if e.Kind == chatservice.EventReceived && e.Twitch.Kind == twitch.EventChannelReady {
		r.ready <- e.Twitch.RoomState.Channel
	}
}
func (r *nativeRecorder) PartChannel(string, time.Time) {}
func (r *nativeRecorder) JoinChannel(string)            {}
func (r *nativeRecorder) Stop(time.Time)                { r.lost <- struct{}{} }
func (r *nativeRecorder) Errors() <-chan error          { return nil }

func TestSharedServiceTerminalFailureEndsRecordingCoverage(t *testing.T) {
	t.Parallel()
	reader := newFakeTwitchTransport(8)
	recorder := &nativeRecorder{ready: make(chan string, 8), lost: make(chan struct{}, 8)}
	source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return reader, nil }})
	}, "eventsub", recorder)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	reader.emit(twitch.Event{Kind: twitch.EventChannelReady, RoomState: twitch.RoomState{Channel: "alpha"}})
	select {
	case <-recorder.ready:
	case <-time.After(time.Second):
		t.Fatal("readiness not recorded")
	}
	reader.emit(twitch.Event{Kind: twitch.EventError, Err: twitch.ErrAuthFailed})
	select {
	case <-recorder.lost:
	case <-time.After(time.Second):
		t.Fatal("terminal failure left coverage open")
	}
}

func TestSharedIRCServiceStartsWithChannelPicker(t *testing.T) {
	t.Parallel()
	reader := newFakeTwitchTransport(8)
	client, err := NewIRCSource(context.Background(), func(context.Context) (twitch.ChatClient, error) { return reader, nil }, nil, nil, debuglog.Logger{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.JoinChannel(context.Background(), "alpha"); err != nil {
		t.Fatal(err)
	}
	reader.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
	reader.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "opened", Channel: "alpha", Text: "joined from picker"}})
	select {
	case message := <-client.Messages():
		if message.ID != "opened" {
			t.Fatal(message)
		}
	case <-time.After(time.Second):
		t.Fatal("picker join did not receive")
	}
}

func TestSharedSourceCloseCancelsBlockedManualReconnect(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		initial := newFakeTwitchTransport(4)
		blocked := newBlockingConnectTransport()
		calls := 0
		var mu sync.Mutex
		factory := func(context.Context) (twitch.ChatClient, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls == 1 {
				return initial, nil
			}
			return blocked, nil
		}
		source, err := NewIRCSource(context.Background(), factory, []string{"alpha"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		reconnected := make(chan error, 1)
		go func() { reconnected <- source.Reconnect(context.Background()) }()
		synctest.Wait()
		select {
		case <-blocked.connectEntered:
		default:
			t.Fatal("replacement did not reach startup")
		}
		start := time.Now()
		// Close runs here, not on another goroutine: it takes the lifecycle
		// mutex the reconnect goroutine still holds, and a mutex wait is not
		// a durable bubble block.
		if err := source.Close(); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(start); waited >= time.Second {
			t.Fatalf("Close waited %v for reconnect startup deadline", waited)
		}
		synctest.Wait()
		select {
		case err := <-reconnected:
			if err == nil {
				t.Fatal("cancelled reconnect succeeded")
			}
		default:
			t.Fatal("reconnect did not observe close")
		}
		if !blocked.closedCalled() {
			t.Fatal("close leaked replacement transport")
		}
	})
}

// TestServiceChatSourceReconnectWithCancelledContextKeepsSession covers a
// regression from the deleted chat client: Reconnect tore the live session
// down before noticing its context was already cancelled, so a dead request
// left chat stopped and reported "failed: context canceled".
func TestServiceChatSourceReconnectWithCancelledContextKeepsSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		first := newFakeTwitchTransport(4)
		var dials atomic.Int32
		source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) {
				if dials.Add(1) > 1 {
					return newFakeTwitchTransport(4), nil
				}
				return first, nil
			}})
		}, "irc", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Wait()
		for len(source.ConnectionStates()) > 0 {
			<-source.ConnectionStates()
		}

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		reconnectErr := source.Reconnect(cancelled)
		synctest.Wait()

		if !errors.Is(reconnectErr, context.Canceled) {
			t.Fatalf("Reconnect(cancelled) = %v, want %v", reconnectErr, context.Canceled)
		}
		if n := len(source.ConnectionStates()); n != 0 {
			t.Errorf("Reconnect(cancelled) emitted %d states (first %+v), want none", n, <-source.ConnectionStates())
		}
		if first.closedCalled() || dials.Load() != 1 {
			t.Fatalf("session closed %v, dials %d; want the running session kept and no new dial", first.closedCalled(), dials.Load())
		}
		first.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "after", Channel: "alpha", Text: "still live"}})
		synctest.Wait()
		select {
		case message := <-source.Messages():
			if message.ID != "after" {
				t.Errorf("message = %q, want %q", message.ID, "after")
			}
		default:
			t.Error("no message after Reconnect(cancelled); the session stopped")
		}
	})
}

// TestServiceChatSourceReconnectReturnsCredentialSafeDialError: a dial error
// can carry the OAuth token, and Reconnect's caller may log err.Error(). The
// returned error and the failed state's Err must print redacted text while
// errors.Is still reaches the dial error.
func TestServiceChatSourceReconnectReturnsCredentialSafeDialError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const token = "oauth:abcdefghijklmnopqrstuvwxyz0123"
		dialErr := errors.New("dial failed " + token)
		var dials atomic.Int32
		source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) {
				if dials.Add(1) > 1 {
					return nil, dialErr
				}
				return newFakeTwitchTransport(4), nil
			}})
		}, "irc", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()

		reconnectErr := source.Reconnect(context.Background())
		synctest.Wait()
		var failed ConnectionState
		for len(source.ConnectionStates()) > 0 {
			if state := <-source.ConnectionStates(); state.Status == ConnectionFailed {
				failed = state
			}
		}

		if !errors.Is(reconnectErr, dialErr) {
			t.Fatalf("Reconnect = %v, want it to wrap the dial error", reconnectErr)
		}
		for _, text := range []string{reconnectErr.Error(), fmt.Sprintf("%v", reconnectErr), fmt.Sprintf("%+v", reconnectErr)} {
			if strings.Contains(text, token) {
				t.Errorf("Reconnect error text %q leaks the token", text)
			}
		}
		if failed.Err == nil || strings.Contains(failed.Err.Error(), token) || !errors.Is(failed.Err, dialErr) {
			t.Errorf("failed state Err = %v, want a redacted error wrapping the dial error", failed.Err)
		}
		// completeReconnect labels the failure with SafeDetail.
		if got, want := SafeDetail(reconnectErr), SafeDetail(dialErr); got != want {
			t.Errorf("reconnect label detail = %q, want unchanged %q", got, want)
		}
	})
}

// TestNewServiceChatSourceReturnsCredentialSafeStartError: the CLI prints
// and logs the start error, and a dial error can carry the OAuth token. The
// text must be redacted while errors.Is still reaches the cause.
func TestNewServiceChatSourceReturnsCredentialSafeStartError(t *testing.T) {
	t.Parallel()
	const token = "oauth:abcdefghijklmnopqrstuvwxyz0123"
	dialErr := errors.New("dial failed " + token)

	_, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
		return nil, dialErr
	}, "irc", nil)

	if !errors.Is(err, dialErr) {
		t.Fatalf("NewServiceSource = %v, want it to wrap the dial error", err)
	}
	for _, text := range []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err)} {
		if strings.Contains(text, token) {
			t.Errorf("start error text %q leaks the token", text)
		}
	}
}

// TestNewServiceChatSourceKeepsAuthStartErrorHint: `twi chat --transport`
// prints the start error as is, so redaction must not replace an auth
// failure's login hint with the generic IRC label.
func TestNewServiceChatSourceKeepsAuthStartErrorHint(t *testing.T) {
	t.Parallel()
	authErr := fmt.Errorf("auth_scope_missing: requires [user:read:chat]; run twi login --capability eventsub-read: %w", twitch.ErrAuthFailed)

	_, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
		return nil, authErr
	}, "eventsub", nil)

	if err == nil || err.Error() != authErr.Error() || !twitch.IsAuthError(err) {
		t.Fatalf("NewServiceSource = %v, want %q kept as an auth error", err, authErr)
	}
}

type panickingRecorder struct{}

func (panickingRecorder) Offer(chatservice.Event)       { panic("service loop boom") }
func (panickingRecorder) PartChannel(string, time.Time) {}
func (panickingRecorder) JoinChannel(string)            {}
func (panickingRecorder) Stop(time.Time)                {}
func (panickingRecorder) Errors() <-chan error          { return nil }

func TestServiceSourcePanicBecomesConnectionFailure(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	reader := newFakeTwitchTransport(4)
	source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return reader, nil }})
	}, "eventsub", panickingRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	reader.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "boom", Channel: "alpha", Text: "hi"}})

	deadline := time.After(2 * time.Second)
	for {
		select {
		case state := <-source.ConnectionStates():
			if state.Status == ConnectionFailed && state.Detail == connectionInternalError && state.Err == nil {
				if !strings.Contains(logs.String(), "service loop boom") {
					t.Fatalf("panic log = %q, want the recovered value", logs.String())
				}
				return
			}
		case <-deadline:
			t.Fatal("panic in the service loop did not report a connection failure")
		}
	}
}

type panickingJoinTransport struct{ *fakeTwitchTransport }

func (panickingJoinTransport) Join(context.Context, ...string) error { panic("rejoin boom") }

func TestIRCRejoinPanicBecomesConnectionFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(previous) })

		initial := newFakeTwitchTransport(4)
		replacement := panickingJoinTransport{fakeTwitchTransport: newFakeTwitchTransport(4)}
		calls := 0
		var mu sync.Mutex
		factory := func(context.Context) (twitch.ChatClient, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls == 1 {
				return initial, nil
			}
			return replacement, nil
		}
		client, err := NewIRCSource(context.Background(), factory, []string{"alpha"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		initial.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "before", Channel: "alpha", Text: "observed"}})
		synctest.Wait()
		select {
		case message := <-client.Messages():
			if message.ID != "before" {
				t.Fatal(message)
			}
		default:
			t.Fatal("shared service did not receive")
		}
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatal(err)
		}
		if err := client.Reconnect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		found := false
		for len(client.ConnectionStates()) > 0 {
			state := <-client.ConnectionStates()
			if state.Detail == connectionInternalError {
				found = true
			}
		}
		if !found {
			t.Fatal("panic in rejoin did not report a connection failure")
		}
		if !strings.Contains(logs.String(), "rejoin boom") {
			t.Fatalf("panic log = %q, want the recovered value", logs.String())
		}
	})
}

func TestServiceCriticalStateSurvivesSaturatedQueue(t *testing.T) {
	t.Parallel()
	source := &ServiceSource{parent: context.Background(), streams: sourceStreams{states: make(chan ConnectionState, 128)}}
	for range cap(source.streams.states) {
		source.emitState(context.Background(), ConnectionState{Status: ConnectionConnected, Detail: "old readiness"})
	}
	// A failed manual request has a canceled context, while the UI remains alive.
	request, cancel := context.WithCancel(context.Background())
	cancel()
	source.emitState(request, ConnectionState{Status: ConnectionFailed, Detail: "terminal capability failure"})
	found := false
	for range cap(source.streams.states) {
		state := <-source.streams.states
		if state.Status == ConnectionFailed && state.Detail == "terminal capability failure" {
			found = true
		}
	}
	if !found {
		t.Fatal("terminal failure vanished behind readiness backlog")
	}
}
func TestServiceReadinessStatesAreNotDuplicated(t *testing.T) {
	t.Parallel()
	source := &ServiceSource{
		parent:  context.Background(),
		streams: sourceStreams{states: make(chan ConnectionState, 128)},
		gen:     generationState{readyChannels: map[string]bool{}},
	}
	for i := range 100 {
		channel := fmt.Sprintf("channel_%d", i)
		source.handle(context.Background(), chatservice.Event{Kind: chatservice.EventReady, Channel: channel})
		source.handle(context.Background(), chatservice.Event{Kind: chatservice.EventReceived, Twitch: twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}}})
	}
	if len(source.streams.states) != 100 {
		t.Fatalf("readiness queue=%d want100", len(source.streams.states))
	}
}

// TestServiceSourceCloseLeavesNoGoroutines is the leak check for the event
// goroutine ServiceSource starts. The bubble deadlocks if Close leaves it blocked.
func TestServiceSourceCloseLeavesNoGoroutines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := newFakeTwitchTransport(4)
		source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}, "eventsub", nil)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		if err := source.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if _, open := <-source.Messages(); open {
			t.Fatal("Close left Messages open")
		}
	})
}

type secretPanickingRecorder struct{ msg string }

func (r secretPanickingRecorder) Offer(chatservice.Event)     { panic(r.msg) }
func (secretPanickingRecorder) PartChannel(string, time.Time) {}
func (secretPanickingRecorder) JoinChannel(string)            {}
func (secretPanickingRecorder) Stop(time.Time)                {}
func (secretPanickingRecorder) Errors() <-chan error          { return nil }

func TestServiceSourcePanicRedactsLogsIncludesStackAndCancelsGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const token = "oauth:abcdefghijklmnopqrstuvwxyz0123"
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(previous) })

		reader := newFakeTwitchTransport(4)
		source, err := NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}, "eventsub", secretPanickingRecorder{msg: "boom " + token})
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()

		reader.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "boom", Channel: "alpha", Text: "hi"}})
		synctest.Wait()

		if !reader.closedCalled() {
			t.Fatal("panic did not cancel and close the underlying chatservice generation before Close")
		}
		logged := logs.String()
		if strings.Contains(logged, token) {
			t.Fatalf("panic log leaked token: %q", logged)
		}
		if !strings.Contains(logged, "stack=") {
			t.Fatalf("panic log missing stack trace: %q", logged)
		}
	})
}
