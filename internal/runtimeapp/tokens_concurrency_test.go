package runtimeapp

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// Each test runs in a synctest bubble, so a stuck call parks on a bubble
// channel, no assertion waits on the wall clock, and the bubble fails the
// test if a goroutine outlives it.

// stuckCall is a network stand-in that blocks until released, so a test can
// hold a validation or acquisition in flight for as long as it needs.
type stuckCall struct {
	entered chan struct{}
	release chan struct{}
	enter   sync.Once
	free    sync.Once
}

// newStuckCall returns a blocked call that t's cleanup frees, so a failed
// test leaves no goroutine stuck.
func newStuckCall(t *testing.T) *stuckCall {
	c := &stuckCall{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(c.unblock)
	return c
}

func (c *stuckCall) block() {
	c.enter.Do(func() { close(c.entered) })
	<-c.release
}

func (c *stuckCall) unblock() { c.free.Do(func() { close(c.release) }) }

// providerFuncs is a TokenProvider built from two funcs.
type providerFuncs struct {
	acquire  func(context.Context) (secret.Secret, time.Time, error)
	validate func(context.Context, secret.Secret) error
}

func (p providerFuncs) Acquire(ctx context.Context) (secret.Secret, time.Time, error) {
	return p.acquire(ctx)
}
func (p providerFuncs) Validate(ctx context.Context, token secret.Secret) error {
	return p.validate(ctx, token)
}

// acquireAs returns an Acquire that hands out token, valid for an hour.
func acquireAs(token string) func(context.Context) (secret.Secret, time.Time, error) {
	return func(context.Context) (secret.Secret, time.Time, error) {
		return secret.NewSecret(token), time.Now().Add(time.Hour), nil
	}
}

// validationDue makes the next ValidateIfDue validate the token over the network.
func validationDue(tokens *Tokens) {
	tokens.mu.Lock()
	defer tokens.mu.Unlock()
	tokens.validated = time.Now().Add(-2 * time.Hour)
}

// assertTokenReturns fails when Token would wait for the call stuck in
// flight, and otherwise returns the token. A reader blocked on the token lock
// is not durably blocked, so a Token call behind a held lock would hang the
// bubble rather than fail it: the lock is checked before Token runs.
func assertTokenReturns(t *testing.T, tokens *Tokens) string {
	t.Helper()
	if !tokens.mu.TryRLock() {
		t.Fatal("Token waits for a network call in flight: the token lock is held across it")
	}
	tokens.mu.RUnlock()
	return tokens.Token()
}

func TestAppTokenReaderDoesNotWaitForValidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := newStuckCall(t)
		tokens := NewTokens(providerFuncs{acquire: acquireAs("app"), validate: func(context.Context, secret.Secret) error {
			stuck.block()
			return nil
		}})
		if err := tokens.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		validationDue(tokens)
		validated := make(chan error, 1)
		go func() { validated <- tokens.ValidateIfDue(context.Background()) }()
		<-stuck.entered

		assertTokenReturns(t, tokens)

		stuck.unblock()
		if err := <-validated; err != nil {
			t.Fatalf("ValidateIfDue error = %v", err)
		}
	})
}

func TestAppTokenReaderDoesNotWaitForRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := newStuckCall(t)
		next := "old"
		tokens := NewTokens(providerFuncs{acquire: func(context.Context) (secret.Secret, time.Time, error) {
			if next == "new" {
				stuck.block()
			}
			return secret.NewSecret(next), time.Now().Add(time.Hour), nil
		}})
		if err := tokens.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		next = "new"
		refreshed := make(chan error, 1)
		go func() { refreshed <- tokens.Refresh(context.Background()) }()
		<-stuck.entered

		if got := assertTokenReturns(t, tokens); got != "old" {
			t.Fatalf("token = %q mid-refresh, want the old one until the grant returns", got)
		}

		stuck.unblock()
		if err := <-refreshed; err != nil || tokens.Token() != "new" {
			t.Fatalf("Refresh error = %v token = %q, want the new token", err, tokens.Token())
		}
	})
}

// Every caller here sees the same rejected token. They validate at once, and
// one client-credentials grant serves them all.
func TestConcurrentRejectedValidationsShareOneGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const callers = 4
		stuck := newStuckCall(t)
		arrived := make(chan struct{}, callers)
		var grants atomic.Int32
		tokens := NewTokens(providerFuncs{
			acquire: func(context.Context) (secret.Secret, time.Time, error) {
				grants.Add(1)
				return secret.NewSecret("new"), time.Now().Add(time.Hour), nil
			},
			validate: func(context.Context, secret.Secret) error {
				arrived <- struct{}{}
				stuck.block()
				return errors.New("token rejected")
			},
		})
		tokens.token, tokens.expires = secret.NewSecret("old"), time.Now().Add(time.Hour)
		validationDue(tokens)

		var wg sync.WaitGroup
		for range callers {
			wg.Go(func() {
				if err := tokens.ValidateIfDue(context.Background()); err != nil {
					t.Errorf("ValidateIfDue error = %v", err)
				}
			})
		}
		<-stuck.entered
		assertTokenReturns(t, tokens)
		// Every validation is in flight before any returns. Had they run one
		// at a time, the bubble would deadlock here and fail the test.
		for range callers {
			<-arrived
		}
		stuck.unblock()
		wg.Wait()

		if grants.Load() != 1 || tokens.Token() != "new" {
			t.Fatalf("grants = %d token = %q, want one grant and the new token", grants.Load(), tokens.Token())
		}
	})
}

// A shared grant outlives the caller that started it. That caller stops
// waiting when its context ends, and a caller that joined still gets the
// token from the one grant.
func TestSharedGrantOutlivesTheFirstCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stuck := newStuckCall(t)
		var grants atomic.Int32
		tokens := NewTokens(providerFuncs{acquire: func(ctx context.Context) (secret.Secret, time.Time, error) {
			stuck.block()
			grants.Add(1)
			return secret.NewSecret("new"), time.Now().Add(time.Hour), ctx.Err()
		}})
		first, cancel := context.WithCancel(context.Background())
		firstDone := make(chan error, 1)
		go func() { firstDone <- tokens.Refresh(first) }()
		<-stuck.entered
		joinerDone := make(chan error, 1)
		// The joiner saw the same missing token, however late it runs.
		go func() { joinerDone <- tokens.refreshFrom(context.Background(), "") }()

		cancel()
		synctest.Wait()
		select {
		case err := <-firstDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("first caller error = %v, want its own cancellation", err)
			}
		default:
			t.Fatal("first caller kept waiting for the shared grant after its context ended")
		}
		stuck.unblock()

		if err := <-joinerDone; err != nil || tokens.Token() != "new" || grants.Load() != 1 {
			t.Fatalf("joiner error = %v token = %q grants = %d, want one grant and the new token", err, tokens.Token(), grants.Load())
		}
	})
}
