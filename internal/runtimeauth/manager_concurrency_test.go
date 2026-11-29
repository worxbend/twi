package runtimeauth

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// readerWait bounds how long a token reader may take while a network call is
// stuck. Readers never wait for I/O, so any bound well above zero works; this
// one is loose enough for -race on a loaded host.
const readerWait = 2 * time.Second

// stuckCall is a network stand-in that blocks until released, so a test can
// hold a validation or refresh in flight for as long as it needs.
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

func validResult() auth.TokenValidationResult {
	return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}
}

// assertReadersReturn fails when Token, Identity, Scopes or Credentials wait
// for the call stuck in flight.
func assertReadersReturn(t *testing.T, manager *Manager) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _, _ = manager.Token(), manager.Identity(), manager.Scopes(), manager.Credentials()
	}()
	select {
	case <-done:
	case <-time.After(readerWait):
		t.Fatal("token readers wait for a network call in flight")
	}
}

func TestTokenReadersDoNotWaitForValidation(t *testing.T) {
	stuck := newStuckCall(t)
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		stuck.block()
		return validResult(), nil
	})})
	validated := make(chan error, 1)
	go func() { validated <- manager.Validate(context.Background()) }()
	<-stuck.entered

	assertReadersReturn(t, manager)

	stuck.unblock()
	if err := <-validated; err != nil {
		t.Fatalf("Validate error = %v", err)
	}
}

func TestTokenReadersDoNotWaitForRefresh(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stuck := newStuckCall(t)
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return validResult(), nil
	}), Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
		stuck.block()
		return auth.RefreshResult{AccessToken: secret.NewSecret("new")}, nil
	}})
	refreshed := make(chan error, 1)
	go func() { refreshed <- manager.Refresh(context.Background()) }()
	<-stuck.entered

	assertReadersReturn(t, manager)
	if manager.Token() != "old" {
		t.Fatalf("token = %q mid-refresh, want the old one until the grant returns", manager.Token())
	}

	stuck.unblock()
	if err := <-refreshed; err != nil || manager.Token() != "oauth:new" {
		t.Fatalf("Refresh error = %v token = %q, want the new token", err, manager.Token())
	}
}

// Every caller here sees the same expired token. They validate at once, and
// one refresh_token grant serves them all: a second grant would spend a
// refresh token Twitch has already rotated.
func TestConcurrentExpiredValidationsShareOneRefresh(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	const callers = 4
	var arrived sync.WaitGroup
	arrived.Add(callers)
	allArrived := make(chan struct{})
	go func() { arrived.Wait(); close(allArrived) }()
	var grants atomic.Int32
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: validatorFunc(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
		if c.OAuthToken != "old" {
			return validResult(), nil
		}
		arrived.Done()
		select {
		case <-allArrived:
		case <-time.After(readerWait):
			t.Error("validations ran one at a time; each held the manager lock across the network call")
		}
		return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
	}), Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
		grants.Add(1)
		return auth.RefreshResult{AccessToken: secret.NewSecret("new"), RefreshToken: secret.NewSecret("rotated")}, nil
	}})

	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			if err := manager.Validate(context.Background()); err != nil {
				t.Errorf("Validate error = %v", err)
			}
		})
	}
	wg.Wait()

	if grants.Load() != 1 || manager.Token() != "oauth:new" {
		t.Fatalf("grants = %d token = %q, want one grant and the new token", grants.Load(), manager.Token())
	}
}
