package chatservice

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

type blockingValidator struct {
	started     chan struct{}
	release     chan error
	calls       atomic.Int32
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
}

func newBlockingValidator() *blockingValidator {
	return &blockingValidator{started: make(chan struct{}, 4), release: make(chan error, 1)}
}

func (v *blockingValidator) validate(ctx context.Context) error {
	if v.calls.Add(1) == 1 {
		return nil
	}
	cur := v.inFlight.Add(1)
	defer v.inFlight.Add(-1)
	for prev := v.maxInFlight.Load(); cur > prev && !v.maxInFlight.CompareAndSwap(prev, cur); prev = v.maxInFlight.Load() {
	}
	v.started <- struct{}{}
	select {
	case err := <-v.release:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestPeriodicValidationDoesNotBlockUpstreamFlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{events: make(chan twitch.Event, 8)}
		validator := newBlockingValidator()
		service, err := New(Config{
			Factory:            func(context.Context) (Reader, error) { return client, nil },
			Channels:           twitchtest.MustChannels("alpha"),
			ConnectTimeout:     time.Minute,
			ValidationInterval: 10 * time.Millisecond,
			Validate:           validator.validate,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
		synctest.Wait()
		<-events // EventReady
		<-events // EventReceived (RoomState)

		synctest.Sleep(35 * time.Millisecond)
		select {
		case <-validator.started:
		default:
			t.Fatal("periodic validation did not start")
		}
		if got := validator.maxInFlight.Load(); got != 1 {
			t.Fatalf("maxInFlight = %d, want 1", got)
		}
		client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Text: "during-validation"}}
		synctest.Wait()
		select {
		case e := <-events:
			if e.Kind != EventReceived || e.Twitch.Message.Text != "during-validation" {
				t.Fatalf("got %+v, want EventReceived during validation", e)
			}
		default:
			t.Fatal("upstream event blocked while periodic validation was in flight")
		}

		validator.release <- twitch.NewSafeError("revoked", twitch.ErrAuthFailed)
		synctest.Wait()
		if e := <-events; e.Kind != EventGap || e.Gap != GapAuthorizationFailed {
			t.Fatalf("first terminal event = %+v, want GapAuthorizationFailed", e)
		}
		if e := <-events; e.Kind != EventFailed {
			t.Fatalf("second terminal event = %+v, want EventFailed", e)
		}
		if _, ok := <-events; ok {
			t.Fatal("output channel stayed open after validation failure")
		}
	})
}

func TestValidationGoroutineJoinedBeforeOutputClosesOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{events: make(chan twitch.Event, 8)}
		started := make(chan struct{}, 1)
		var calls atomic.Int32
		var exited atomic.Bool
		service, err := New(Config{
			Factory:            func(context.Context) (Reader, error) { return client, nil },
			Channels:           twitchtest.MustChannels("alpha"),
			ConnectTimeout:     time.Minute,
			ValidationInterval: 10 * time.Millisecond,
			Validate: func(ctx context.Context) error {
				if calls.Add(1) == 1 {
					return nil
				}
				started <- struct{}{}
				<-ctx.Done()
				exited.Store(true)
				return ctx.Err()
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		events, err := service.Run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
		synctest.Sleep(15 * time.Millisecond)
		<-started

		cancel()
		for range events {
		}
		if !exited.Load() {
			t.Fatal("output closed before validation goroutine exited")
		}
	})
}

// validationTick is the periodic validation interval of the runs below.
const validationTick = time.Hour

// periodicRun is a ready run whose first periodic validation, one
// validationTick after startup, fails; every other validation succeeds.
type periodicRun struct {
	client *fakeClient
	events <-chan Event
	calls  *atomic.Int32
	cancel context.CancelFunc
}

func startPeriodicValidation(t *testing.T, failure error) periodicRun {
	t.Helper()
	r := periodicRun{client: &fakeClient{events: make(chan twitch.Event, 8)}, calls: new(atomic.Int32)}
	service, err := New(Config{
		Factory:            func(context.Context) (Reader, error) { return r.client, nil },
		Channels:           twitchtest.MustChannels("alpha"),
		ValidationInterval: validationTick,
		Validate: func(context.Context) error {
			if r.calls.Add(1) == 2 {
				return failure
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r.cancel = cancel
	if r.events, err = service.Run(ctx); err != nil {
		t.Fatal(err)
	}
	r.client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	synctest.Wait()
	if e := <-r.events; e.Kind != EventReady {
		t.Fatalf("first event = %+v, want EventReady", e)
	}
	<-r.events // EventReceived (RoomState)
	return r
}

// A validation outage, such as the DNS timeout of the hourly check, is not an
// authorization failure: the run reports nothing, keeps reading, and checks
// again at the next tick.
func TestPeriodicValidationTransientFailureKeepsRun(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"dns timeout", errors.New(`Get "https://id.twitch.tv/oauth2/validate": dial tcp: lookup id.twitch.tv: i/o timeout`)},
		{"validation deadline", context.DeadlineExceeded},
		{"twitch 5xx", errors.New("validate Twitch OAuth token: twitch OAuth validation returned HTTP 503")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := startPeriodicValidation(t, tt.err)
				defer r.cancel()

				synctest.Sleep(2*validationTick + time.Second)
				select {
				case e := <-r.events:
					t.Fatalf("transient validation failure emitted %+v", e)
				default:
				}
				if got := r.calls.Load(); got != 3 {
					t.Fatalf("Validate ran %d times by the third tick, want 3", got)
				}
				r.client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Text: "still-capturing"}}
				synctest.Wait()
				if e := <-r.events; e.Kind != EventReceived || e.Twitch.Message.Text != "still-capturing" {
					t.Fatalf("got %+v, want the run still forwarding chat", e)
				}
			})
		})
	}
}

// Twitch rejecting the token, a missing scope included, still ends the run
// with an authorization gap and then EventFailed, and so does a refreshed
// token the credential store could not save.
func TestPeriodicValidationRejectionEndsRun(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"wrapped auth rejection", fmt.Errorf("OAuth token invalid: %w", twitch.ErrAuthFailed)},
		{"missing scope", &runtimeauth.ScopeMissingError{Missing: []auth.Scope{auth.ScopeChatRead}}},
		{"refresh not saved", runtimeauth.RefreshOutcome{PersistWarning: errors.New("disk full")}.PersistError()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := startPeriodicValidation(t, tt.err)
				defer r.cancel()

				synctest.Sleep(validationTick + time.Second)
				if e := pending(t, r.events); e.Kind != EventGap || e.Gap != GapAuthorizationFailed || !errors.Is(e.Err, tt.err) {
					t.Fatalf("first terminal event = %+v, want GapAuthorizationFailed carrying %v", e, tt.err)
				}
				if e := pending(t, r.events); e.Kind != EventFailed || !errors.Is(e.Err, tt.err) {
					t.Fatalf("second terminal event = %+v, want EventFailed carrying %v", e, tt.err)
				}
				select {
				case e, open := <-r.events:
					if open {
						t.Fatalf("event %+v after the terminal EventFailed", e)
					}
				default:
					t.Fatal("output stayed open after the rejection")
				}
			})
		})
	}
}

// pending returns the event already waiting on events, without waiting for
// one: inside a bubble, a blocking receive would advance the clock forever.
func pending(t *testing.T, events <-chan Event) Event {
	t.Helper()
	select {
	case e, open := <-events:
		if !open {
			t.Fatal("output closed early")
		}
		return e
	default:
		t.Fatal("no event pending")
		return Event{}
	}
}
