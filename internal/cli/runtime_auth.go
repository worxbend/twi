package cli

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
)

// savedTokenShadowed reports whether a configured token other than the saved
// one takes precedence. The saved token itself, applied to cfg by an earlier
// resolution, does not shadow the record it came from (CLI-005).
func savedTokenShadowed(configured string, saved auth.Secret) bool {
	configured = twitch.NormalizeIRCOAuthToken(configured)
	return saved.Present() && configured != "" && configured != twitch.NormalizeIRCOAuthToken(saved.Reveal())
}

// configureStoredRuntimeAuth enables coordinated refresh only for the active saved token.
func configureStoredRuntimeAuth(authConfig *runtimeauth.Config, cfg config.Config, status credentialLoadStatus) {
	if status.Store == nil || !status.Present || status.AccessTokenShadowed {
		return
	}
	authConfig.Reload = func(ctx context.Context) (twitch.TokenCredentials, error) {
		record, ok, err := status.Store.LoadCredentials(ctx)
		if err != nil {
			return twitch.TokenCredentials{}, err
		}
		if !ok {
			return twitch.TokenCredentials{}, errors.New("saved credentials disappeared")
		}
		return twitch.TokenCredentials{Username: record.Login, OAuthToken: twitch.NormalizeIRCOAuthToken(record.AccessToken.Reveal()), RefreshToken: record.RefreshToken.Reveal(), ClientID: record.ClientID, ClientSecret: cfg.Twitch.ClientSecret}, nil
	}
	authConfig.Persist = func(ctx context.Context, credentials twitch.TokenCredentials) error {
		record, ok, err := status.Store.LoadCredentials(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("saved credentials disappeared")
		}
		record.AccessToken = auth.NewSecret(credentials.OAuthToken)
		record.RefreshToken = auth.NewSecret(credentials.RefreshToken)
		return status.Store.SaveCredentials(ctx, record)
	}
}

// tokenCredentials is the runtime auth view of configured Twitch credentials.
func tokenCredentials(c config.TwitchConfig) twitch.TokenCredentials {
	return twitch.TokenCredentials{Username: c.Username, OAuthToken: c.OAuthToken, RefreshToken: c.RefreshToken, ClientID: c.ClientID, ClientSecret: c.ClientSecret}
}

// ircSecrets lists the credentials the IRC transport never sends but must
// redact from its logs and warnings.
func ircSecrets(c twitch.TokenCredentials) []auth.Secret {
	return []auth.Secret{auth.NewSecret(c.RefreshToken), auth.NewSecret(c.ClientSecret)}
}

// sharedIRCRefresh keeps token rotation and persistence inside the account lock.
func sharedIRCRefresh(cfg config.Config, holder *credentialHolder, status credentialLoadStatus) (func(context.Context, time.Time) (auth.RefreshResult, error), func(context.Context, auth.RefreshResult) error, func(context.Context) error) {
	authConfig := runtimeauth.Config{Credentials: tokenCredentials(holder.current()), Required: auth.RequiredChatScopes()}
	configureStoredRuntimeAuth(&authConfig, cfg, status)
	var persistenceErr error
	var persistenceMu sync.Mutex
	persist := authConfig.Persist
	authConfig.Persist = func(ctx context.Context, credentials twitch.TokenCredentials) error {
		refreshed := auth.RefreshResult{AccessToken: auth.NewSecret(credentials.OAuthToken), RefreshToken: auth.NewSecret(credentials.RefreshToken)}
		holder.applyRefresh(refreshed)
		if persist != nil {
			err := persist(ctx, credentials)
			persistenceMu.Lock()
			persistenceErr = err
			persistenceMu.Unlock()
		}
		// IRC already reports persistence failures without abandoning the active token.
		return nil
	}
	manager := runtimeauth.New(authConfig)
	refresh := func(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
		if err := manager.Refresh(ctx); err != nil {
			return auth.RefreshResult{}, err
		}
		credentials := manager.Credentials()
		refreshed := auth.RefreshResult{AccessToken: auth.NewSecret(credentials.OAuthToken), RefreshToken: auth.NewSecret(credentials.RefreshToken), RefreshedAt: at, RefreshTokenUpdated: true}
		holder.applyRefresh(refreshed)
		return refreshed, nil
	}
	callback := func(_ context.Context, refreshed auth.RefreshResult) error {
		holder.applyRefresh(refreshed)
		persistenceMu.Lock()
		err := persistenceErr
		persistenceErr = nil
		persistenceMu.Unlock()
		return err
	}
	return refresh, callback, manager.Validate
}
