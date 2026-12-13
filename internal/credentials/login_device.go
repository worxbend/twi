package credentials

import (
	"context"
	"errors"

	"github.com/worxbend/twi/internal/auth"
)

// DeviceLoginService runs Twitch's device grant login: the user authorizes
// in any browser with the code it prompts; no local browser or callback.
type DeviceLoginService struct {
	LoginSession
	Flow auth.DeviceLoginFlow
}

// Run logs in with request. Every error is a *LoginError naming the failed
// step; nothing is saved unless every step before StepSave succeeded.
func (s DeviceLoginService) Run(parent context.Context, request auth.LoginRequest) (auth.LoginResult, error) {
	if err := s.LoginSession.validate(); err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepBegin, Err: err}
	}
	if s.Flow == nil {
		return auth.LoginResult{}, &LoginError{Step: StepBegin, Err: errors.New("device login requires a device login flow")}
	}
	s.LoginSession = s.LoginSession.withDefaults()
	ctx, cancel := s.WithTimeout(parent, s.Timeout)
	defer cancel()

	challenge, err := s.Flow.BeginDevice(ctx, request)
	if err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepBegin, Err: err}
	}
	s.Events.Learn(challenge.DeviceCode, challenge.UserCode)
	s.Events.Reached(ctx, LoginEvent{Step: StepBegin, Scopes: request.Scopes, ExpiresAt: challenge.ExpiresAt})
	if err := s.Events.Prompt(LoginPrompt{Scopes: request.Scopes, Device: challenge}); err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepPrompt, Err: err}
	}
	result, err := s.Flow.WaitDevice(ctx, request, challenge)
	if err != nil {
		return auth.LoginResult{}, &LoginError{Step: StepComplete, Err: err}
	}
	if err := s.finish(ctx, result, request.ClientID); err != nil {
		return auth.LoginResult{}, err
	}
	return result, nil
}
