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

// newChatAuth is the live IRC chat's one token manager over cfg's
// credentials as status resolved them (ADR 0010). The chat's IRC transports,
// its Helix features and an --allow-send delivery all use it, so a refresh
// any of them makes is the token each of them uses next. Twitch spends a
// refresh token when it rotates it: a second manager holding the same one
// would fail its next refresh. secrets, when not nil, learns each token
// before the manager installs it (SEC-005).
func (w wiring) newChatAuth(cfg config.Config, status credentials.Resolution, secrets credentials.SecretSink) *runtimeauth.Manager {
	return w.newTokenManager(cfg, status, secrets, auth.RequiredChatScopes()...)
}

// liveIRCTransportFactory builds each transport from manager's credentials
// as they are when it connects, not from the ones present at startup.
//
// The factory is called again for every reconnect, and a refresh in between
// rotates both tokens. Reading the manager is what makes ctrl+r work after a
// refresh; capturing cfg by value is what once made it rebuild the client
// with credentials Twitch had already invalidated.
//
// The one manager also keeps the account's validation and refresh state
// across connections.
func (w wiring) liveIRCTransportFactory(cfg config.Config, manager *runtimeauth.Manager, logger debuglog.Logger) livechat.ChatTransportFactory {
	account := newIRCAuth(manager, logger)
	return func(context.Context) (twitch.ChatClient, error) {
		ircCfg := liveIRCConfig(cfg, manager, account, logger)
		ircCfg.Quota = w.quota
		return w.newIRCClient(ircCfg)
	}
}

// liveIRCConfig assembles the transport config from manager's credentials as
// they are right now.
func liveIRCConfig(cfg config.Config, manager *runtimeauth.Manager, account ircAuth, logger debuglog.Logger) irc.Config {
	creds := manager.Credentials()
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

// newIRCAuth is the chat session's IRC token upkeep over manager. Token
// rotation and persistence stay inside the account lock. A failed save keeps
// the new token active: the IRC refresh reports the failure through
// OnOAuthRefresh, and a refresh the hourly validation started logs it.
func newIRCAuth(manager *runtimeauth.Manager, logger debuglog.Logger) ircAuth {
	upkeep := &ircTokenUpkeep{manager: manager, logger: logger}
	return ircAuth{
		refresh:   newIRCRefreshHook(manager, upkeep.recordRefresh),
		onRefresh: upkeep.onRefresh,
		validate:  upkeep.validate,
	}
}

// ircTokenUpkeep is the chat session's token upkeep over one manager.
type ircTokenUpkeep struct {
	manager *runtimeauth.Manager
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
	u.mu.Lock()
	u.unsaved = rotationWarning{token: outcome.Result.AccessToken, err: outcome.PersistWarning}
	u.mu.Unlock()
}

// onRefresh returns the save failure of refreshed, once.
func (u *ircTokenUpkeep) onRefresh(_ context.Context, refreshed auth.RefreshResult) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	warning := u.unsaved
	u.unsaved = rotationWarning{}
	if warning.token != refreshed.AccessToken {
		return nil
	}
	return warning.err
}

// validate is the hourly token check. A refresh it starts that cannot save
// its rotation keeps the rotation for this session and is logged.
func (u *ircTokenUpkeep) validate(ctx context.Context) error {
	outcome, err := u.manager.ValidateDetail(ctx)
	if outcome.PersistWarning != nil {
		u.logger.Log(ctx, "cli.irc.validate_refresh.persistence_failed", debuglog.Err("error", outcome.PersistWarning))
	}
	return err
}
