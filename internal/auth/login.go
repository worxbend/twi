package auth

import (
	"context"
	"github.com/worxbend/twi/internal/secret"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// LoginFlow is the boundary for interactive OAuth login. Implementations may
// talk to Twitch or local callback HTTP servers, but callers should only need
// these typed requests and responses.
type LoginFlow interface {
	BeginLogin(context.Context, LoginRequest) (LoginChallenge, error)
	CompleteLogin(context.Context, LoginCallback) (LoginResult, error)
}

// LoginRequest describes the start of an OAuth login attempt. Sensitive fields
// use Secret so accidental formatting does not print raw values.
type LoginRequest struct {
	ClientID     string
	ClientSecret secret.Secret
	RedirectURI  string
	Scopes       []Scope
	State        secret.Secret
}

// RequiredScopes returns the request scopes, or the default chat read/send
// scopes when no explicit scopes were provided.
func (r LoginRequest) RequiredScopes() []Scope {
	if len(r.Scopes) == 0 {
		return RequiredChatScopes()
	}
	return cloneScopes(r.Scopes)
}

// Redactor returns a redactor configured with request secrets.
func (r LoginRequest) Redactor() secret.Redactor {
	return secret.NewRedactor(r.ClientSecret, r.State)
}

// LoginChallenge is the user-visible authorization challenge produced by a
// login flow. AuthorizationURL is sensitive because it can contain state or
// challenge material, so callers must reveal it deliberately.
type LoginChallenge struct {
	AuthorizationURL secret.Secret
	State            secret.Secret
	Scopes           []Scope
	ExpiresAt        time.Time
}

// Redactor returns a redactor configured with challenge secrets.
func (c LoginChallenge) Redactor() secret.Redactor {
	return secret.NewRedactor(c.AuthorizationURL, c.State)
}

// LoginCallback contains the OAuth callback values received after a user
// authorizes or denies the login request.
type LoginCallback struct {
	Code             secret.Secret
	State            secret.Secret
	ExpectedState    secret.Secret
	Error            string
	ErrorDescription string
}

// LoginCallbackFromRequest extracts OAuth callback values from an HTTP request.
// The returned code and state values are Secret values so accidental formatting
// remains redacted.
func LoginCallbackFromRequest(r *http.Request, expectedState secret.Secret) LoginCallback {
	if r == nil || r.URL == nil {
		return LoginCallback{ExpectedState: expectedState}
	}
	return LoginCallbackFromQuery(r.URL.Query(), expectedState)
}

// LoginCallbackFromQuery extracts OAuth callback values from the redirect's
// query parameters. The returned code and state values are Secret values so
// accidental formatting remains redacted.
func LoginCallbackFromQuery(query url.Values, expectedState secret.Secret) LoginCallback {
	return LoginCallback{
		Code:             secret.NewSecret(query.Get("code")),
		State:            secret.NewSecret(query.Get("state")),
		ExpectedState:    expectedState,
		Error:            strings.TrimSpace(query.Get("error")),
		ErrorDescription: strings.TrimSpace(query.Get("error_description")),
	}
}

// Denied reports whether the callback contains a provider denial instead of an
// authorization code.
func (c LoginCallback) Denied() bool {
	return strings.TrimSpace(c.Error) != ""
}

// Redactor returns a redactor configured with callback secrets.
func (c LoginCallback) Redactor() secret.Redactor {
	return secret.NewRedactor(c.Code, c.State, c.ExpectedState)
}

// Identity is the Twitch user identity associated with a completed login.
type Identity struct {
	UserID      string
	Login       string
	DisplayName string
}

// TokenSet is the OAuth credential material returned by a completed login.
// AccessToken and RefreshToken are Secret values and do not print raw tokens
// through fmt by default.
type TokenSet struct {
	AccessToken  secret.Secret
	RefreshToken secret.Secret
	TokenType    string
	ExpiresAt    time.Time
	Scopes       []Scope
}

// RefreshAvailable reports whether the token response included a refresh
// token.
func (t TokenSet) RefreshAvailable() bool {
	return t.RefreshToken.Present()
}

// Redactor returns a redactor configured with token secrets.
func (t TokenSet) Redactor() secret.Redactor {
	return secret.NewRedactor(t.AccessToken, t.RefreshToken)
}

// LoginResult is the typed result of a completed OAuth login. It carries token
// values for the caller but does not decide where or whether they are stored.
type LoginResult struct {
	Identity Identity
	Tokens   TokenSet
	Scopes   []Scope
}

// MissingRequiredScopes returns the default chat read/send scopes absent from
// the login result.
func (r LoginResult) MissingRequiredScopes() []Scope {
	return MissingScopes(r.grantedScopes(), RequiredChatScopes())
}

// grantedScopes is the validated scope list, or the token response's when
// validation reported none.
func (r LoginResult) grantedScopes() []Scope {
	if len(r.Scopes) == 0 {
		return r.Tokens.Scopes
	}
	return r.Scopes
}

// Redactor returns a redactor configured with all result token secrets.
func (r LoginResult) Redactor() secret.Redactor {
	return r.Tokens.Redactor()
}
