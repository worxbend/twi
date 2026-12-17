package bootstrap

import (
	"context"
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
func (w wiring) liveIRCTransportFactory(cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution) livechat.ChatTransportFactory {
	account := w.liveIRCAuth(cfg, holder, logger, credentialStatus)
	return func(context.Context) (twitch.ChatClient, error) {
		ircCfg := liveIRCConfig(cfg, holder, account, logger)
		ircCfg.Quota = w.quota
		return w.newIRCClient(ircCfg)
	}
}

// liveIRCAuth is the chat session's token upkeep over one runtimeauth manager.
func (w wiring) liveIRCAuth(cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution) ircAuth {
	creds := auth.TokenCredentialsFor(holder.Current())
	return sharedIRCRefresh(w.newRuntimeAuthConfig(creds, cfg, credentialStatus, auth.RequiredChatScopes()...), holder, logger)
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

// newIRCRefreshHook builds the irc.Config.RefreshOAuth callback over manager.
// Live and headless IRC paths share it so AccessToken is always normalized for
// IRC and RefreshTokenUpdated comes from manager's actual refresh outcome
// rather than a stale snapshot or hardcoded true. When onOutcome is non-nil,
// it handles the RefreshOutcome (including any non-fatal persist warning); when
// nil, a persistence warning is returned as a redacted credential-store error.
func newIRCRefreshHook(manager *runtimeauth.Manager, onOutcome func(runtimeauth.RefreshOutcome)) func(context.Context, time.Time) (auth.RefreshResult, error) {
	return func(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
		outcome, err := manager.RefreshDetail(ctx)
		if err != nil {
			return auth.RefreshResult{}, err
		}
		outcome.Result.AccessToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(outcome.Result.AccessToken.Reveal()))
		outcome.Result.RefreshedAt = at
		if onOutcome != nil {
			onOutcome(outcome)
			return outcome.Result, nil
		}
		if err := outcome.PersistError(); err != nil {
			return auth.RefreshResult{}, err
		}
		return outcome.Result, nil
	}
}

// sharedIRCRefresh keeps token rotation and persistence inside the account
// lock. A failed save keeps the new token active: the IRC refresh reports the
// failure through OnOAuthRefresh, and a refresh the hourly validation started
// logs it.
func sharedIRCRefresh(authConfig runtimeauth.Config, holder *credentials.Holder, logger debuglog.Logger) ircAuth {
	persist := authConfig.Persist
	authConfig.Persist = func(ctx context.Context, replaced secret.Secret, refreshed auth.RefreshResult) error {
		holder.ApplyRefresh(refreshed)
		if persist == nil {
			return nil
		}
		return persist(ctx, replaced, refreshed)
	}
	upkeep := &ircTokenUpkeep{manager: runtimeauth.New(authConfig), holder: holder, logger: logger}
	return ircAuth{
		refresh:   newIRCRefreshHook(upkeep.manager, upkeep.recordRefresh),
		onRefresh: upkeep.onRefresh,
		validate:  upkeep.validate,
	}
}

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

func (u *ircTokenUpkeep) recordRefresh(outcome runtimeauth.RefreshOutcome) {
	u.holder.ApplyRefresh(outcome.Result)
	u.mu.Lock()
	u.unsaved = rotationWarning{token: outcome.Result.AccessToken, err: outcome.PersistWarning}
	u.mu.Unlock()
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
	outcome, err := u.manager.ValidateDetail(ctx)
	if outcome.PersistWarning != nil {
		u.logger.Log(ctx, "cli.irc.validate_refresh.persistence_failed", debuglog.Err("error", outcome.PersistWarning))
	}
	if current := u.manager.Credentials(); current.OAuthToken != u.holder.Current().Access || current.RefreshToken != u.holder.Current().Refresh {
		u.holder.ApplyRefresh(auth.RefreshResult{AccessToken: current.OAuthToken, RefreshToken: current.RefreshToken})
	}
	return err
}
