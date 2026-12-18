package auth

import (
	"context"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// TokenValidator validates a Twitch OAuth token without exposing token
// contents through the result.
type TokenValidator interface {
	ValidateToken(context.Context, TokenCredentials) (TokenValidationResult, error)
}

// TokenCredentials contains the credential metadata a validator needs. The
// token and client secret fields are secret.Secret, so formatting or encoding
// TokenCredentials never prints them; adapters Reveal them only as they hand
// them to Twitch.
type TokenCredentials struct {
	Username     string
	OAuthToken   secret.Secret
	RefreshToken secret.Secret
	ClientID     string
	ClientSecret secret.Secret
}

// TokenCredentialsFor returns the runtime view of credential, the inverse of
// TokenCredentials.Credential.
func TokenCredentialsFor(credential Credential) TokenCredentials {
	return TokenCredentials{
		Username:     credential.Login,
		OAuthToken:   credential.Access,
		RefreshToken: credential.Refresh,
		ClientID:     credential.Client.ID,
		ClientSecret: credential.Client.Secret,
	}
}

// Credential returns these credentials as the auth model.
func (c TokenCredentials) Credential() Credential {
	return Credential{
		Login:   c.Username,
		Client:  ClientApp{ID: c.ClientID, Secret: c.ClientSecret},
		Access:  c.OAuthToken,
		Refresh: c.RefreshToken,
	}
}

// RefreshAvailable reports whether the current credentials contain enough
// OAuth client information to attempt a refresh flow. The rule is
// Credential.CanRefresh, so the two cannot drift apart.
func (c TokenCredentials) RefreshAvailable() bool {
	return c.Credential().CanRefresh()
}

// TokenValidationStatus is the credential state reported by a token validator.
type TokenValidationStatus string

const (
	// TokenValidationValid means the token is usable for the requested account
	// and required scope set.
	TokenValidationValid TokenValidationStatus = "valid"

	// TokenValidationMalformed means Twitch or the adapter could not parse or
	// recognize the token as a valid OAuth token.
	TokenValidationMalformed TokenValidationStatus = "malformed"

	// TokenValidationExpired means the access token has expired.
	TokenValidationExpired TokenValidationStatus = "expired"

	// TokenValidationWrongUser means the token belongs to a different Twitch
	// user than the configured username.
	TokenValidationWrongUser TokenValidationStatus = "wrong_user"

	// TokenValidationMissingScope means the token is valid but lacks one or
	// more scopes required for the requested behavior.
	TokenValidationMissingScope TokenValidationStatus = "missing_scope"
)

// TokenIdentity is the Twitch user identity associated with a validated token.
type TokenIdentity struct {
	UserID      string
	Login       string
	DisplayName string
}

// TokenValidationResult describes the validated token identity, lifetime,
// scopes, and user-facing status without carrying token contents.
type TokenValidationResult struct {
	ClientID         string
	Status           TokenValidationStatus
	Identity         TokenIdentity
	Scopes           []Scope
	MissingScopes    []Scope
	ExpiresAt        time.Time
	RefreshAvailable bool
	Detail           string
}

// Valid reports whether the validator classified the token as valid.
func (r TokenValidationResult) Valid() bool {
	return r.Status == TokenValidationValid
}

// DetailOr returns the validator's trimmed Detail, or fallback when it has
// none.
func (r TokenValidationResult) DetailOr(fallback string) string {
	if detail := strings.TrimSpace(r.Detail); detail != "" {
		return detail
	}
	return fallback
}

// MissingRequiredIRCScopes names the scopes chat needs that this token does
// not have.
//
// It prefers what Twitch itself reported over what twi worked out from the
// granted list, because Twitch knows about scopes twi may not. Both callers --
// starting live chat and `twi doctor` -- need the same answer and each had
// written the fallback out itself; they still word their own messages.
func (r TokenValidationResult) MissingRequiredIRCScopes() []Scope {
	if len(r.MissingScopes) > 0 {
		return r.MissingScopes
	}
	return MissingRequiredChatScopes(r.Scopes)
}

// LoginMismatch reports a configured username that names a different account
// than the token's owner.
//
// An unset username is not a mismatch: it is the recommended configuration,
// since the login is derived from the token. Comparison is case-insensitive
// because Twitch logins are.
func LoginMismatch(configured, actual string) bool {
	configured = strings.TrimSpace(configured)
	actual = strings.TrimSpace(actual)
	return configured != "" && actual != "" && !strings.EqualFold(configured, actual)
}

// MissingRequiredChatScopes returns the required chat scopes absent from
// scopes.
func MissingRequiredChatScopes(scopes []Scope) []Scope {
	return MissingScopes(scopes, requiredChatScopes)
}
