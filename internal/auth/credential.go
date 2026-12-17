package auth

import (
	"errors"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// ErrCredentialStore marks a failure to read or write the private credential
// store. Token managers wrap it; callers class it as local storage, not as an
// authorization failure. It reports LocalFailure, so a caller (producer) can
// class any local failure by behaviour, as net.Error's Timeout, not by name.
var ErrCredentialStore error = credentialStoreFailure{}

type credentialStoreFailure struct{}

func (credentialStoreFailure) Error() string { return "private credential store failure" }

// LocalFailure reports that the failure is on this machine, not at Twitch.
func (credentialStoreFailure) LocalFailure() bool { return true }

// ErrSavedCredentialsChanged means a refreshed token was not saved because
// the saved record no longer holds the token the refresh replaced: another
// writer changed it since. The token manager adopts that record.
var ErrSavedCredentialsChanged = errors.New("saved credentials changed since they were loaded")

// ErrUnsupportedCredentialPlatform reports that local saved-credential
// persistence is unavailable on the current platform.
var ErrUnsupportedCredentialPlatform = errors.New("unsupported credential file platform")

// ClientApp is the Twitch application a credential was issued to. Secret is
// empty when the application is a public client or when no secret was
// configured; `twi login` never saves one. twi cannot tell the two apart:
// only Twitch knows the application's client type.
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

// Credential returns the credential a completed login produced for the
// application clientID. Client.Secret stays empty: a login result never
// carries the secret.
func (r LoginResult) Credential(clientID string) Credential {
	return Credential{
		Login:     r.Identity.Login,
		UserID:    r.Identity.UserID,
		Client:    ClientApp{ID: clientID},
		Access:    r.Tokens.AccessToken,
		Refresh:   r.Tokens.RefreshToken,
		TokenType: r.Tokens.TokenType,
		Scopes:    cloneScopes(r.grantedScopes()),
		ExpiresAt: r.Tokens.ExpiresAt,
	}
}

// WithRotatedTokens returns the credential holding the tokens a refresh
// minted. Twitch does not always rotate the refresh token; when it does not,
// the response carries an empty one and the held token stays valid, so an
// empty token never replaces a held one.
func (c Credential) WithRotatedTokens(refreshed RefreshResult) Credential {
	if refreshed.AccessToken != "" {
		c.Access = refreshed.AccessToken
	}
	if refreshed.RefreshToken != "" {
		c.Refresh = refreshed.RefreshToken
	}
	return c
}

// Redactor returns a redactor for every secret the credential carries.
func (c Credential) Redactor() secret.Redactor {
	return secret.NewRedactor(c.Access, c.Refresh, c.Client.Secret)
}

// CanRefresh reports whether the credential holds what a refresh_token grant
// needs: a refresh token and the client ID. The secret is optional. Twitch
// does not require it from a public client
// (https://dev.twitch.tv/docs/authentication/refresh-tokens/), and
// TokenEndpoint sends it only when present, so a confidential application
// without one is refused by Twitch rather than skipped here.
func (c Credential) CanRefresh() bool {
	return c.Refresh.Present() && strings.TrimSpace(c.Client.ID) != ""
}
