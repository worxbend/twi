package storage

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/auth"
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

// CredentialRecord forwards to auth.SavedCredential while callers migrate
// (T-205); it is deleted once nothing names it.
type CredentialRecord = auth.SavedCredential

// CredentialRecordFromLoginResult forwards to auth.LoginResult.SavedCredential
// while callers migrate (T-205).
func CredentialRecordFromLoginResult(result auth.LoginResult, clientID string, updatedAt time.Time) CredentialRecord {
	return result.SavedCredential(clientID, updatedAt)
}

// FromAuth forwards to auth.NewSavedCredential while callers migrate (T-205).
func FromAuth(credential auth.Credential, displayName string, updatedAt time.Time) CredentialRecord {
	return auth.NewSavedCredential(credential, displayName, updatedAt)
}
