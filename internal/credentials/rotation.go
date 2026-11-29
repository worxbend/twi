package credentials

import (
	"context"
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

// errSavedCredentialsGone reports a saved record that vanished while a
// session was using it.
var errSavedCredentialsGone = errors.New("saved credentials disappeared")

// LockKey names the cross-process lock of store: refreshes of its
// saved token, logins saving to it and logouts deleting it share one lock.
// A store that does not name its location has none.
func LockKey(store storage.CredentialStore) string {
	describer, ok := store.(storage.Describer)
	if !ok {
		return ""
	}
	if location := strings.TrimSpace(describer.Location()); location != "" {
		return "store:" + location
	}
	return ""
}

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

// PersistRotation writes refreshed to the saved record of store, keeping the
// saved identity; see storage.CredentialRecord.WithRefreshedTokens. It is the
// one rule that saves a refreshed token.
//
// It saves only over replaced, the access token (either spelling) the
// refresh replaced. A record holding another token was written by someone
// else since, a login of another account perhaps; it is kept, and the error
// is auth.ErrSavedCredentialsChanged.
func PersistRotation(ctx context.Context, store storage.CredentialStore, replaced secret.Secret, refreshed auth.RefreshResult) error {
	record, err := loadSaved(ctx, store)
	if err != nil {
		return err
	}
	if twitch.NormalizeIRCOAuthToken(record.AccessToken.Reveal()) != twitch.NormalizeIRCOAuthToken(replaced.Reveal()) {
		return auth.ErrSavedCredentialsChanged
	}
	return store.SaveCredentials(ctx, record.WithRefreshedTokens(refreshed))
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
	saved := r.Credential()
	saved.Client.Secret = clientSecret
	runtime := auth.TokenCredentialsFor(saved)
	runtime.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(runtime.OAuthToken.Reveal()))
	return runtime
}
