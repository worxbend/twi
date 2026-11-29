package cli

import (
	"context"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/storage"
)

// credentialStore opens the store of the named account, or the default store
// when account is empty.
func (d credentialDeps) credentialStore(account string) (storage.CredentialStore, error) {
	if account != "" {
		return d.newNamedCredentialStore(account)
	}
	return d.newCredentialStore()
}

// credentialLockKey names the cross-process lock of store: refreshes of its
// saved token, logins saving to it and logouts deleting it share one lock.
// A store that does not name its location has none.
func credentialLockKey(store storage.CredentialStore) string {
	describer, ok := store.(storage.Describer)
	if !ok {
		return ""
	}
	if location := strings.TrimSpace(describer.Location()); location != "" {
		return "store:" + location
	}
	return ""
}

// lockCredentialStore runs action holding store's credential lock under
// env's state directory; a store without a lock runs it unlocked.
func lockCredentialStore(ctx context.Context, env paths.Env, store storage.CredentialStore, action func() error) error {
	key := credentialLockKey(store)
	if key == "" {
		return action()
	}
	return runtimeauth.WithCredentialLock(ctx, env, key, action)
}

// validateAccount rejects an invalid --account name; empty selects the
// default store.
func validateAccount(name string) error {
	if name == "" {
		return nil
	}
	return storage.ValidateAccountName(name)
}

// applyAccountCredentials resolves the credentials of account (the default
// store when empty) into cfg; see credentials.Resolve for the precedence.
func (d credentialDeps) applyAccountCredentials(ctx context.Context, cfg *config.Config, account string) (credentials.Resolution, error) {
	resolved, resolution, err := credentials.Resolve(ctx, cfg.Twitch, d.credentialStore, account)
	cfg.Twitch = resolved
	return resolution, err
}

// refreshCapabilityWarning names the gap that ends a long session.
//
// Twitch access tokens last about four hours, and twi refreshes on auth
// failure when auth.Credential.CanRefresh holds: a refresh token and a client
// ID. The client secret is optional (a public client refreshes without one,
// and a refused secretless refresh names the secret), so the only refresh
// token twi can never redeem is one without a client ID. Saying so at startup
// costs one line and turns a mystery disconnect into a known limitation.
func refreshCapabilityWarning(cfg config.TwitchConfig) string {
	if !cfg.RefreshToken.Present() || cfg.TokenCredentials().RefreshAvailable() {
		return ""
	}
	return "warning: no client ID is configured, so the saved refresh token cannot be redeemed. " +
		"Live chat will disconnect when this token expires (about 4 hours) and will not reconnect on its own. " +
		"Set TWI_TWITCH_CLIENT_ID to your Twitch application's client ID, or re-run `twi login` if chat drops."
}

func credentialPrecedenceHint(status credentials.Resolution) string {
	if !status.Shadowed {
		return ""
	}
	return "Saved login credentials are present but were not used because environment or flat-config token credentials take precedence; unset TWI_TWITCH_OAUTH_TOKEN/TWITCH_ACCESS_TOKEN or remove twitch_oauth_token from config.toml, then retry."
}

// credentialStoreUnavailableMsg is the shared detail for the cases where no
// credential store can serve the process, kept identical so login, chat, and
// doctor all name the same failure the same way.
const credentialStoreUnavailableMsg = "credential store unavailable"
