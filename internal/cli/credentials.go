package cli

import (
	"context"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

// credentialStore opens the store of the named account, or the default store
// when account is empty.
func (d credentialDeps) credentialStore(account string) (storage.CredentialStore, error) {
	if account != "" {
		return d.newNamedCredentialStore(account)
	}
	return d.newCredentialStore()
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

// tokenCredentialsFromRecord is the runtime auth view of a saved record. The
// record holds no client secret (`twi login` never saves one), so the caller
// supplies the configured secret.
func tokenCredentialsFromRecord(r storage.CredentialRecord, clientSecret secret.Secret) auth.TokenCredentials {
	saved := r.ToAuth()
	saved.Client.Secret = clientSecret
	credentials := auth.TokenCredentialsFor(saved)
	credentials.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(credentials.OAuthToken.Reveal()))
	return credentials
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
