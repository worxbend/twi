package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// OAuth grant types twi redeems at the token endpoint.
const (
	grantAuthorizationCode = "authorization_code"
	grantDeviceCode        = "urn:ietf:params:oauth:grant-type:device_code"
	grantRefreshToken      = "refresh_token"
)

var (
	// ErrTokenResponseUnreadable means the endpoint's body could not be read
	// or was larger than any token answer Twitch sends.
	ErrTokenResponseUnreadable = errors.New("unreadable OAuth token response")
	// ErrTokenResponseInvalid means a 200 answer was not a token JSON object.
	ErrTokenResponseInvalid = errors.New("invalid OAuth token response")

	errOAuthEndpoint = errors.New("invalid OAuth endpoint")
)

// TokenEndpoint is twi's one client for Twitch's OAuth token endpoint and
// its revocation endpoint. Every grant and revocation shares one post, so
// they share one redirect policy, one body cap and one timeout. Zero fields
// use Twitch production, a bounded default HTTP client, a 15s timeout and
// time.Now.
//
// The client secret is sent only when present: Twitch public clients redeem
// device codes and refresh tokens without one.
type TokenEndpoint struct {
	URL       string
	RevokeURL string
	Client    *http.Client
	Timeout   time.Duration
	Now       func() time.Time
}

// TokenStatusError is a token endpoint answer other than 200. Error names
// only the status. Code and Detail come from the response body, which can
// echo request values, so redact them before display.
type TokenStatusError struct {
	Status int
	// Code is the OAuth `error`, or Twitch's `message` when `error` is empty.
	Code string
	// Detail is the most descriptive text the body offers.
	Detail string
}

func (e *TokenStatusError) Error() string {
	return "Twitch returned HTTP " + strconv.Itoa(e.Status)
}

// ExchangeCode redeems an authorization code from the browser login.
func (e TokenEndpoint) ExchangeCode(ctx context.Context, app ClientApp, code secret.Secret, redirectURI string) (TokenSet, error) {
	return e.grant(ctx, app, url.Values{
		"grant_type":   {grantAuthorizationCode},
		"code":         {code.Reveal()},
		"redirect_uri": {redirectURI},
	})
}

// PollDevice asks once whether the user approved a device code. A pending
// or slowed-down poll is a *TokenStatusError whose Code says which.
func (e TokenEndpoint) PollDevice(ctx context.Context, app ClientApp, deviceCode secret.Secret, scopes []Scope) (TokenSet, error) {
	return e.grant(ctx, app, url.Values{
		"grant_type":  {grantDeviceCode},
		"device_code": {deviceCode.Reveal()},
		"scopes":      {strings.Join(ScopeValues(scopes), " ")},
	})
}

// Refresh redeems a refresh token for a new access token.
func (e TokenEndpoint) Refresh(ctx context.Context, app ClientApp, refresh secret.Secret) (TokenSet, error) {
	return e.grant(ctx, app, url.Values{
		"grant_type":    {grantRefreshToken},
		"refresh_token": {refresh.Reveal()},
	})
}

func (e TokenEndpoint) grant(ctx context.Context, app ClientApp, form url.Values) (TokenSet, error) {
	form.Set("client_id", app.ID)
	if app.Secret.Present() {
		form.Set("client_secret", app.Secret.Reveal())
	}
	status, body, err := postForm(ctx, e.client(), e.timeout(), e.url(), form)
	if err != nil {
		return TokenSet{}, err
	}
	if status != http.StatusOK {
		return TokenSet{}, newTokenStatusError(status, body)
	}
	return e.decodeTokenSet(body)
}

func (e TokenEndpoint) decodeTokenSet(body []byte) (TokenSet, error) {
	var decoded oauthTokenResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return TokenSet{}, fmt.Errorf("%w: %w", ErrTokenResponseInvalid, err)
	}
	tokens := TokenSet{
		AccessToken:  secret.NewSecret(strings.TrimSpace(decoded.AccessToken)),
		RefreshToken: secret.NewSecret(strings.TrimSpace(decoded.RefreshToken)),
		TokenType:    strings.TrimSpace(decoded.TokenType),
		Scopes:       Scopes(decoded.Scope...),
	}
	if expiresIn := ClampExpiresIn(decoded.ExpiresIn); expiresIn > 0 {
		tokens.ExpiresAt = e.now().Add(expiresIn)
	}
	return tokens, nil
}

const maxExpiresInSeconds = math.MaxInt64 / int64(time.Second)

// ClampExpiresIn converts an OAuth expires_in second count to a non-negative
// duration, clamping values that would overflow time.Duration to math.MaxInt64.
func ClampExpiresIn(seconds int64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	if seconds > maxExpiresInSeconds {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(seconds) * time.Second
}

func newTokenStatusError(status int, body []byte) *TokenStatusError {
	refusal := &TokenStatusError{Status: status, Detail: oauthErrorDetail(body)}
	var failure oauthErrorResponse
	if json.Unmarshal(body, &failure) == nil {
		refusal.Code = failure.Error
		if refusal.Code == "" {
			refusal.Code = failure.Message
		}
	}
	return refusal
}

// oauthErrorDetail is the most descriptive text of an OAuth error body:
// error_description, message or error, else the trimmed body itself.
func oauthErrorDetail(body []byte) string {
	text := strings.TrimSpace(string(body))
	var decoded oauthErrorResponse
	if text == "" || json.Unmarshal(body, &decoded) != nil {
		return text
	}
	for _, value := range []string{decoded.ErrorDescription, decoded.Message, decoded.Error} {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return text
}

type oauthTokenResponse struct {
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	ExpiresIn    int64    `json:"expires_in"`
	Scope        []string `json:"scope"`
	TokenType    string   `json:"token_type"`
}

type oauthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Message          string `json:"message"`
}

func (e TokenEndpoint) url() string {
	if endpoint := strings.TrimSpace(e.URL); endpoint != "" {
		return endpoint
	}
	return DefaultTwitchOAuthTokenURL
}

// noRedirectClient shallow-copies base (or allocates a bounded default client
// when nil) and refuses HTTP redirects so credentials are never forwarded.
func noRedirectClient(base *http.Client) *http.Client {
	if base == nil {
		base = &http.Client{Timeout: defaultOAuthRequestTimeout}
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (e TokenEndpoint) client() *http.Client {
	if e.Client != nil {
		return noRedirectClient(e.Client)
	}
	return noRedirectClient(&http.Client{Timeout: e.timeout()})
}

func (e TokenEndpoint) timeout() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return defaultOAuthRequestTimeout
}

func (e TokenEndpoint) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// postForm posts form to an id.twitch.tv endpoint and returns the status and
// body. It never follows a redirect: Go would replay the form, client secret
// and refresh token included, to whatever host the redirect names. A 200
// body over maxOAuthResponseBodySize is refused; a refusal's body is cut to
// that size, since only its status and a capped detail are used. The request
// is bounded by timeout. When ctx ends first its error is returned bare.
func postForm(ctx context.Context, client *http.Client, timeout time.Duration, endpoint string, form url.Values) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", errOAuthEndpoint, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := noRedirectClient(client).Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxOAuthResponseBodySize+1))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrTokenResponseUnreadable, err)
	}
	if len(body) > maxOAuthResponseBodySize {
		if response.StatusCode == http.StatusOK {
			return 0, nil, fmt.Errorf("%w: body exceeds %d bytes", ErrTokenResponseUnreadable, maxOAuthResponseBodySize)
		}
		body = body[:maxOAuthResponseBodySize]
	}
	return response.StatusCode, body, nil
}
