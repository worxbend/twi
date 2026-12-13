package credentials

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// recordedEvents is a LoginEvents that records what it hears, in order, as
// "learn", the reached step name and "prompt".
type recordedEvents struct {
	log       []string
	learned   []secret.Secret
	promptErr error
	prompts   []LoginPrompt
}

func (r *recordedEvents) Learn(secrets ...secret.Secret) {
	r.log = append(r.log, "learn")
	r.learned = append(r.learned, secrets...)
}

func (r *recordedEvents) Reached(_ context.Context, e LoginEvent) {
	r.log = append(r.log, stepNames[e.Step])
}

func (r *recordedEvents) Prompt(p LoginPrompt) error {
	r.log = append(r.log, "prompt")
	r.prompts = append(r.prompts, p)
	return r.promptErr
}

var stepNames = map[LoginStep]string{
	StepBegin: "begin", StepOpenBrowser: "browser", StepAwaitCallback: "callback", StepComplete: "complete", StepSave: "save",
}

// stubWaiter hands back one callback carrying the state it was opened with.
type stubWaiter struct {
	state  secret.Secret
	err    error
	closed bool
}

func (w *stubWaiter) Wait(context.Context) (auth.LoginCallback, error) {
	return auth.LoginCallback{Code: "code-secret", State: w.state, ExpectedState: w.state}, w.err
}

func (w *stubWaiter) Close() error {
	w.closed = true
	return nil
}

func loginSession(events LoginEvents, store *storagetest.MemoryCredentialStore) LoginSession {
	return LoginSession{Store: store, Timeout: time.Minute, WithTimeout: context.WithTimeout, Events: events,
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.FixedZone("x", 3600)) }}
}

func browserService(events *recordedEvents, store *storagetest.MemoryCredentialStore, waiter *stubWaiter) (LoginService, *authtest.FakeLoginFlow) {
	flow := authtest.NewFakeLoginFlow()
	flow.QueueBegin(auth.LoginChallenge{AuthorizationURL: "https://auth.example/?state=state-secret", State: "state-secret", Scopes: auth.RequiredChatScopes()}, nil)
	flow.QueueComplete(auth.LoginResult{Identity: auth.Identity{UserID: "1", Login: "viewer"}, Tokens: auth.TokenSet{AccessToken: "access-secret", RefreshToken: "refresh-secret"}}, nil)
	return LoginService{
		LoginSession: loginSession(events, store),
		Flow:         flow,
		Callback: func(_ string, state secret.Secret) (CallbackWaiter, error) {
			waiter.state = state
			return waiter, nil
		},
		OpenBrowser: func(context.Context, string) error { return nil },
	}, flow
}

// The browser login listens with the challenge's state before the browser
// opens, learns every secret before the event that follows it, saves the
// tokens stamped in UTC, and closes the listener.
func TestLoginServiceRunsStepsInOrder(t *testing.T) {
	t.Parallel()
	events, store, waiter := &recordedEvents{}, storagetest.NewMemoryCredentialStore(), &stubWaiter{}
	service, _ := browserService(events, store, waiter)

	result, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client", RedirectURI: "http://localhost:1/cb"})

	if err != nil || result.Identity.Login != "viewer" {
		t.Fatalf("Run = %+v, %v", result, err)
	}
	if want := []string{"learn", "begin", "prompt", "browser", "learn", "callback", "learn", "complete", "save"}; !slices.Equal(events.log, want) {
		t.Fatalf("events %q, want %q", events.log, want)
	}
	if waiter.state != "state-secret" || !waiter.closed {
		t.Fatalf("listener state %q closed %t", waiter.state.Reveal(), waiter.closed)
	}
	for _, s := range []secret.Secret{"state-secret", "code-secret", "access-secret", "refresh-secret"} {
		if !slices.Contains(events.learned, s) {
			t.Fatalf("secret %q never learned", s.Reveal())
		}
	}
	saved := store.SavedRecords()
	if len(saved) != 1 || saved[0].ClientID != "client" || saved[0].UpdatedAt.Location() != time.UTC {
		t.Fatalf("saved %+v", saved)
	}
}

// Each failing step is named, wraps its cause, and saves nothing.
func TestLoginServiceNamesTheFailedStep(t *testing.T) {
	t.Parallel()
	cause := errors.New("boom")
	tests := []struct {
		name      string
		step      LoginStep
		breakStep func(*LoginService, *recordedEvents, *storagetest.MemoryCredentialStore, *stubWaiter)
	}{
		{"callback listener", StepPrepareCallback, func(s *LoginService, _ *recordedEvents, _ *storagetest.MemoryCredentialStore, _ *stubWaiter) {
			s.Callback = func(string, secret.Secret) (CallbackWaiter, error) { return nil, cause }
		}},
		{"prompt", StepPrompt, func(_ *LoginService, e *recordedEvents, _ *storagetest.MemoryCredentialStore, _ *stubWaiter) {
			e.promptErr = cause
		}},
		{"browser", StepOpenBrowser, func(s *LoginService, _ *recordedEvents, _ *storagetest.MemoryCredentialStore, _ *stubWaiter) {
			s.OpenBrowser = func(context.Context, string) error { return cause }
		}},
		{"callback", StepAwaitCallback, func(_ *LoginService, _ *recordedEvents, _ *storagetest.MemoryCredentialStore, w *stubWaiter) {
			w.err = cause
		}},
		{"save", StepSave, func(_ *LoginService, _ *recordedEvents, store *storagetest.MemoryCredentialStore, _ *stubWaiter) {
			store.SetErrors(nil, cause, nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			events, store, waiter := &recordedEvents{}, storagetest.NewMemoryCredentialStore(), &stubWaiter{}
			service, _ := browserService(events, store, waiter)
			tt.breakStep(&service, events, store, waiter)

			_, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client"})

			var failure *LoginError
			if !errors.As(err, &failure) || failure.Step != tt.step || !errors.Is(err, cause) {
				t.Fatalf("Run error = %v, want step %d wrapping the cause", err, tt.step)
			}
			if tt.step != StepSave && len(store.SavedRecords()) != 0 {
				t.Fatal("a failed login saved credentials")
			}
		})
	}
}

// A device login whose prompt cannot be shown never waits for consent.
func TestDeviceLoginServiceStopsWhenThePromptFails(t *testing.T) {
	t.Parallel()
	events, store := &recordedEvents{promptErr: errors.New("stdout closed")}, storagetest.NewMemoryCredentialStore()
	flow := &stubDeviceFlow{}
	service := DeviceLoginService{LoginSession: loginSession(events, store), Flow: flow}

	_, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client", Scopes: auth.RequiredChatScopes()})

	var failure *LoginError
	if !errors.As(err, &failure) || failure.Step != StepPrompt || flow.waited {
		t.Fatalf("Run error = %v, waited %t", err, flow.waited)
	}
	if want := []string{"learn", "begin", "prompt"}; !slices.Equal(events.log, want) {
		t.Fatalf("events %q, want %q", events.log, want)
	}
	if events.prompts[0].Device.UserCode != "USER-CODE" {
		t.Fatal("prompt is missing the user code")
	}
}

func TestDeviceLoginServiceSavesTheGrant(t *testing.T) {
	t.Parallel()
	events, store := &recordedEvents{}, storagetest.NewMemoryCredentialStore()
	service := DeviceLoginService{LoginSession: loginSession(events, store), Flow: &stubDeviceFlow{}}

	result, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client"})

	if err != nil || result.Identity.Login != "owner" || len(store.SavedRecords()) != 1 {
		t.Fatalf("Run = %+v, %v; saved %d", result, err, len(store.SavedRecords()))
	}
	if want := []string{"learn", "begin", "prompt", "learn", "complete", "save"}; !slices.Equal(events.log, want) {
		t.Fatalf("events %q, want %q", events.log, want)
	}
}

// The save runs inside the session's credential lock, the one token
// refreshes hold, so a login never interleaves with a refresh's
// read-grant-write of the same store.
func TestLoginSavesInsideTheCredentialLock(t *testing.T) {
	t.Parallel()
	events, store := &recordedEvents{}, storagetest.NewMemoryCredentialStore()
	savedInside := 0
	session := loginSession(events, store)
	session.Lock = func(_ context.Context, action func() error) error {
		events.log = append(events.log, "lock")
		err := action()
		savedInside = len(store.SavedRecords())
		events.log = append(events.log, "unlock")
		return err
	}
	service := DeviceLoginService{LoginSession: session, Flow: &stubDeviceFlow{}}

	if _, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client"}); err != nil {
		t.Fatalf("Run error = %v", err)
	}
	if want := []string{"learn", "begin", "prompt", "learn", "complete", "lock", "unlock", "save"}; !slices.Equal(events.log, want) || savedInside != 1 {
		t.Fatalf("events %q saved inside the lock %d; want %q and 1", events.log, savedInside, want)
	}
}

// A lock that cannot be taken fails the save step and saves nothing.
func TestLoginLockFailureFailsTheSave(t *testing.T) {
	t.Parallel()
	events, store := &recordedEvents{}, storagetest.NewMemoryCredentialStore()
	lockErr := errors.New("lock held")
	session := loginSession(events, store)
	session.Lock = func(context.Context, func() error) error { return lockErr }
	service := DeviceLoginService{LoginSession: session, Flow: &stubDeviceFlow{}}

	_, err := service.Run(context.Background(), auth.LoginRequest{ClientID: "client"})

	var failed *LoginError
	if !errors.As(err, &failed) || failed.Step != StepSave || !errors.Is(err, lockErr) || len(store.SavedRecords()) != 0 {
		t.Fatalf("Run error = %v saved %d, want a failed save step wrapping the lock error", err, len(store.SavedRecords()))
	}
}

type stubDeviceFlow struct{ waited bool }

func (*stubDeviceFlow) BeginDevice(context.Context, auth.LoginRequest) (auth.DeviceChallenge, error) {
	return auth.DeviceChallenge{DeviceCode: "device-secret", UserCode: "USER-CODE", VerificationURI: "https://www.twitch.tv/activate"}, nil
}

func (f *stubDeviceFlow) WaitDevice(context.Context, auth.LoginRequest, auth.DeviceChallenge) (auth.LoginResult, error) {
	f.waited = true
	return auth.LoginResult{Identity: auth.Identity{UserID: "2", Login: "owner"}, Tokens: auth.TokenSet{AccessToken: "access-secret"}}, nil
}

func TestLoginServicesRejectNilDependenciesAndDefaultOptionalHooks(t *testing.T) {
	t.Parallel()
	t.Run("browser nil dependencies", func(t *testing.T) {
		t.Parallel()
		for name, clearDep := range map[string]func(*LoginService){
			"nil store":        func(s *LoginService) { s.Store = nil },
			"nil flow":         func(s *LoginService) { s.Flow = nil },
			"nil callback":     func(s *LoginService) { s.Callback = nil },
			"nil open browser": func(s *LoginService) { s.OpenBrowser = nil },
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				svc, _ := browserService(&recordedEvents{}, storagetest.NewMemoryCredentialStore(), &stubWaiter{})
				clearDep(&svc)
				var failure *LoginError
				if _, err := svc.Run(context.Background(), auth.LoginRequest{ClientID: "client"}); !errors.As(err, &failure) || failure.Step != StepBegin {
					t.Fatalf("Run err = %v, want StepBegin LoginError", err)
				}
			})
		}
	})
	t.Run("device nil dependencies", func(t *testing.T) {
		t.Parallel()
		for name, svc := range map[string]DeviceLoginService{
			"nil store": {LoginSession: LoginSession{Timeout: time.Minute, Events: &recordedEvents{}}, Flow: &stubDeviceFlow{}},
			"nil flow":  {LoginSession: loginSession(&recordedEvents{}, storagetest.NewMemoryCredentialStore())},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var failure *LoginError
				if _, err := svc.Run(context.Background(), auth.LoginRequest{ClientID: "client"}); !errors.As(err, &failure) || failure.Step != StepBegin {
					t.Fatalf("Run err = %v, want StepBegin LoginError", err)
				}
			})
		}
	})
	t.Run("nil WithTimeout and Events default safely", func(t *testing.T) {
		t.Parallel()
		browserStore := storagetest.NewMemoryCredentialStore()
		browserSvc, _ := browserService(&recordedEvents{}, browserStore, &stubWaiter{})
		browserSvc.WithTimeout = nil
		browserSvc.Events = nil
		if _, err := browserSvc.Run(context.Background(), auth.LoginRequest{ClientID: "client"}); err != nil {
			t.Fatalf("browser Run with defaults err = %v", err)
		}
		deviceStore := storagetest.NewMemoryCredentialStore()
		deviceSvc := DeviceLoginService{
			LoginSession: LoginSession{Store: deviceStore, Timeout: time.Minute},
			Flow:         &stubDeviceFlow{},
		}
		if _, err := deviceSvc.Run(context.Background(), auth.LoginRequest{ClientID: "client"}); err != nil {
			t.Fatalf("device Run with defaults err = %v", err)
		}
	})
}
