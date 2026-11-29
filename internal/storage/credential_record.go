package storage

import (
	"context"

	"github.com/worxbend/twi/internal/auth"
)

// CredentialStore is the internal boundary for persisted Twitch OAuth
// credentials. Implementations must keep raw token values out of formatted
// errors, logs, diagnostics, and default structured output. It has the
// method set of credentials.Store, the port the application uses.
type CredentialStore interface {
	LoadCredentials(context.Context) (auth.SavedCredential, bool, error)
	SaveCredentials(context.Context, auth.SavedCredential) error
	DeleteCredentials(context.Context) error
}
