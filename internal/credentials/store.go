package credentials

import (
	"context"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// SecretSink learns secrets it must redact from then on. debuglog.Logger is
// one.
type SecretSink interface {
	AddSecrets(...secret.Secret)
}

// Store is the port to one saved-credential store: the default store or a
// named account's (ADR 0010). Implementations keep raw token values out of
// formatted errors, logs, diagnostics and default structured output.
// internal/storage implements it; bootstrap opens it.
type Store interface {
	LoadCredentials(context.Context) (auth.SavedCredential, bool, error)
	SaveCredentials(context.Context, auth.SavedCredential) error
	DeleteCredentials(context.Context) error
}

// Describer is the optional contract a Store implements to name itself, and
// where it keeps credentials, in status and doctor output. Its Location also
// names the store's credential lock (LockKey).
type Describer interface {
	Label() string
	Location() string
}
