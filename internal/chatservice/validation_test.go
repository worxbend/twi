package chatservice

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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

		validator.release <- errors.New("revoked")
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
