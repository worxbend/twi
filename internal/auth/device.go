package auth

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/worxbend/twi/internal/secret"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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

func NewTwitchDeviceLogin(cfg DeviceLoginConfig) *TwitchDeviceLogin {
	endpoint := cfg.DeviceEndpoint
	if endpoint == "" {
		endpoint = "https://id.twitch.tv/oauth2/device"
	}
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

func (f *TwitchDeviceLogin) post(ctx context.Context, endpoint string, form url.Values) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, f.oauth.requestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, errors.New("invalid device authorization endpoint")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *f.oauth.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, errors.New("device authorization request failed")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxOAuthResponseBodySize+1))
	if err != nil || len(data) > maxOAuthResponseBodySize {
		return 0, nil, errors.New("invalid device authorization response")
	}
	return response.StatusCode, data, nil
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
	status, data, err := f.post(ctx, f.endpoint, form)
	if err != nil {
		return DeviceChallenge{}, err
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
	form := url.Values{
		"client_id":   {request.ClientID},
		"device_code": {challenge.DeviceCode.Reveal()},
		"scopes":      {strings.Join(ScopeValues(request.RequiredScopes()), " ")},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	if request.ClientSecret.Present() {
		form.Set("client_secret", request.ClientSecret.Reveal())
	}
	for {
		if err := f.wait(ctx, interval); err != nil {
			return LoginResult{}, err
		}
		status, data, err := f.post(ctx, f.oauth.tokenEndpoint, form)
		if err != nil {
			return LoginResult{}, err
		}
		if status != http.StatusOK {
			action, err := classifyDevicePollError(status, data)
			switch action {
			case devicePollRetry:
				continue
			case devicePollSlowDown:
				interval = slowerDeviceInterval(interval)
				continue
			}
			return LoginResult{}, err
		}
		var decoded oauthTokenResponse
		if json.Unmarshal(data, &decoded) != nil {
			return LoginResult{}, errDeviceTokenResponse
		}
		if err := validateDeviceToken(decoded); err != nil {
			return LoginResult{}, err
		}
		return f.validatedDeviceLogin(ctx, request, challenge, decoded)
	}
}

// validatedDeviceLogin checks the polled token against Twitch's validate
// endpoint: same client, every required scope, and the shorter expiry.
func (f *TwitchDeviceLogin) validatedDeviceLogin(ctx context.Context, request LoginRequest, challenge DeviceChallenge, decoded oauthTokenResponse) (LoginResult, error) {
	access, refresh := secret.NewSecret(decoded.AccessToken), secret.NewSecret(decoded.RefreshToken)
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
	expires := minTime(validated.ExpiresAt, f.oauth.now().Add(time.Duration(decoded.ExpiresIn)*time.Second))
	scopes := cloneScopes(validated.Scopes)
	tokens := TokenSet{AccessToken: access, RefreshToken: refresh, TokenType: decoded.TokenType, ExpiresAt: expires, Scopes: cloneScopes(scopes)}
	return LoginResult{Identity: validated.Identity, Scopes: scopes, Tokens: tokens}, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
