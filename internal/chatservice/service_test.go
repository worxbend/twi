package chatservice

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type fakeClient struct {
	events    chan twitch.Event
	drops     atomic.Uint64
	malformed atomic.Uint64
	closed    atomic.Bool
}

func (f *fakeClient) Connect(context.Context) (<-chan twitch.Event, error) { return f.events, nil }
func (f *fakeClient) Send(context.Context, twitch.OutboundMessage) error   { return nil }
func (f *fakeClient) Close() error                                         { f.closed.Store(true); return nil }
func (f *fakeClient) DroppedEvents() uint64                                { return f.drops.Load() }
func (f *fakeClient) MalformedNotifications() uint64                       { return f.malformed.Load() }
func receive(t *testing.T, events <-chan Event) Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(time.Second):
		t.Fatal("service event timeout")
		return Event{}
	}
}
func TestReadinessRequiresEveryRoomState(t *testing.T) {
	client := &fakeClient{events: make(chan twitch.Event, 8)}
	service, err := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha", "beta"), ConnectTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := service.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventConnect}}
	if e := receive(t, events); e.Kind != EventReceived {
		t.Fatalf("registration marked ready: %+v", e)
	}
	client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	if e := receive(t, events); e.Kind != EventReady || e.Channel != "alpha" {
		t.Fatalf("readiness: %+v", e)
	}
	receive(t, events)
	if e := receive(t, events); e.Kind != EventFailed {
		t.Fatalf("missing beta did not time out: %+v", e)
	}
}
func TestDropsReportedWithoutNextMessage(t *testing.T) {
	client := &fakeClient{events: make(chan twitch.Event, 8)}
	service, _ := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha")})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, _ := service.Run(ctx)
	client.drops.Store(7)
	if e := receive(t, events); e.Kind != EventGap || e.Lost != 7 {
		t.Fatalf("loss not reported: %+v", e)
	}
}
func TestHourlyAuthFailureEndsCapture(t *testing.T) {
	client := &fakeClient{events: make(chan twitch.Event, 8)}
	var calls atomic.Int32
	service, _ := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha"), ValidationInterval: time.Millisecond, Validate: func(context.Context) error {
		if calls.Add(1) > 1 {
			return errors.New("revoked")
		}
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := service.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if e := receive(t, events); e.Kind != EventGap || e.Gap != GapAuthorizationFailed {
		t.Fatalf("gap: %+v", e)
	}
	if e := receive(t, events); e.Kind != EventFailed {
		t.Fatalf("failure: %+v", e)
	}
}
func TestReconnectCreatesGapAndRechecksQuietReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &fakeClient{events: make(chan twitch.Event, 8)}
		second := &fakeClient{events: make(chan twitch.Event, 8)}
		var calls int
		service, err := New(Config{Factory: func(context.Context) (Reader, error) {
			calls++
			if calls == 1 {
				return first, nil
			}
			return second, nil
		}, Channels: twitchtest.MustChannels("alpha"), ConnectTimeout: 30 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		first.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
		synctest.Wait()
		<-events
		<-events
		first.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}}
		synctest.Wait()
		if e := <-events; e.Kind != EventGap {
			t.Fatalf("reconnect missed gap: %+v", e)
		}
		// Backoff plus the quiet replacement's readiness deadline.
		synctest.Sleep(time.Second)
		if e := <-events; e.Kind != EventFailed {
			t.Fatalf("quiet replacement falsely ready: %+v", e)
		}
		if !first.closed.Load() {
			t.Fatal("old transport not closed")
		}
	})
}

func TestPartialReadinessExcludesUnavailableChannel(t *testing.T) {
	client := &fakeClient{events: make(chan twitch.Event, 8)}
	service, _ := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha", "beta"), AllowPartial: true, ConnectTimeout: 10 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, _ := service.Run(ctx)
	client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	receive(t, events)
	receive(t, events)
	if e := receive(t, events); e.Kind != EventUnavailable || e.Channel != "beta" {
		t.Fatalf("missing exclusion: %+v", e)
	}
	client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Text: "still live"}}
	if e := receive(t, events); e.Kind != EventReceived || e.Twitch.Message.Text != "still live" {
		t.Fatalf("healthy channel stopped: %+v", e)
	}
}

type partiallyResolvedReader struct {
	*fakeClient
	unavailable []string
}

func (p *partiallyResolvedReader) UnavailableChannels() []string { return p.unavailable }
func TestIdentityExclusionDoesNotWaitForReadinessTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &partiallyResolvedReader{fakeClient: &fakeClient{events: make(chan twitch.Event, 8)}, unavailable: []string{"missing"}}
		service, _ := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha", "missing"), AllowPartial: true, ConnectTimeout: 10 * time.Millisecond})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if e := receive(t, events); e.Kind != EventUnavailable || e.Channel != "missing" {
			t.Fatalf("exclusion=%+v", e)
		}
		client.events <- twitch.Event{Kind: twitch.EventChannelReady, RoomState: twitch.RoomState{Channel: "alpha"}}
		if e := receive(t, events); e.Kind != EventReady {
			t.Fatalf("healthy channel=%+v", e)
		}
		receive(t, events)
		synctest.Sleep(15 * time.Millisecond)
		client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Text: "ready after deadline"}}
		if e := receive(t, events); e.Kind != EventReceived || e.Twitch.Message.Text != "ready after deadline" {
			t.Fatalf("excluded identity blocked readiness=%+v", e)
		}
	})
}

func TestStartupAuthRetriesPreserveInitialReadinessDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{events: make(chan twitch.Event, 8)}
		service, err := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha"), ConnectTimeout: 20 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 4 {
			client.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect, Reason: "refreshing access token"}}
			synctest.Sleep(5 * time.Millisecond)
		}
		synctest.Wait()
		for {
			select {
			case e, ok := <-events:
				if !ok {
					t.Fatal("startup retries ended without EventFailed")
				}
				if e.Kind == EventGap {
					t.Fatalf("startup refresh became capture gap: %+v", e)
				}
				if e.Kind == EventFailed {
					return
				}
			default:
				t.Fatal("startup retries renewed initial timeout")
			}
		}
	})
}
func TestReconnectAfterObservedRecordRequiresGapBeforeReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{events: make(chan twitch.Event, 8)}
		service, err := New(Config{Factory: func(context.Context) (Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha", "beta")})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Text: "observed"}}
		synctest.Wait()
		if e := <-events; e.Kind != EventReceived {
			t.Fatalf("message=%+v", e)
		}
		client.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect}}
		synctest.Wait()
		if e := <-events; e.Kind != EventGap {
			t.Fatalf("observed prefix lost gap: %+v", e)
		}
	})
}

func TestEmptySelectionReconnectHasNoChannelReadinessDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := &fakeClient{events: make(chan twitch.Event, 4)}
		replacement := &fakeClient{events: make(chan twitch.Event, 4)}
		calls := 0
		service, err := New(Config{AllowEmptySelection: true, ConnectTimeout: 10 * time.Millisecond, Factory: func(context.Context) (Reader, error) {
			calls++
			if calls == 1 {
				return first, nil
			}
			return replacement, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		first.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}}
		// A replacement connection is confirmed without joining any channel.
		replacement.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventConnect}}
		replacement.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect}}
		synctest.Sleep(time.Second)
		confirmed := false
		for !confirmed {
			select {
			case event := <-events:
				if event.Kind == EventFailed {
					t.Fatalf("empty reconnect failed: %v", event.Err)
				}
				if event.Kind == EventReceived && event.Twitch.Kind == twitch.EventConnection && event.Twitch.Connection.Type == twitch.ConnectionEventReconnect {
					confirmed = true
				}
			default:
				t.Fatal("empty reconnect did not complete")
			}
		}
		synctest.Sleep(50 * time.Millisecond)
		select {
		case event := <-events:
			if event.Kind == EventFailed {
				t.Fatalf("invented empty-channel readiness deadline: %v", event.Err)
			}
		default:
		}
	})
}

// The run pins below record the exact Event sequence Service.run emits for each
// path through its loop: readiness, the readiness deadline, partial capture,
// disconnect and reconnect, auth failure, retry exhaustion and overflow. They
// run in a synctest bubble, so timers, tickers and time.Now are fake and the
// deadline, backoff and loss windows are deterministic.

// pinTimeout is the ConnectTimeout every run pin uses unless it sets its own.
const pinTimeout = time.Second

type runStep func(h *runHarness)

type runScenario struct {
	name    string
	config  Config // the harness sets Factory, ReaderChanged and Validate
	readers int
	wrap    func(f *fakeClient) Reader // optional capability wrapper for reader 0
	// failDials maps a zero-based Factory call to the error it returns.
	failDials map[int]error
	// rejectRevalidation fails every Validate call after the startup one.
	rejectRevalidation bool
	steps              []runStep
	want               runTrace
	wantErrIs          error
}

type runTrace struct {
	Events  []string // describeEvent of each emitted Event, in order
	Readers []string // ReaderChanged arguments: "reader<i>" or "nil"
	Closed  []int    // indexes of readers whose Close ran
	Done    bool     // run closed its output before the test cancelled it
	LastErr error    // Err of the last EventFailed, if any
}

type runHarness struct {
	fakes   []*fakeClient
	readers []Reader
	mu      sync.Mutex
	trace   runTrace
}

func newRunHarness(sc runScenario) *runHarness {
	h := &runHarness{}
	for i := range max(sc.readers, 1) {
		fake := &fakeClient{events: make(chan twitch.Event, 8)}
		var reader Reader = fake
		if i == 0 && sc.wrap != nil {
			reader = sc.wrap(fake)
		}
		h.fakes = append(h.fakes, fake)
		h.readers = append(h.readers, reader)
	}
	return h
}

func (h *runHarness) config(sc runScenario) Config {
	config := sc.config
	if config.ConnectTimeout == 0 {
		config.ConnectTimeout = pinTimeout
	}
	dials, next := 0, 0
	config.Factory = func(context.Context) (Reader, error) {
		attempt := dials
		dials++
		if err := sc.failDials[attempt]; err != nil {
			return nil, err
		}
		if next == len(h.readers) {
			return nil, errors.New("harness has no reader left")
		}
		next++
		return h.readers[next-1], nil
	}
	if sc.rejectRevalidation {
		validations := 0
		config.Validate = func(context.Context) error {
			validations++
			if validations > 1 {
				return errors.New("token revoked")
			}
			return nil
		}
	}
	config.ReaderChanged = h.readerChanged
	return config
}

func (h *runHarness) readerChanged(reader Reader) {
	name := "nil"
	if reader != nil {
		name = fmt.Sprintf("reader%d", slices.Index(h.readers, reader))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.trace.Readers = append(h.trace.Readers, name)
}

func (h *runHarness) collect(events <-chan Event, done chan<- struct{}) {
	defer close(done)
	for e := range events {
		h.mu.Lock()
		h.trace.Events = append(h.trace.Events, describeEvent(e))
		if e.Kind == EventFailed {
			h.trace.LastErr = e.Err
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.trace.Done = true
}

func (h *runHarness) snapshot() runTrace {
	h.mu.Lock()
	defer h.mu.Unlock()
	trace := runTrace{Events: slices.Clone(h.trace.Events), Readers: slices.Clone(h.trace.Readers), Done: h.trace.Done, LastErr: h.trace.LastErr}
	for i, fake := range h.fakes {
		if fake.closed.Load() {
			trace.Closed = append(trace.Closed, i)
		}
	}
	return trace
}

func describeEvent(e Event) string {
	parts := []string{string(e.Kind)}
	if e.Kind == EventReceived {
		parts = append(parts, string(e.Twitch.Kind))
		if e.Twitch.Kind == twitch.EventConnection {
			parts = append(parts, string(e.Twitch.Connection.Type))
		}
	}
	if e.Channel != "" {
		parts = append(parts, e.Channel)
	}
	if e.Reason != "" {
		parts = append(parts, e.Reason)
	}
	if e.Gap != "" {
		parts = append(parts, string(e.Gap))
	}
	if e.Lost != 0 {
		parts = append(parts, fmt.Sprintf("lost=%d", e.Lost))
	}
	if e.Skipped != 0 {
		parts = append(parts, fmt.Sprintf("skipped=%d", e.Skipped))
	}
	if !e.Since.IsZero() {
		parts = append(parts, "window="+e.At.Sub(e.Since).String())
	}
	if e.Err != nil {
		parts = append(parts, "err="+e.Err.Error())
	}
	return strings.Join(parts, " ")
}

func stepSend(reader int, e twitch.Event) runStep {
	return func(h *runHarness) { h.fakes[reader].events <- e }
}

func stepCloseUpstream(reader int) runStep {
	return func(h *runHarness) { close(h.fakes[reader].events) }
}

func stepDrops(reader int, total uint64) runStep {
	return func(h *runHarness) { h.fakes[reader].drops.Store(total) }
}

func stepMalformed(reader int, total uint64) runStep {
	return func(h *runHarness) { h.fakes[reader].malformed.Store(total) }
}

func stepAdvance(d time.Duration) runStep {
	return func(*runHarness) { synctest.Sleep(d) }
}

func upConnection(kind twitch.ConnectionEventType, err error) twitch.Event {
	return twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: kind, Err: err}}
}

func upRoomState(channel string) twitch.Event {
	return twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}}
}

func upMessage(channel string) twitch.Event {
	return twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: channel, Text: "hi"}}
}

type terminalReader struct {
	*fakeClient
	err error
}

func (r *terminalReader) TerminalError() error { return r.err }

var (
	errDialRefused = errors.New("dial refused")
	pinReady       = []string{"ready alpha", "event room_state"}
	pinDeadline    = "error err=chat channel readiness timed out after 1s"
)

// pinEvents joins event groups into one expected sequence.
func pinEvents(groups ...[]string) []string { return slices.Concat(groups...) }

var runScenarios = []runScenario{
	{
		name:   "every channel ready",
		config: Config{Channels: twitchtest.MustChannels("alpha", "beta")},
		steps: []runStep{
			stepSend(0, upConnection(twitch.ConnectionEventConnect, nil)), stepSend(0, upRoomState("alpha")),
			stepSend(0, upRoomState("Beta")), stepAdvance(2 * time.Second), stepSend(0, upMessage("alpha")),
		},
		want: runTrace{Events: []string{
			"event connection connect", "ready alpha", "event room_state", "ready beta", "event room_state", "event message",
		}, Readers: []string{"reader0"}},
	},
	{
		name:   "readiness deadline fails a full capture",
		config: Config{Channels: twitchtest.MustChannels("alpha", "beta")},
		steps:  []runStep{stepSend(0, upRoomState("alpha")), stepAdvance(2 * time.Second)},
		want: runTrace{Events: pinEvents(pinReady, []string{pinDeadline}),
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "readiness deadline excludes unready channels from a partial capture",
		config: Config{Channels: twitchtest.MustChannels("alpha", "beta"), AllowPartial: true},
		steps:  []runStep{stepSend(0, upRoomState("alpha")), stepAdvance(2 * time.Second), stepSend(0, upMessage("alpha"))},
		want: runTrace{Events: pinEvents(pinReady, []string{"unavailable beta channel readiness timed out", "event message"}),
			Readers: []string{"reader0"}},
	},
	{
		name:   "readiness deadline fails a partial capture with nothing ready",
		config: Config{Channels: twitchtest.MustChannels("alpha", "beta"), AllowPartial: true},
		steps:  []runStep{stepAdvance(2 * time.Second)},
		want:   runTrace{Events: []string{pinDeadline}, Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "unavailable identity is excluded before readiness",
		config: Config{Channels: twitchtest.MustChannels("alpha", "missing"), AllowPartial: true},
		wrap: func(f *fakeClient) Reader {
			return &partiallyResolvedReader{fakeClient: f, unavailable: []string{"Missing"}}
		},
		steps: []runStep{stepSend(0, upRoomState("alpha")), stepAdvance(2 * time.Second)},
		want: runTrace{Events: pinEvents([]string{"unavailable missing channel identity unavailable"}, pinReady),
			Readers: []string{"reader0"}},
	},
	{
		name:    "disconnect after readiness reconnects behind a gap",
		config:  Config{Channels: twitchtest.MustChannels("alpha")},
		readers: 2,
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)),
			stepAdvance(time.Second), stepSend(1, upRoomState("alpha")),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected"}, pinReady),
			Readers: []string{"reader0", "nil", "reader1"}, Closed: []int{0}},
	},
	{
		name:    "closed upstream reconnects behind a gap",
		config:  Config{Channels: twitchtest.MustChannels("alpha")},
		readers: 2,
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepCloseUpstream(0), stepAdvance(time.Second), stepSend(1, upRoomState("alpha")),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected"}, pinReady),
			Readers: []string{"reader0", "nil", "reader1"}, Closed: []int{0}},
	},
	{
		name:   "terminal error on a closed upstream ends the run",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		wrap: func(f *fakeClient) Reader {
			return &terminalReader{fakeClient: f, err: errors.New("subscription revoked")}
		},
		steps: []runStep{stepCloseUpstream(0)},
		want: runTrace{Events: []string{"error err=subscription revoked"},
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "auth failure notice ends the run",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps:  []runStep{stepSend(0, twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{AuthFailed: true}})},
		want: runTrace{Events: []string{"error err=twitch authentication failed"},
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "error event ends the run with its error",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps:  []runStep{stepSend(0, twitch.Event{Kind: twitch.EventError, Err: errors.New("transport broke")})},
		want: runTrace{Events: []string{"error err=transport broke"},
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "auth failure disconnect ends the run without a gap",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps: []runStep{
			stepSend(0, upRoomState("alpha")),
			stepSend(0, upConnection(twitch.ConnectionEventDisconnect, fmt.Errorf("login: %w", twitch.ErrAuthFailed))),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"error err=login: twitch authentication failed"}),
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:      "auth failure while reconnecting ends the run",
		config:    Config{Channels: twitchtest.MustChannels("alpha")},
		failDials: map[int]error{1: fmt.Errorf("refresh: %w", twitch.ErrAuthFailed)},
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)),
			stepAdvance(time.Second),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected", "error err=refresh: twitch authentication failed"}),
			Readers: []string{"reader0", "nil", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:      "reconnect attempts run out",
		config:    Config{Channels: twitchtest.MustChannels("alpha"), MaxReconnects: 2},
		failDials: map[int]error{1: errDialRefused, 2: fmt.Errorf("s3cr3t-token: %w", errDialRefused)},
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)),
			stepAdvance(2 * time.Second),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected", "error err=chat reconnect attempts exhausted"}),
			Readers: []string{"reader0", "nil", "nil"}, Closed: []int{0}, Done: true},
		wantErrIs: errDialRefused,
	},
	{
		name:    "startup reconnect keeps the initial readiness deadline",
		config:  Config{Channels: twitchtest.MustChannels("alpha")},
		readers: 2,
		steps:   []runStep{stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)), stepAdvance(2 * time.Second)},
		want: runTrace{Events: []string{pinDeadline},
			Readers: []string{"reader0", "nil", "reader1", "nil"}, Closed: []int{0, 1}, Done: true},
	},
	{
		name:   "startup readiness expires while retrying",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps:  []runStep{stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)), stepAdvance(2 * time.Second)},
		want: runTrace{Events: []string{"error err=chat startup readiness timed out"},
			Readers: []string{"reader0", "nil", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "overflow is reported on the loss tick and before the next event",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps: []runStep{
			stepDrops(0, 5), stepAdvance(100 * time.Millisecond), stepDrops(0, 7), stepSend(0, upMessage("alpha")),
		},
		want: runTrace{Events: []string{
			"gap upstream_overflow lost=5 window=100ms", "gap upstream_overflow lost=2 window=0s", "event message",
		}, Readers: []string{"reader0"}},
	},
	{
		// T-198: a skipped notification is not an overflow, so it must not
		// become an upstream_overflow gap.
		name:   "malformed notifications are counted on the loss tick, never as a gap",
		config: Config{Channels: twitchtest.MustChannels("alpha")},
		steps: []runStep{
			stepMalformed(0, 5), stepAdvance(100 * time.Millisecond), stepMalformed(0, 7), stepSend(0, upMessage("alpha")),
		},
		want: runTrace{Events: []string{"malformed skipped=5", "malformed skipped=2", "event message"},
			Readers: []string{"reader0"}},
	},
	{
		name:    "a replacement reader's malformed count starts from zero",
		config:  Config{Channels: twitchtest.MustChannels("alpha")},
		readers: 2,
		steps: []runStep{
			stepMalformed(0, 3), stepSend(0, upRoomState("alpha")), stepCloseUpstream(0), stepAdvance(time.Second),
			stepMalformed(1, 1), stepSend(1, upRoomState("alpha")),
		},
		want: runTrace{Events: pinEvents([]string{"malformed skipped=3"}, pinReady, []string{"gap disconnected", "malformed skipped=1"}, pinReady),
			Readers: []string{"reader0", "nil", "reader1"}, Closed: []int{0}},
	},
	{
		name:   "transport reconnect after an observed record is a gap",
		config: Config{Channels: twitchtest.MustChannels("alpha", "beta")},
		steps:  []runStep{stepSend(0, upMessage("alpha")), stepSend(0, upConnection(twitch.ConnectionEventReconnect, nil))},
		want: runTrace{Events: []string{"event message", "gap reconnecting", "event connection reconnect"},
			Readers: []string{"reader0"}},
	},
	{
		name:               "failed revalidation ends the run",
		config:             Config{Channels: twitchtest.MustChannels("alpha"), ValidationInterval: time.Second},
		rejectRevalidation: true,
		steps:              []runStep{stepSend(0, upRoomState("alpha")), stepAdvance(time.Second)},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap authorization_failed err=token revoked", "error err=token revoked"}),
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
	},
	{
		name:   "empty selection has no readiness deadline",
		config: Config{AllowEmptySelection: true},
		steps:  []runStep{stepSend(0, upConnection(twitch.ConnectionEventConnect, nil)), stepAdvance(2 * time.Second)},
		want:   runTrace{Events: []string{"event connection connect"}, Readers: []string{"reader0"}},
	},
}

func TestRunEventSequences(t *testing.T) {
	for _, sc := range runScenarios {
		t.Run(sc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := runPinned(t, sc)
				if !slices.Equal(got.Events, sc.want.Events) || !slices.Equal(got.Readers, sc.want.Readers) ||
					!slices.Equal(got.Closed, sc.want.Closed) || got.Done != sc.want.Done {
					t.Errorf("trace\n got: %+v\nwant: %+v", got, sc.want)
				}
				if sc.wantErrIs != nil && !errors.Is(got.LastErr, sc.wantErrIs) {
					t.Errorf("LastErr = %v, want errors.Is(%v)", got.LastErr, sc.wantErrIs)
				}
			})
		})
	}
}

// runPinned runs one scenario inside the caller's bubble and returns the trace
// observed after its last step, before the test cancels the run.
func runPinned(t *testing.T, sc runScenario) runTrace {
	t.Helper()
	h := newRunHarness(sc)
	service, err := New(h.config(sc))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := service.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go h.collect(events, done)
	synctest.Wait()
	for _, step := range sc.steps {
		step(h)
		synctest.Wait()
	}
	trace := h.snapshot()
	cancel()
	<-done
	return trace
}

// TestChatServiceCloseStopsWorkers cancels a run blocked in reconnect backoff.
// The service has no Close: cancel is that Close, and the run must return.
// The bubble deadlocks if the run is still blocked after cancel.
func TestChatServiceCloseStopsWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := &fakeClient{events: make(chan twitch.Event, 1)}
		service, err := New(Config{
			Factory:        func(context.Context) (Reader, error) { return reader, nil },
			Channels:       twitchtest.MustChannels("alpha"),
			ConnectTimeout: time.Hour,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		close(reader.events)
		synctest.Wait()

		cancel()
		synctest.Wait()
		for {
			select {
			case _, open := <-events:
				if !open {
					return
				}
			default:
				t.Fatal("cancel left the run goroutine blocked")
			}
		}
	})
}

type slowConnectReader struct{ closed, exited atomic.Bool }

func (r *slowConnectReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	defer r.exited.Store(true)
	<-ctx.Done()
	time.Sleep(time.Millisecond)
	return nil, ctx.Err()
}
func (r *slowConnectReader) Close() error { r.closed.Store(true); return nil }

func TestOpenSessionStartupTimeoutWaitsForConnectExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := &slowConnectReader{}
		startup, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		if _, err := OpenSession(context.Background(), startup, reader); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("OpenSession() err = %v, want DeadlineExceeded", err)
		}
		if !reader.closed.Load() || !reader.exited.Load() {
			t.Fatalf("after OpenSession timeout: closed=%v exited=%v, want both true", reader.closed.Load(), reader.exited.Load())
		}
	})
}
