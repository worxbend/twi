package auth

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// SavedCredential is a credential as the credential store keeps it: the
// Credential without its client secret, plus the display name the login
// reported and when it was saved. Tokens remain secret.Secret values so
// default fmt and JSON encoding redact them; the store's file codec reveals
// them deliberately.
type SavedCredential struct {
	UserID       string
	Login        string
	DisplayName  string
	ClientID     string
	AccessToken  secret.Secret
	RefreshToken secret.Secret
	TokenType    string
	Scopes       []Scope
	ExpiresAt    time.Time
	UpdatedAt    time.Time
}

// SavedCredential returns what a completed login for the application
// clientID saves, stamped updatedAt, without deciding where it is saved.
func (r LoginResult) SavedCredential(clientID string, updatedAt time.Time) SavedCredential {
	return NewSavedCredential(r.Credential(clientID), r.Identity.DisplayName, updatedAt)
}

// NewSavedCredential returns the record that persists credential. The client
// secret is not part of a record: the store never saves one.
func NewSavedCredential(credential Credential, displayName string, updatedAt time.Time) SavedCredential {
	return SavedCredential{
		UserID:       credential.UserID,
		Login:        credential.Login,
		DisplayName:  displayName,
		ClientID:     credential.Client.ID,
		AccessToken:  credential.Access,
		RefreshToken: credential.Refresh,
		TokenType:    credential.TokenType,
		Scopes:       cloneScopes(credential.Scopes),
		ExpiresAt:    credential.ExpiresAt,
		UpdatedAt:    updatedAt,
	}
}

// Credential returns the record as the auth model. A record holds no client
// secret, so Client.Secret is empty; the caller supplies the configured one.
func (r SavedCredential) Credential() Credential {
	return Credential{
		Login:     r.Login,
		UserID:    r.UserID,
		Client:    ClientApp{ID: r.ClientID},
		Access:    r.AccessToken,
		Refresh:   r.RefreshToken,
		TokenType: r.TokenType,
		Scopes:    cloneScopes(r.Scopes),
		ExpiresAt: r.ExpiresAt,
	}
}

// WithRefreshedTokens returns the record holding the rotation a refresh
// produced, stamped with its time. The expiry belongs to the replaced access
// token, so it is always replaced; zero means Twitch did not say. An empty
// token, token type or scope list means Twitch did not rotate or report it,
// and the saved value stays. The saved identity never changes.
func (r SavedCredential) WithRefreshedTokens(refreshed RefreshResult) SavedCredential {
	r = r.Clone()
	if refreshed.AccessToken.Present() {
		r.AccessToken = refreshed.AccessToken
	}
	if refreshed.RefreshToken.Present() {
		r.RefreshToken = refreshed.RefreshToken
	}
	if tokenType := strings.TrimSpace(refreshed.TokenType); tokenType != "" {
		r.TokenType = tokenType
	}
	if len(refreshed.Scopes) > 0 {
		r.Scopes = cloneScopes(refreshed.Scopes)
	}
	r.ExpiresAt = refreshed.ExpiresAt
	r.UpdatedAt = refreshed.RefreshedAt.UTC()
	return r
}

// Redactor returns a redactor configured with all secret values in the
// record.
func (r SavedCredential) Redactor() secret.Redactor {
	return secret.NewRedactor(r.AccessToken, r.RefreshToken)
}

// Clone returns a deep copy of the record's mutable fields.
func (r SavedCredential) Clone() SavedCredential {
	r.Scopes = cloneScopes(r.Scopes)
	return r
}
