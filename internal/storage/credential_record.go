package storage

import (
	"context"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// CredentialStore is the internal boundary for persisted Twitch OAuth
// credentials. Implementations must keep raw token values out of formatted
// errors, logs, diagnostics, and default structured output.
type CredentialStore interface {
	LoadCredentials(context.Context) (CredentialRecord, bool, error)
	SaveCredentials(context.Context, CredentialRecord) error
	DeleteCredentials(context.Context) error
}

// Describer is the optional contract a CredentialStore implements to name
// itself, and where it keeps credentials, in status and doctor output.
type Describer interface {
	Label() string
	Location() string
}

// CredentialRecord is the storage-owned auth DTO. Tokens remain secret.Secret
// values so default fmt and JSON encoding redact them; fallback file storage
// must use MarshalCredentialFile to deliberately reveal token values.
type CredentialRecord struct {
	UserID       string
	Login        string
	DisplayName  string
	ClientID     string
	AccessToken  secret.Secret
	RefreshToken secret.Secret
	TokenType    string
	Scopes       []auth.Scope
	ExpiresAt    time.Time
	UpdatedAt    time.Time
}

// CredentialRecordFromLoginResult converts a completed login into the storage
// DTO without deciding where it will be persisted.
func CredentialRecordFromLoginResult(result auth.LoginResult, clientID string, updatedAt time.Time) CredentialRecord {
	return FromAuth(result.Credential(clientID), result.Identity.DisplayName, updatedAt)
}

// FromAuth returns the record that persists credential. The client secret is
// not part of a record: the store never saves one.
func FromAuth(credential auth.Credential, displayName string, updatedAt time.Time) CredentialRecord {
	return CredentialRecord{
		UserID:       credential.UserID,
		Login:        credential.Login,
		DisplayName:  displayName,
		ClientID:     credential.Client.ID,
		AccessToken:  credential.Access,
		RefreshToken: credential.Refresh,
		TokenType:    credential.TokenType,
		Scopes:       cloneCredentialScopes(credential.Scopes),
		ExpiresAt:    credential.ExpiresAt,
		UpdatedAt:    updatedAt,
	}
}

// ToAuth returns the record as the auth model. A record holds no client
// secret, so Client.Secret is empty; the caller supplies the configured one.
func (r CredentialRecord) ToAuth() auth.Credential {
	return auth.Credential{
		Login:     r.Login,
		UserID:    r.UserID,
		Client:    auth.ClientApp{ID: r.ClientID},
		Access:    r.AccessToken,
		Refresh:   r.RefreshToken,
		TokenType: r.TokenType,
		Scopes:    cloneCredentialScopes(r.Scopes),
		ExpiresAt: r.ExpiresAt,
	}
}

// WithRefreshedTokens returns the record holding the rotation a refresh
// produced, stamped with its time. The expiry belongs to the replaced access
// token, so it is always replaced; zero means Twitch did not say. An empty
// token, token type or scope list means Twitch did not rotate or report it,
// and the saved value stays. The saved identity never changes.
func (r CredentialRecord) WithRefreshedTokens(refreshed auth.RefreshResult) CredentialRecord {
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
		r.Scopes = cloneCredentialScopes(refreshed.Scopes)
	}
	r.ExpiresAt = refreshed.ExpiresAt
	r.UpdatedAt = refreshed.RefreshedAt.UTC()
	return r
}

// Redactor returns an auth redactor configured with all secret values in the
// record.
func (r CredentialRecord) Redactor() secret.Redactor {
	return secret.NewRedactor(r.AccessToken, r.RefreshToken)
}

// Clone returns a deep copy of the record's mutable fields.
func (r CredentialRecord) Clone() CredentialRecord {
	r.Scopes = cloneCredentialScopes(r.Scopes)
	return r
}

func cloneCredentialScopes(scopes []auth.Scope) []auth.Scope {
	if len(scopes) == 0 {
		return nil
	}
	return append([]auth.Scope(nil), scopes...)
}
