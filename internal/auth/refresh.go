package auth

import (
	"github.com/worxbend/twi/internal/secret"
	"time"
)

// RefreshResult describes refreshed Twitch OAuth credentials produced while
// recovering from an authentication failure.
type RefreshResult struct {
	AccessToken         secret.Secret
	RefreshToken        secret.Secret
	TokenType           string
	Scopes              []Scope
	ExpiresAt           time.Time
	RefreshedAt         time.Time
	RefreshTokenUpdated bool
}

// Redactor returns an auth redactor configured with refreshed token material.
func (r RefreshResult) Redactor() secret.Redactor {
	return secret.NewRedactor(r.AccessToken, r.RefreshToken)
}
