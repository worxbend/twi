package cli

import (
	"context"
	"errors"
	"strings"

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

func (r *runner) credentialStore() (storage.CredentialStore, error) {
	if r.account != "" {
		return r.newNamedCredentialStore(r.account)
	}
	return r.newCredentialStore()
}

func (r *runner) selectAccount(name string) error {
	if name != "" {
		if err := storage.ValidateAccountName(name); err != nil {
			return err
		}
	}
	r.account = name
	return nil
}

func (r *runner) applyStoredCredentials(ctx context.Context, cfg *config.Config) (credentialLoadStatus, error) {
	store, err := r.credentialStore()
	status := credentialLoadStatus{}
	if store != nil {
		describeCredentialStore(&status, store)
	}
	if err != nil {
		status.Err = err
		if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) && r.account == "" {
			return status, nil
		}
		return status, err
	}
	if store == nil {
		if r.account != "" {
			return status, errors.New("named account credential store unavailable")
		}
		return status, nil
	}

	record, ok, err := store.LoadCredentials(ctx)
	if err != nil {
		status.Err = err
		if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) && r.account == "" {
			return status, nil
		}
		return status, err
	}
	status.Present = ok
	if r.account != "" && !ok {
		return status, errors.New("named account has no saved credentials; run twi login --account NAME")
	}
	if ok {
		if r.account != "" {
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
func savedTokenShadowed(configured string, saved secret.Secret) bool {
	configured = twitch.NormalizeIRCOAuthToken(configured)
	return saved.Present() && configured != "" && configured != twitch.NormalizeIRCOAuthToken(saved.Reveal())
}

func applyCredentialRecord(cfg *config.Config, record storage.CredentialRecord) {
	if cfg == nil {
		return
	}
	if strings.TrimSpace(cfg.Twitch.Username) == "" {
		cfg.Twitch.Username = strings.TrimSpace(record.Login)
	}
	if strings.TrimSpace(cfg.Twitch.OAuthToken) == "" {
		cfg.Twitch.OAuthToken = twitch.NormalizeIRCOAuthToken(record.AccessToken.Reveal())
	}
	if strings.TrimSpace(cfg.Twitch.RefreshToken) == "" {
		cfg.Twitch.RefreshToken = record.RefreshToken.Reveal()
	}
	if strings.TrimSpace(cfg.Twitch.ClientID) == "" {
		cfg.Twitch.ClientID = strings.TrimSpace(record.ClientID)
	}
}

// tokenCredentialsFromRecord is the runtime auth view of a saved record. The
// record holds no client secret (`twi login` never saves one), so the caller
// supplies the configured secret.
func tokenCredentialsFromRecord(r storage.CredentialRecord, clientSecret string) twitch.TokenCredentials {
	return twitch.TokenCredentials{Username: r.Login, OAuthToken: twitch.NormalizeIRCOAuthToken(r.AccessToken.Reveal()), RefreshToken: r.RefreshToken.Reveal(), ClientID: r.ClientID, ClientSecret: clientSecret}
}

// refreshCapabilityWarning names the gap that ends a long session.
//
// Twitch access tokens last about four hours. twi refreshes on auth failure,
// but the refresh flow needs the client secret alongside the refresh token and
// client ID, and `twi login` deliberately does not save a secret. The usual
// setup therefore holds a refresh token it can never redeem: chat simply stops
// partway through a stream, having warned about nothing. Saying so at startup
// costs one line and turns a mystery disconnect into a known limitation.
func refreshCapabilityWarning(cfg config.TwitchConfig) string {
	if strings.TrimSpace(cfg.RefreshToken) == "" || strings.TrimSpace(cfg.ClientSecret) != "" {
		return ""
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		return ""
	}
	return "warning: no client secret is configured, so the saved refresh token cannot be redeemed. " +
		"Live chat will disconnect when this token expires (about 4 hours) and will not reconnect on its own. " +
		"Set TWI_TWITCH_CLIENT_SECRET to your Twitch application's secret, or re-run `twi login` if chat drops."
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
