package credentials

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// LoginStep names a step of a login: the one LoginEvents hears was reached,
// or the one a LoginError says failed.
type LoginStep int

const (
	// StepBegin asks Twitch to start the login.
	StepBegin LoginStep = iota + 1
	// StepPrepareCallback starts the localhost listener for the browser
	// login's redirect.
	StepPrepareCallback
	// StepPrompt shows the user how to authorize.
	StepPrompt
	// StepOpenBrowser opens the browser on the authorization URL.
	StepOpenBrowser
	// StepAwaitCallback waits for Twitch to redirect to the listener.
	StepAwaitCallback
	// StepComplete exchanges the grant for tokens.
	StepComplete
	// StepSave writes the tokens to the credential store.
	StepSave
)

// LoginError is a login that failed at Step. Err is the cause, unchanged, so
// errors.Is still finds a canceled or expired context.
type LoginError struct {
	Step LoginStep
	Err  error
}

func (e *LoginError) Error() string { return e.Err.Error() }

func (e *LoginError) Unwrap() error { return e.Err }

// LoginEvent reports that Step was reached, with what the debug log records
// about it.
type LoginEvent struct {
	Step LoginStep
	// Scopes and ExpiresAt describe the started login (StepBegin).
	Scopes    []auth.Scope
	ExpiresAt time.Time
	// Callback is the redirect Twitch sent (StepAwaitCallback).
	Callback auth.LoginCallback
	// Result is the completed login (StepComplete).
	Result auth.LoginResult
}

// LoginPrompt is what the user needs to authorize: the requested scopes,
// and for a device login its challenge (zero for a browser login).
type LoginPrompt struct {
	Scopes []auth.Scope
	Device auth.DeviceChallenge
}

// LoginEvents hears a login's progress, in order. The cli logs and prints it.
type LoginEvents interface {
	// Learn registers secrets the login has just obtained. It is called
	// before any event or error that could carry them.
	Learn(secrets ...secret.Secret)
	// Reached reports a step that succeeded.
	Reached(ctx context.Context, event LoginEvent)
	// Prompt shows the user how to authorize. An error stops the login: a
	// user who never sees the prompt cannot finish it.
	Prompt(prompt LoginPrompt) error
}

// LoginSession is what both login flows share: the store the credentials
// go to, the login's time limit, and who hears its progress.
type LoginSession struct {
	Store   Store
	Timeout time.Duration
	// WithTimeout bounds the login by Timeout; context.WithTimeout does.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	Events      LoginEvents
	// Now stamps the saved record; nil means time.Now.
	Now func() time.Time
	// Lock runs the save while holding Store's credential lock, the one
	// token refreshes hold, so a save never lands inside a refresh's
	// read-grant-write. nil saves unlocked.
	Lock func(ctx context.Context, action func() error) error
}

// finish is the shared last step of both flows: it registers the new tokens
// for redaction, reports the completed exchange and saves the credentials.
func (s LoginSession) finish(ctx context.Context, result auth.LoginResult, clientID string) error {
	s.Events.Learn(result.Tokens.AccessToken, result.Tokens.RefreshToken)
	s.Events.Reached(ctx, LoginEvent{Step: StepComplete, Result: result})
	record := result.SavedCredential(clientID, s.now().UTC())
	save := func() error { return s.Store.SaveCredentials(ctx, record) }
	if err := s.locked(ctx, save); err != nil {
		return &LoginError{Step: StepSave, Err: err}
	}
	s.Events.Reached(ctx, LoginEvent{Step: StepSave})
	return nil
}

func (s LoginSession) locked(ctx context.Context, action func() error) error {
	if s.Lock == nil {
		return action()
	}
	return s.Lock(ctx, action)
}

type noopLoginEvents struct{}

func (noopLoginEvents) Learn(...secret.Secret)              {}
func (noopLoginEvents) Reached(context.Context, LoginEvent) {}
func (noopLoginEvents) Prompt(LoginPrompt) error            { return nil }

func (s LoginSession) withDefaults() LoginSession {
	if s.WithTimeout == nil {
		s.WithTimeout = context.WithTimeout
	}
	if s.Events == nil {
		s.Events = noopLoginEvents{}
	}
	return s
}

func (s LoginSession) validate() error {
	if s.Store == nil {
		return errors.New("login requires a credential store")
	}
	return nil
}

func (s LoginSession) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}
