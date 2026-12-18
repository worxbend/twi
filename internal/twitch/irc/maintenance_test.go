package irc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
)

func TestIRCPeriodicAuthFailureClosesSession(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	session.holdOpen()
	client, err := NewClient(Config{Username: "reader", OAuthToken: "oauth:secret", ValidationInterval: time.Millisecond, ValidateOAuth: func(context.Context) error { return twitch.NewSafeError("revoked token", twitch.ErrAuthFailed) }, sessionFactory: fixedSession(session), reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	failed := false
	for {
		select {
		case event, open := <-events:
			if !open {
				if !failed {
					t.Fatal("auth failure was not reported")
				}
				return
			}
			if event.Kind == twitch.EventError {
				failed = true
			}
		case <-ctx.Done():
			t.Fatal("auth maintenance did not close session")
		}
	}
}

// lockedBuffer is a log sink the client's goroutines may write while the
// test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A validation outage is not a rejection: the session stays up, the next
// check still runs, and the failure reaches the debug log redacted.
func TestIRCPeriodicTransientFailureKeepsSession(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	session.holdOpen()
	checks := make(chan struct{}, 1)
	var logs lockedBuffer
	client, err := NewClient(Config{
		Username: "reader", OAuthToken: "oauth:token-marker", ValidationInterval: time.Millisecond,
		ValidateOAuth: func(context.Context) error {
			select {
			case checks <- struct{}{}:
			default:
			}
			return errors.New("dial tcp: lookup id.twitch.tv: i/o timeout for token-marker")
		},
		DebugLogger:    debuglog.New(&logs, debuglog.Options{Enabled: true}),
		sessionFactory: fixedSession(session), reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for seen := 0; seen < 3; {
		select {
		case event, open := <-events:
			if !open {
				t.Fatal("session closed after a transient validation failure")
			}
			if event.Kind == twitch.EventError {
				t.Fatalf("transient validation failure ended the session: %v", event.Err)
			}
		case <-checks:
			seen++
		case <-ctx.Done():
			t.Fatal("validation stopped after a transient failure")
		}
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	for range events {
	}
	if got := logs.String(); !strings.Contains(got, "twitch.irc.validate.transient_failure") || strings.Contains(got, "token-marker") {
		t.Fatalf("debug log = %q, want the redacted transient failure", got)
	}
}

// TestTokenValidationEndsOnlyOnAuthRejection pins the twin outcomes of one
// check: an outage goes to transient and the next tick checks again, while a
// rejection goes to fail and ends the loop.
func TestTokenValidationEndsOnlyOnAuthRejection(t *testing.T) {
	t.Parallel()
	outage := errors.New("dial tcp: lookup id.twitch.tv: i/o timeout")
	rejected := fmt.Errorf("OAuth token invalid: %w", twitch.ErrAuthFailed)
	synctest.Test(t, func(t *testing.T) {
		results := make(chan error, 3)
		results <- outage
		results <- nil
		results <- rejected
		failed, transient := make(chan error, 3), make(chan error, 3)
		returned := make(chan struct{})
		v := tokenValidation{interval: time.Minute, check: func(context.Context) error { return <-results }}
		go func() {
			defer close(returned)
			v.run(t.Context(), make(chan struct{}), func(err error) { failed <- err }, func(err error) { transient <- err })
		}()

		// Ticks 1 and 2: the outage, then a clean check.
		synctest.Sleep(2 * time.Minute)
		select {
		case <-returned:
			t.Fatal("run returned after a transient failure")
		default:
		}
		if len(failed) != 0 || len(transient) != 1 {
			t.Fatalf("after an outage: %d fail, %d transient calls; want 0 and 1", len(failed), len(transient))
		}
		if err := <-transient; !errors.Is(err, outage) {
			t.Fatalf("transient got %v, want the outage", err)
		}

		// Tick 3: the rejection.
		synctest.Sleep(time.Minute)
		select {
		case <-returned:
		default:
			t.Fatal("run kept going after an auth rejection")
		}
		if len(failed) != 1 || len(transient) != 0 {
			t.Fatalf("after a rejection: %d fail, %d transient calls; want 1 and 0", len(failed), len(transient))
		}
		if err := <-failed; !errors.Is(err, rejected) {
			t.Fatalf("fail got %v, want the rejection", err)
		}
	})
}
