package cli

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// liveIRCTransportFactory builds a transport from whatever credentials are
// current, not from the ones present at startup.
//
// The factory is called again for every manual reconnect, and a refresh in
// between rotates both tokens. Reading through the holder is what makes ctrl+r
// work after a refresh; capturing cfg by value is what made it rebuild the
// client with credentials Twitch had already invalidated.
func liveIRCTransportFactory(cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus) app.ChatTransportFactory {
	return func(context.Context) (twitch.ChatClient, error) {
		return irc.NewClient(liveIRCConfig(cfg, holder, logger, credentialStatus))
	}
}

// liveIRCConfig assembles the transport config from the credentials that are
// current right now, which is the whole point of the holder.
func liveIRCConfig(cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus) irc.Config {
	creds := tokenCredentials(holder.current())
	refresh, sharedCallback, validate := sharedIRCRefresh(cfg, holder, credentialStatus)
	ircCfg := irc.Config{
		ValidateOAuth:  validate,
		Username:       creds.Username,
		OAuthToken:     creds.OAuthToken,
		Secrets:        ircSecrets(creds),
		Channels:       cfg.DefaultChannels,
		DebugLogger:    logger,
		OnOAuthRefresh: sharedCallback,
	}
	if creds.RefreshAvailable() {
		ircCfg.RefreshOAuth = refresh
	}
	return ircCfg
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
