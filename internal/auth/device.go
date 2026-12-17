package auth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// DeviceLoginFlow obtains user consent without a browser on the local machine.
type DeviceLoginFlow interface {
	BeginDevice(context.Context, LoginRequest) (DeviceChallenge, error)
	WaitDevice(context.Context, LoginRequest, DeviceChallenge) (LoginResult, error)
}

// DeviceChallenge is a validated device authorization: the private device
// code twi polls with, and the user code and URL the user is shown.
type DeviceChallenge struct {
	DeviceCode      secret.Secret
	UserCode        secret.Secret
	VerificationURI string
	ExpiresAt       time.Time
	Interval        time.Duration
}

// DeviceLoginConfig configures TwitchDeviceLogin. A zero DeviceEndpoint uses
// Twitch production, and a nil Wait sleeps on a timer.
type DeviceLoginConfig struct {
	OAuth          TwitchOAuthLoginFlowConfig
	DeviceEndpoint string
	Wait           func(context.Context, time.Duration) error
}

// TwitchDeviceLogin implements DeviceLoginFlow with Twitch's device code
// grant, which works for public clients that hold no client secret.
type TwitchDeviceLogin struct {
	oauth    *TwitchOAuthLoginFlow
	endpoint string
	wait     func(context.Context, time.Duration) error
}

// NewTwitchDeviceLogin builds the device flow on an OAuth flow from
// cfg.OAuth, whose HTTP client, timeout and clock it shares. It performs no
// network I/O until BeginDevice.
func NewTwitchDeviceLogin(cfg DeviceLoginConfig) *TwitchDeviceLogin {
	endpoint := cmp.Or(cfg.DeviceEndpoint, "https://id.twitch.tv/oauth2/device")
	wait := cfg.Wait
	if wait == nil {
		wait = func(ctx context.Context, interval time.Duration) error {
			timer := time.NewTimer(interval)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
	}
	return &TwitchDeviceLogin{oauth: NewTwitchOAuthLoginFlow(cfg.OAuth), endpoint: endpoint, wait: wait}
}

// devicePostError is what the device flow reports for a failed post. Only a
// context error keeps its cause; transport text can name hosts and is
// replaced.
func devicePostError(err error) error {
	switch {
	case errors.Is(err, ErrTokenResponseUnreadable):
		return errors.New("invalid device authorization response")
	case errors.Is(err, errOAuthEndpoint):
		return errors.New("invalid device authorization endpoint")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return errors.New("device authorization request failed")
	}
}

// BeginDevice asks Twitch for a device challenge and validates every field
// before the user sees the verification URL.
func (f *TwitchDeviceLogin) BeginDevice(ctx context.Context, request LoginRequest) (DeviceChallenge, error) {
	if strings.TrimSpace(request.ClientID) == "" {
		return DeviceChallenge{}, errors.New("device login requires a Twitch client ID")
	}
	form := url.Values{
		"client_id": {request.ClientID},
		"scopes":    {strings.Join(ScopeValues(request.RequiredScopes()), " ")},
	}
	status, data, err := postForm(ctx, f.oauth.httpClient, f.oauth.requestTimeout, f.endpoint, form)
	if err != nil {
		return DeviceChallenge{}, devicePostError(err)
	}
	if status != http.StatusOK {
		return DeviceChallenge{}, errors.New("start device login: Twitch returned HTTP " + strconv.Itoa(status))
	}
	var decoded deviceAuthorizationResponse
	if json.Unmarshal(data, &decoded) != nil {
		return DeviceChallenge{}, errDeviceChallenge
	}
	if err := validateDeviceAuthorization(decoded); err != nil {
		return DeviceChallenge{}, err
	}
	verification, err := validateVerificationURL(decoded.VerificationURI, decoded.UserCode, decoded.DeviceCode)
	if err != nil {
		return DeviceChallenge{}, err
	}
	return DeviceChallenge{
		DeviceCode:      secret.NewSecret(decoded.DeviceCode),
		UserCode:        secret.NewSecret(decoded.UserCode),
		VerificationURI: verification.String(),
		ExpiresAt:       f.oauth.now().Add(time.Duration(decoded.ExpiresIn) * time.Second),
		Interval:        time.Duration(decoded.Interval) * time.Second,
	}, nil
}

// WaitDevice polls the token endpoint at the challenge's pace until the user
// approves, denies or the challenge expires, then validates the token.
func (f *TwitchDeviceLogin) WaitDevice(parent context.Context, request LoginRequest, challenge DeviceChallenge) (LoginResult, error) {
	if !challenge.DeviceCode.Present() || challenge.Interval < time.Second || challenge.Interval > time.Minute || !challenge.ExpiresAt.After(f.oauth.now()) {
		return LoginResult{}, errors.New("invalid or expired device authorization challenge")
	}
	ctx, cancel := context.WithDeadline(parent, challenge.ExpiresAt)
	defer cancel()
	interval := challenge.Interval
	app := ClientApp{ID: request.ClientID, Secret: request.ClientSecret}
	redactor := secret.NewRedactor(request.ClientSecret, challenge.DeviceCode, challenge.UserCode)
	for {
		if err := f.wait(ctx, interval); err != nil {
			return LoginResult{}, err
		}
		tokens, err := f.oauth.tokens.PollDevice(ctx, app, challenge.DeviceCode, request.RequiredScopes())
		if refusal, ok := errors.AsType[*TokenStatusError](err); ok {
			action, stop := classifyDevicePollError(refusal, redactor)
			switch action {
			case devicePollRetry:
				continue
			case devicePollSlowDown:
				interval = slowerDeviceInterval(interval)
				continue
			}
			return LoginResult{}, stop
		}
		switch {
		case errors.Is(err, ErrTokenResponseInvalid):
			return LoginResult{}, errDeviceTokenResponse
		case err != nil:
			return LoginResult{}, devicePostError(err)
		}
		if err := validateDeviceToken(tokens, f.oauth.now()); err != nil {
			return LoginResult{}, err
		}
		return f.validatedDeviceLogin(ctx, request, challenge, tokens)
	}
}

// validatedDeviceLogin checks the polled token against Twitch's validate
// endpoint: same client, every required scope, and the shorter expiry.
func (f *TwitchDeviceLogin) validatedDeviceLogin(ctx context.Context, request LoginRequest, challenge DeviceChallenge, polled TokenSet) (LoginResult, error) {
	access, refresh := polled.AccessToken, polled.RefreshToken
	validationCtx, stop := context.WithTimeout(ctx, f.oauth.requestTimeout)
	defer stop()
	redactor := secret.NewRedactor(request.ClientSecret, challenge.DeviceCode, challenge.UserCode, access, refresh)
	validated, err := f.oauth.validateAccessToken(validationCtx, access, redactor)
	if err != nil {
		return LoginResult{}, err
	}
	if validated.ClientID != request.ClientID {
		return LoginResult{}, errors.New("device token belongs to another Twitch client")
	}
	if missing := MissingScopes(validated.Scopes, request.RequiredScopes()); len(missing) > 0 {
		return LoginResult{}, missingScopesError("device token", missing, request.RequiredScopes())
	}
	scopes := cloneScopes(validated.Scopes)
	tokens := TokenSet{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    polled.TokenType,
		ExpiresAt:    minTime(validated.ExpiresAt, polled.ExpiresAt),
		Scopes:       cloneScopes(scopes),
	}
	return LoginResult{Identity: validated.Identity, Scopes: scopes, Tokens: tokens}, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
