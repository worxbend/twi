package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/jsonbody"
)

const (
	// maxAppTokenResponseSize bounds the token and validation responses,
	// which are a few hundred bytes of JSON.
	maxAppTokenResponseSize = 64 << 10
	// maxAppTokenLifetime rejects an expires_in no real app token carries.
	maxAppTokenLifetime = 365 * 24 * time.Hour
)

// AppTokenClient obtains only client-credentials tokens; it never falls back to a user token.
type AppTokenClient struct {
	client                *http.Client
	clientID              string
	secret                secret.Secret
	tokenURL, validateURL string
	now                   func() time.Time
}
type AppTokenConfig struct {
	HTTPClient            *http.Client
	ClientID              string
	ClientSecret          secret.Secret
	TokenURL, ValidateURL string
	Now                   func() time.Time
}

func NewAppTokenClient(config AppTokenConfig) *AppTokenClient {
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &AppTokenClient{
		client:      noRedirectClient(config.HTTPClient, defaultHTTPTimeout),
		clientID:    config.ClientID,
		secret:      config.ClientSecret,
		tokenURL:    endpointOrDefault(config.TokenURL, auth.DefaultTwitchOAuthTokenURL),
		validateURL: endpointOrDefault(config.ValidateURL, auth.DefaultTwitchOAuthValidateURL),
		now:         now,
	}
}

func (c *AppTokenClient) httpClient() *http.Client {
	if c.client != nil {
		return c.client
	}
	return noRedirectClient(nil, defaultHTTPTimeout)
}

func (c *AppTokenClient) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}
func (c *AppTokenClient) Acquire(ctx context.Context) (secret.Secret, time.Time, error) {
	if c.clientID == "" || !c.secret.Present() {
		return secret.NewSecret(""), time.Time{}, fmt.Errorf("app sending requires client ID and client secret: %w", twitch.ErrAuthFailed)
	}
	values := url.Values{"client_id": {c.clientID}, "client_secret": {c.secret.Reveal()}, "grant_type": {"client_credentials"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointOrDefault(c.tokenURL, auth.DefaultTwitchOAuthTokenURL), strings.NewReader(values.Encode()))
	if err != nil {
		return secret.NewSecret(""), time.Time{}, twitch.NewSafeError("cannot create app token request", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.httpClient().Do(request)
	if err != nil {
		return secret.NewSecret(""), time.Time{}, twitch.NewSafeError("app token endpoint unavailable", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return secret.NewSecret(""), time.Time{}, fmt.Errorf("app token rejected (HTTP %d): %w", response.StatusCode, twitch.ErrAuthFailed)
		}
		return secret.NewSecret(""), time.Time{}, fmt.Errorf("app token endpoint unavailable (HTTP %d)", response.StatusCode)
	}
	var result struct {
		Token   string `json:"access_token"`
		Expires int64  `json:"expires_in"`
		Type    string `json:"token_type"`
	}
	if err := jsonbody.Decode(response.Body, maxAppTokenResponseSize, &result); err != nil {
		return secret.NewSecret(""), time.Time{}, twitch.NewSafeError("invalid app token response", err)
	}
	if result.Token == "" || result.Expires <= 0 || result.Expires > int64(maxAppTokenLifetime/time.Second) || !strings.EqualFold(result.Type, "bearer") {
		return secret.NewSecret(""), time.Time{}, errors.New("invalid app token response")
	}
	token := secret.NewSecret(result.Token)
	if err := c.Validate(ctx, token); err != nil {
		return secret.NewSecret(""), time.Time{}, err
	}
	return token, c.currentTime().Add(time.Duration(result.Expires) * time.Second), nil
}
func (c *AppTokenClient) Validate(ctx context.Context, token secret.Secret) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointOrDefault(c.validateURL, auth.DefaultTwitchOAuthValidateURL), nil)
	if err != nil {
		return twitch.NewSafeError("cannot create app validation request", err)
	}
	request.Header.Set("Authorization", "OAuth "+token.Reveal())
	response, err := c.httpClient().Do(request)
	if err != nil {
		return twitch.NewSafeError("app token validation unavailable", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return fmt.Errorf("app token validation rejected (HTTP %d): %w", response.StatusCode, twitch.ErrAuthFailed)
		}
		return fmt.Errorf("app validation endpoint unavailable (HTTP %d)", response.StatusCode)
	}
	var result struct {
		ClientID string `json:"client_id"`
		UserID   string `json:"user_id"`
		Login    string `json:"login"`
		Expires  int64  `json:"expires_in"`
	}
	if err := jsonbody.Decode(response.Body, maxAppTokenResponseSize, &result); err != nil {
		return twitch.NewSafeError("invalid app validation response", err)
	}
	if result.ClientID != c.clientID || result.UserID != "" || result.Login != "" || result.Expires <= 0 {
		return fmt.Errorf("token is not an app token for this client: %w", twitch.ErrAuthFailed)
	}
	return nil
}
