package twitch

import "github.com/worxbend/twi/internal/auth"

// Forwarders for the identity types that moved to auth (T-120). They exist
// only while callers migrate and are deleted in the same task.

type (
	TokenValidator        = auth.TokenValidator
	TokenCredentials      = auth.TokenCredentials
	TokenValidationStatus = auth.TokenValidationStatus
	TokenScope            = auth.Scope
	TokenIdentity         = auth.TokenIdentity
	TokenValidationResult = auth.TokenValidationResult
	AuthorizationGrant    = auth.AuthorizationGrant
)

const (
	ScopeChatRead               = auth.ScopeChatRead
	ScopeChatEdit               = auth.ScopeChatEdit
	TokenValidationValid        = auth.TokenValidationValid
	TokenValidationMalformed    = auth.TokenValidationMalformed
	TokenValidationExpired      = auth.TokenValidationExpired
	TokenValidationWrongUser    = auth.TokenValidationWrongUser
	TokenValidationMissingScope = auth.TokenValidationMissingScope
)

func TokenCredentialsFor(credential auth.Credential) TokenCredentials {
	return auth.TokenCredentialsFor(credential)
}

func LoginMismatch(configured, actual string) bool { return auth.LoginMismatch(configured, actual) }

func RequiredIRCScopes() []TokenScope { return auth.RequiredChatScopes() }

func MissingRequiredIRCScopes(scopes []TokenScope) []TokenScope {
	return auth.MissingRequiredChatScopes(scopes)
}

func MissingScopes(got, required []TokenScope) []TokenScope { return auth.MissingScopes(got, required) }

func TokenScopes(values ...string) []TokenScope { return auth.Scopes(values...) }
