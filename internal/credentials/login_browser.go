package credentials

import (
	"context"
	"errors"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// CallbackWaiter is the localhost listener of one browser login. It hands
// Wait only a redirect that carries the login's state.
type CallbackWaiter interface {
	Wait(context.Context) (auth.LoginCallback, error)
	Close() error
}

// LoginService runs the browser (authorization-code) login: it opens the
// browser for authorization, waits for the localhost callback, exchanges the
// code for tokens and saves them.
type LoginService struct {
	LoginSession
	Flow auth.LoginFlow
	// Callback starts listening on redirectURI for a redirect carrying
	// state. It runs before the browser opens, because Twitch may redirect
	// at once when the user has already authorized the app.
	Callback    func(redirectURI string, state secret.Secret) (CallbackWaiter, error)
	OpenBrowser func(ctx context.Context, url string) error
}

func (s LoginService) validate() error {
	if err := s.LoginSession.validate(); err != nil {
		return err
	}
	if s.Flow == nil {
		return errors.New("browser login requires a login flow")
	}
	if s.Callback == nil {
		return errors.New("browser login requires a callback listener")
	}
	if s.OpenBrowser == nil {
		return errors.New("browser login requires a browser opener")
	}
	return nil
}

// Run logs in with request. Every error is a *LoginError naming the failed
// step; nothing is saved unless every step before StepSave succeeded.
func (s LoginService) Run(parent context.Context, request auth.LoginRequest) (auth.LoginResult, error) {
	if err := s.validate(); err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepBegin, Err: err}
	}
	s.LoginSession = s.LoginSession.withDefaults()
	ctx, cancel := s.WithTimeout(parent, s.Timeout)
	defer cancel()

	challenge, waiter, err := s.begin(ctx, request)
	if err != nil {
		return auth.LoginResult{}, err
	}
	defer waiter.Close()
	callback, err := s.awaitCallback(ctx, challenge, waiter)
	if err != nil {
		return auth.LoginResult{}, err
	}
	result, err := s.Flow.CompleteLogin(ctx, callback)
	if err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepComplete, Err: err}
	}
	if err := s.finish(ctx, result, request.ClientID); err != nil {
		return auth.LoginResult{}, err
	}
	return result, nil
}

// begin starts the login and the localhost callback listener. The caller
// closes the returned waiter.
func (s LoginService) begin(ctx context.Context, request auth.LoginRequest) (auth.LoginChallenge, CallbackWaiter, error) {
	challenge, err := s.Flow.BeginLogin(ctx, request)
	if err != nil {
		return challenge, nil, &LoginError{Step: StepBegin, Err: err}
	}
	s.Events.Learn(challenge.AuthorizationURL, challenge.State)
	waiter, err := s.Callback(request.RedirectURI, challenge.State)
	if err != nil {
		return challenge, nil, &LoginError{Step: StepPrepareCallback, Err: err}
	}
	if waiter == nil {
		return challenge, nil, &LoginError{Step: StepPrepareCallback, Err: errors.New("callback listener returned nil waiter")}
	}
	s.Events.Reached(ctx, LoginEvent{Step: StepBegin, Scopes: challenge.Scopes, ExpiresAt: challenge.ExpiresAt})
	return challenge, waiter, nil
}

// awaitCallback opens the browser on the authorization URL and waits for
// Twitch to redirect back to the callback listener.
func (s LoginService) awaitCallback(ctx context.Context, challenge auth.LoginChallenge, waiter CallbackWaiter) (auth.LoginCallback, error) {
	if err := s.Events.Prompt(LoginPrompt{Scopes: challenge.Scopes}); err != nil {
		return auth.LoginCallback{}, &LoginError{Step: StepPrompt, Err: err}
	}
	if err := s.OpenBrowser(ctx, challenge.AuthorizationURL.Reveal()); err != nil {
		return auth.LoginCallback{}, &LoginError{Step: StepOpenBrowser, Err: err}
	}
	s.Events.Reached(ctx, LoginEvent{Step: StepOpenBrowser})

	callback, err := waiter.Wait(ctx)
	if err != nil {
		return callback, &LoginError{Step: StepAwaitCallback, Err: err}
	}
	s.Events.Learn(callback.Code, callback.State, callback.ExpectedState)
	s.Events.Reached(ctx, LoginEvent{Step: StepAwaitCallback, Callback: callback})
	return callback, nil
}
