package auth

import "time"

// RefreshResult describes refreshed Twitch OAuth credentials produced while
// recovering from an authentication failure.
type RefreshResult struct {
	AccessToken         Secret
	RefreshToken        Secret
	TokenType           string
	Scopes              []Scope
	ExpiresAt           time.Time
	RefreshedAt         time.Time
	RefreshTokenUpdated bool
}

// Redactor returns an auth redactor configured with refreshed token material.
func (r RefreshResult) Redactor() Redactor {
	return NewRedactor(r.AccessToken, r.RefreshToken)
}
