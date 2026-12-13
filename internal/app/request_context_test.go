package app

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

// recordingStreamLookup captures the context its call is given so a test can
// inspect the deadline and cancellation the shell attached to it.
type recordingStreamLookup struct {
	got chan context.Context
}

func (r *recordingStreamLookup) GetStreams(ctx context.Context, _ []string) ([]broadcast.StreamInfo, error) {
	r.got <- ctx
	<-ctx.Done()
	return nil, ctx.Err()
}

func newRecordingModel(t *testing.T) (shellModel, *recordingStreamLookup) {
	t.Helper()
	model := newLiveModelWithClock("example", config.Default(), livechattest.NewFake(1), nil)
	resolver := &recordingStreamLookup{got: make(chan context.Context, 1)}
	useBroadcast(&model, "", broadcast.Ports{Streams: resolver})
	return model, resolver
}

func TestOutboundTwitchCallsCarryADeadline(t *testing.T) {
	// Regression: these calls used to be made with context.Background(), so a
	// stalled connection parked the Bubble Tea command goroutine forever and
	// the message it owed the update loop never arrived.
	synctest.Test(t, func(t *testing.T) {
		model, resolver := newRecordingModel(t)
		lifetime, quit := context.WithCancel(t.Context())
		model.lifetime = lifetime
		cmd := resolveStreamStatusCommand(model)
		if cmd == nil {
			t.Fatal("resolveStreamStatusCommand returned nil")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			cmd()
		}()
		defer func() {
			quit()
			<-done
		}()

		ctx := <-resolver.got
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("outbound call was given a context with no deadline")
		}
		if remaining := time.Until(deadline); remaining <= 0 || remaining > twitchRequestTimeout {
			t.Errorf("deadline is %v away, want a positive value no greater than %v", remaining, twitchRequestTimeout)
		}
	})
}

func TestQuittingCancelsAnInFlightTwitchCall(t *testing.T) {
	// The shell's lifetime context is cancelled when the program exits. An
	// in-flight request must observe that immediately rather than holding on
	// until its own timeout expires.
	synctest.Test(t, func(t *testing.T) {
		model, resolver := newRecordingModel(t)
		lifetime, quit := context.WithCancel(t.Context())
		model.lifetime = lifetime

		done := make(chan struct{})
		go func() {
			defer close(done)
			resolveStreamStatusCommand(model)()
		}()

		ctx := <-resolver.got
		quit()
		synctest.Wait()

		select {
		case <-done:
		default:
			t.Fatal("call did not return after the shell quit")
		}
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Errorf("ctx.Err() = %v, want %v", ctx.Err(), context.Canceled)
		}
	})
}

func TestModelBuiltOutsideRunShellStillMakesCalls(t *testing.T) {
	// Tests and the constructors build a model before runShell gives it a
	// lifetime. Such a model must still produce a usable context rather than
	// a nil one.
	model := newTestShellModel()
	if got := lifetimeContext(model); got == nil {
		t.Fatal("lifetimeContext returned nil for a model built outside runShell")
	}
}
