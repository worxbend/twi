package credentials

import (
	"context"
	"errors"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

// errSavedCredentialsGone reports a saved record that vanished while a
// session was using it.
var errSavedCredentialsGone = errors.New("saved credentials disappeared")

// ReloadSaved returns the saved record of store as runtime credentials, so a
// token manager can adopt a rotation another process saved. The record holds
// no client secret (`twi login` never saves one), so the caller supplies the
// configured clientSecret.
func ReloadSaved(ctx context.Context, store storage.CredentialStore, clientSecret secret.Secret) (auth.TokenCredentials, error) {
	record, err := loadSaved(ctx, store)
	if err != nil {
		return auth.TokenCredentials{}, err
	}
	return tokenCredentials(record, clientSecret), nil
}

// PersistRotation writes the rotated tokens of refreshed to the saved record
// of store, keeping the saved identity. It is the one rule that saves a
// refreshed token.
func PersistRotation(ctx context.Context, store storage.CredentialStore, refreshed auth.TokenCredentials) error {
	record, err := loadSaved(ctx, store)
	if err != nil {
		return err
	}
	record.AccessToken = refreshed.OAuthToken
	record.RefreshToken = refreshed.RefreshToken
	return store.SaveCredentials(ctx, record)
}

func loadSaved(ctx context.Context, store storage.CredentialStore) (storage.CredentialRecord, error) {
	record, ok, err := store.LoadCredentials(ctx)
	if err != nil {
		return storage.CredentialRecord{}, err
	}
	if !ok {
		return storage.CredentialRecord{}, errSavedCredentialsGone
	}
	return record, nil
}

// tokenCredentials is the runtime auth view of a saved record, with the
// configured clientSecret and the access token in its IRC form.
func tokenCredentials(r storage.CredentialRecord, clientSecret secret.Secret) auth.TokenCredentials {
	saved := r.ToAuth()
	saved.Client.Secret = clientSecret
	runtime := auth.TokenCredentialsFor(saved)
	runtime.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(runtime.OAuthToken.Reveal()))
	return runtime
}
