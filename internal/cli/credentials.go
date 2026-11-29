package cli

import (
	"context"
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

type credentialLoadStatus struct {
	Path                string
	Label               string
	Location            string
	Present             bool
	AccessTokenShadowed bool
	Err                 error
	Store               storage.CredentialStore
	Record              storage.CredentialRecord
}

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

// selectAccount and applyStoredCredentials keep runProduce's stateful account
// selection working while T-111 owns produce.go; every other command passes
// its account to applyAccountCredentials. Delete both, and produceAccount,
// once runProduce calls validateAccount and applyAccountCredentials.
func (r *runner) selectAccount(name string) error {
	if err := validateAccount(name); err != nil {
		return err
	}
	r.produceAccount = name
	return nil
}

func (r *runner) applyStoredCredentials(ctx context.Context, cfg *config.Config) (credentialLoadStatus, error) {
	return r.applyAccountCredentials(ctx, cfg, r.produceAccount)
}

// applyAccountCredentials loads the saved credentials of account (the default
// store when empty) into cfg. A named account's record replaces every
// configured credential; the default record only fills what is unset.
func (d credentialDeps) applyAccountCredentials(ctx context.Context, cfg *config.Config, account string) (credentialLoadStatus, error) {
	store, err := d.credentialStore(account)
	status := credentialLoadStatus{}
	if store != nil {
		describeCredentialStore(&status, store)
	}
	if err != nil {
		status.Err = err
		if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) && account == "" {
			return status, nil
		}
		return status, err
	}
	if store == nil {
		if account != "" {
			return status, errors.New("named account credential store unavailable")
		}
		return status, nil
	}

	record, ok, err := store.LoadCredentials(ctx)
	if err != nil {
		status.Err = err
		if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) && account == "" {
			return status, nil
		}
		return status, err
	}
	status.Present = ok
	if account != "" && !ok {
		return status, errors.New("named account has no saved credentials; run twi login --account NAME")
	}
	if ok {
		if account != "" {
			cfg.Twitch.Username = ""
			cfg.Twitch.OAuthToken = ""
			cfg.Twitch.RefreshToken = ""
			cfg.Twitch.ClientID = ""
		}
		status.Record = record.Clone()
		status.AccessTokenShadowed = savedTokenShadowed(cfg.Twitch.OAuthToken, record.AccessToken)
		applyCredentialRecord(cfg, record)
	}
	return status, nil
}

// savedTokenShadowed reports whether a configured token other than the saved
// one takes precedence. The saved token itself, applied to cfg by an earlier
// resolution, does not shadow the record it came from (CLI-005).
func savedTokenShadowed(configured, saved secret.Secret) bool {
	token := twitch.NormalizeIRCOAuthToken(configured.Reveal())
	return saved.Present() && token != "" && token != twitch.NormalizeIRCOAuthToken(saved.Reveal())
}

func applyCredentialRecord(cfg *config.Config, record storage.CredentialRecord) {
	if cfg == nil {
		return
	}
	if strings.TrimSpace(cfg.Twitch.Username) == "" {
		cfg.Twitch.Username = strings.TrimSpace(record.Login)
	}
	if !cfg.Twitch.OAuthToken.Present() {
		cfg.Twitch.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(record.AccessToken.Reveal()))
	}
	if !cfg.Twitch.RefreshToken.Present() {
		cfg.Twitch.RefreshToken = record.RefreshToken
	}
	if strings.TrimSpace(cfg.Twitch.ClientID) == "" {
		cfg.Twitch.ClientID = strings.TrimSpace(record.ClientID)
	}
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

func credentialPrecedenceHint(status credentialLoadStatus) string {
	if !status.AccessTokenShadowed {
		return ""
	}
	return "Saved login credentials are present but were not used because environment or flat-config token credentials take precedence; unset TWI_TWITCH_OAUTH_TOKEN/TWITCH_ACCESS_TOKEN or remove twitch_oauth_token from config.toml, then retry."
}

// credentialStoreDescriber is the optional contract a credential store
// implements to name itself and where it lives in status and doctor output.
type credentialStoreDescriber interface {
	Path() string
	StoreLabel() string
	StoreLocation() string
}

var _ credentialStoreDescriber = (*storage.CredentialFileStore)(nil)

// genericCredentialStoreLabel names a store that does not describe itself.
const genericCredentialStoreLabel = "credential store"

// describeCredentialStore fills the store fields of status from store.
func describeCredentialStore(status *credentialLoadStatus, store storage.CredentialStore) {
	status.Store = store
	describer, ok := store.(credentialStoreDescriber)
	if !ok {
		status.Label = genericCredentialStoreLabel
		status.Location = genericCredentialStoreLabel
		return
	}
	status.Path = describer.Path()
	status.Label = strings.TrimSpace(describer.StoreLabel())
	status.Location = strings.TrimSpace(describer.StoreLocation())
}

// credentialStoreUnavailableMsg is the shared detail for the cases where no
// credential store can serve the process, kept identical so login, chat, and
// doctor all name the same failure the same way.
const credentialStoreUnavailableMsg = "credential store unavailable"
