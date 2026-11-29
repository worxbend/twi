package auth

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// ClientApp is the Twitch application a credential was issued to. Secret is
// empty when the application is a public client or when no secret was
// configured; `twi login` never saves one.
type ClientApp struct {
	ID     string
	Secret secret.Secret
}

// Credential is twi's model of a Twitch user credential: whose it is, which
// application holds it, and the token material. Every secret is a
// secret.Secret, so default formatting and JSON encoding redact it; only the
// adapter that sends a value to Twitch, or the storage codec, reveals it.
type Credential struct {
	Login     string
	UserID    string
	Client    ClientApp
	Access    secret.Secret
	Refresh   secret.Secret
	TokenType string
	Scopes    []Scope
	ExpiresAt time.Time
}

// Redactor returns a redactor for every secret the credential carries.
func (c Credential) Redactor() secret.Redactor {
	return secret.NewRedactor(c.Access, c.Refresh, c.Client.Secret)
}

// CanRefresh reports whether the credential holds what a refresh_token grant
// needs. twi's token clients send the client secret with every refresh, so a
// credential without one cannot be refreshed yet.
func (c Credential) CanRefresh() bool {
	return c.Refresh.Present() &&
		strings.TrimSpace(c.Client.ID) != "" &&
		c.Client.Secret.Present()
}
