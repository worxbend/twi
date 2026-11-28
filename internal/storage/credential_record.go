package storage

import (
	"context"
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
	scopes := result.Scopes
	if len(scopes) == 0 {
		scopes = result.Tokens.Scopes
	}
	return CredentialRecord{
		UserID:       result.Identity.UserID,
		Login:        result.Identity.Login,
		DisplayName:  result.Identity.DisplayName,
		ClientID:     clientID,
		AccessToken:  result.Tokens.AccessToken,
		RefreshToken: result.Tokens.RefreshToken,
		TokenType:    result.Tokens.TokenType,
		Scopes:       cloneCredentialScopes(scopes),
		ExpiresAt:    result.Tokens.ExpiresAt,
		UpdatedAt:    updatedAt,
	}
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
