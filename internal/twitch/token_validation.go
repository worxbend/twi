package twitch

import "github.com/worxbend/twi/internal/auth"

// Forwarders for the identity types that moved to auth (T-120). Only
// cli/chat_live.go and livechat/service_source.go (and their tests) still use
// them; they were edited in parallel by T-199 and T-097. Delete this file, and
// the "internal/twitch -> internal/auth" known violation, once both have
// switched to the auth names.

type (
	TokenValidator        = auth.TokenValidator
	TokenScope            = auth.Scope
	TokenIdentity         = auth.TokenIdentity
	TokenValidationResult = auth.TokenValidationResult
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

func LoginMismatch(configured, actual string) bool { return auth.LoginMismatch(configured, actual) }
