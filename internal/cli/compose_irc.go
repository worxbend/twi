package cli

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// liveIRCTransportFactory builds a transport from whatever credentials are
// current, not from the ones present at startup.
//
// The factory is called again for every manual reconnect, and a refresh in
// between rotates both tokens. Reading through the holder is what makes ctrl+r
// work after a refresh; capturing cfg by value is what made it rebuild the
// client with credentials Twitch had already invalidated.
//
// One token manager serves every reconnect, so the account's validation and
// refresh state outlives each connection.
func liveIRCTransportFactory(cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution) livechat.ChatTransportFactory {
	account := liveIRCAuth(cfg, holder, credentialStatus)
	return func(context.Context) (twitch.ChatClient, error) {
		return irc.NewClient(liveIRCConfig(cfg, holder, account, logger))
	}
}

// liveIRCAuth is the chat session's token upkeep over one runtimeauth manager.
func liveIRCAuth(cfg config.Config, holder *credentials.Holder, credentialStatus credentials.Resolution) ircAuth {
	creds := auth.TokenCredentialsFor(holder.Current())
	return sharedIRCRefresh(newRuntimeAuthConfig(creds, cfg, credentialStatus, auth.RequiredChatScopes()...), holder)
}

// liveIRCConfig assembles the transport config from the credentials that are
// current right now, which is the whole point of the holder.
func liveIRCConfig(cfg config.Config, holder *credentials.Holder, account ircAuth, logger debuglog.Logger) irc.Config {
	creds := auth.TokenCredentialsFor(holder.Current())
	ircCfg := irc.Config{
		ValidateOAuth:  account.validate,
		Username:       creds.Username,
		OAuthToken:     creds.OAuthToken.Reveal(),
		Secrets:        ircSecrets(creds),
		Channels:       cfg.Chat.DefaultChannels,
		DebugLogger:    logger,
		OnOAuthRefresh: account.onRefresh,
	}
	if creds.RefreshAvailable() {
		ircCfg.RefreshOAuth = account.refresh
	}
	return ircCfg
}

// newRuntimeAuthConfig is the runtimeauth setup every authenticated command
// shares: the given credentials and scopes, plus saved-token reload and
// persistence when the active token is the saved one.
func newRuntimeAuthConfig(creds auth.TokenCredentials, cfg config.Config, status credentials.Resolution, required ...auth.Scope) runtimeauth.Config {
	client := &http.Client{Timeout: 15 * time.Second}
	authConfig := runtimeauth.Config{Credentials: creds, Required: required, Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{Client: client}),
		Validator: helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{HTTPClient: client})}
	configureStoredRuntimeAuth(&authConfig, cfg, status)
	return authConfig
}

// configureStoredRuntimeAuth enables coordinated refresh only for the active saved token.
func configureStoredRuntimeAuth(authConfig *runtimeauth.Config, cfg config.Config, status credentials.Resolution) {
	if status.Source != credentials.SourceStore {
		return
	}
	authConfig.Reload = func(ctx context.Context) (auth.TokenCredentials, error) {
		record, ok, err := status.Store.LoadCredentials(ctx)
		if err != nil {
			return auth.TokenCredentials{}, err
		}
		if !ok {
			return auth.TokenCredentials{}, errors.New("saved credentials disappeared")
		}
		return tokenCredentialsFromRecord(record, cfg.Twitch.ClientSecret), nil
	}
	authConfig.Persist = func(ctx context.Context, credentials auth.TokenCredentials) error {
		record, ok, err := status.Store.LoadCredentials(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("saved credentials disappeared")
		}
		record.AccessToken = credentials.OAuthToken
		record.RefreshToken = credentials.RefreshToken
		return status.Store.SaveCredentials(ctx, record)
	}
}

// ircSecrets lists the credentials the IRC transport never sends but must
// redact from its logs and warnings.
func ircSecrets(c auth.TokenCredentials) []secret.Secret {
	return []secret.Secret{c.RefreshToken, c.ClientSecret}
}

// ircAuth is one account's token upkeep, in the shape irc.Config takes it.
type ircAuth struct {
	refresh   func(context.Context, time.Time) (auth.RefreshResult, error)
	onRefresh func(context.Context, auth.RefreshResult) error
	validate  func(context.Context) error
}

// sharedIRCRefresh keeps token rotation and persistence inside the account lock.
func sharedIRCRefresh(authConfig runtimeauth.Config, holder *credentials.Holder) ircAuth {
	var persistenceErr error
	var persistenceMu sync.Mutex
	persist := authConfig.Persist
	authConfig.Persist = func(ctx context.Context, credentials auth.TokenCredentials) error {
		refreshed := auth.RefreshResult{AccessToken: credentials.OAuthToken, RefreshToken: credentials.RefreshToken}
		holder.ApplyRefresh(refreshed)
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
		refreshed := auth.RefreshResult{AccessToken: credentials.OAuthToken, RefreshToken: credentials.RefreshToken, RefreshedAt: at, RefreshTokenUpdated: true}
		holder.ApplyRefresh(refreshed)
		return refreshed, nil
	}
	callback := func(_ context.Context, refreshed auth.RefreshResult) error {
		holder.ApplyRefresh(refreshed)
		persistenceMu.Lock()
		err := persistenceErr
		persistenceErr = nil
		persistenceMu.Unlock()
		return err
	}
	return ircAuth{refresh: refresh, onRefresh: callback, validate: manager.Validate}
}
