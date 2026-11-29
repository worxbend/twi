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
	account := liveIRCAuth(cfg, holder, logger, credentialStatus)
	return func(context.Context) (twitch.ChatClient, error) {
		return irc.NewClient(liveIRCConfig(cfg, holder, account, logger))
	}
}

// liveIRCAuth is the chat session's token upkeep over one runtimeauth manager.
func liveIRCAuth(cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution) ircAuth {
	creds := auth.TokenCredentialsFor(holder.Current())
	return sharedIRCRefresh(newRuntimeAuthConfig(creds, cfg, credentialStatus, auth.RequiredChatScopes()...), holder, logger)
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

// configureStoredRuntimeAuth enables coordinated refresh only for the active
// saved token, under the store's lock that login and logout also take.
func configureStoredRuntimeAuth(authConfig *runtimeauth.Config, cfg config.Config, status credentials.Resolution) {
	if status.Source != credentials.SourceStore {
		return
	}
	authConfig.Reload = func(ctx context.Context) (auth.TokenCredentials, error) {
		return credentials.ReloadSaved(ctx, status.Store, cfg.Twitch.ClientSecret)
	}
	authConfig.Persist = func(ctx context.Context, replaced secret.Secret, refreshed auth.RefreshResult) error {
		return credentials.PersistRotation(ctx, status.Store, replaced, refreshed)
	}
	authConfig.LockKey = credentials.LockKey(status.Store)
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

// sharedIRCRefresh keeps token rotation and persistence inside the account
// lock. Persist reports a failed save to the manager, which keeps the new
// token active. The IRC refresh that asked for that rotation reports the
// failure through OnOAuthRefresh; a refresh the hourly validation started
// has no such hook and logs it.
func sharedIRCRefresh(authConfig runtimeauth.Config, holder *credentials.Holder, logger debuglog.Logger) ircAuth {
	persist := authConfig.Persist
	authConfig.Persist = func(ctx context.Context, replaced secret.Secret, refreshed auth.RefreshResult) error {
		holder.ApplyRefresh(refreshed)
		if persist == nil {
			return nil
		}
		if err := persist(ctx, replaced, refreshed); err != nil {
			return &unsavedRotation{err: err}
		}
		return nil
	}
	upkeep := &ircTokenUpkeep{manager: runtimeauth.New(authConfig), holder: holder, logger: logger}
	return ircAuth{refresh: upkeep.refresh, onRefresh: upkeep.onRefresh, validate: upkeep.validate}
}

// unsavedRotation is a rotation the token manager installed but could not
// save: the new token works for this session only.
type unsavedRotation struct{ err error }

func (u *unsavedRotation) Error() string { return u.err.Error() }

func (u *unsavedRotation) Unwrap() error { return u.err }

// ircTokenUpkeep is the chat session's token upkeep over one manager.
type ircTokenUpkeep struct {
	manager *runtimeauth.Manager
	holder  *credentials.Holder
	logger  debuglog.Logger

	mu sync.Mutex
	// unsaved is the save failure of the rotation refresh last returned. The
	// IRC client calls OnOAuthRefresh with that rotation right after, and
	// only that call reports it.
	unsaved rotationWarning
}

// rotationWarning is the save failure, nil when the save worked, of the
// rotation to token.
type rotationWarning struct {
	token secret.Secret
	err   error
}

func (u *ircTokenUpkeep) refresh(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
	warning, err := u.keepUnsaved(ctx, u.manager.Refresh(ctx))
	if err != nil {
		return auth.RefreshResult{}, err
	}
	current := u.manager.Credentials()
	refreshed := auth.RefreshResult{AccessToken: current.OAuthToken, RefreshToken: current.RefreshToken, RefreshedAt: at, RefreshTokenUpdated: true}
	u.holder.ApplyRefresh(refreshed)
	u.mu.Lock()
	u.unsaved = rotationWarning{token: refreshed.AccessToken, err: warning}
	u.mu.Unlock()
	return refreshed, nil
}

// onRefresh returns the save failure of refreshed, once.
func (u *ircTokenUpkeep) onRefresh(_ context.Context, refreshed auth.RefreshResult) error {
	u.holder.ApplyRefresh(refreshed)
	u.mu.Lock()
	defer u.mu.Unlock()
	warning := u.unsaved
	u.unsaved = rotationWarning{}
	if warning.token != refreshed.AccessToken {
		return nil
	}
	return warning.err
}

// validate is the hourly token check. A Validate that adopts the token
// another process saved installs it without calling Persist, so the holder
// catches up here.
func (u *ircTokenUpkeep) validate(ctx context.Context) error {
	warning, err := u.keepUnsaved(ctx, u.manager.Validate(ctx))
	if warning != nil {
		u.logger.Log(ctx, "cli.irc.validate_refresh.persistence_failed", debuglog.Err("error", warning))
	}
	if current := u.manager.Credentials(); current.OAuthToken != u.holder.Current().Access {
		u.holder.ApplyRefresh(auth.RefreshResult{AccessToken: current.OAuthToken, RefreshToken: current.RefreshToken})
	}
	return err
}

// keepUnsaved splits a save failure off err: the rotation stays active, so
// it is a warning, not a failed refresh. The manager returned before
// validating the token it installed, so keepUnsaved validates it, as the
// manager does after a saved rotation.
func (u *ircTokenUpkeep) keepUnsaved(ctx context.Context, err error) (warning, failure error) {
	var unsaved *unsavedRotation
	if !errors.As(err, &unsaved) {
		return nil, err
	}
	return unsaved.err, u.manager.Validate(ctx)
}
