package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
	"time"
)

// makeDataReader opens the headless reader req selects, with the saved
// credentials of req.Account.
func (r *runner) makeDataReader(ctx context.Context, req ReaderRequest) (*chatservice.Service, error) {
	if req.Transport == automation.TransportEventSub && len(req.Channels) > twitch.MaxEventSubReadChannels {
		return nil, fmt.Errorf("EventSub supports up to %d selected channels", twitch.MaxEventSubReadChannels)
	}
	if err := validateAccount(req.Account); err != nil {
		return nil, err
	}
	cfg, err := config.Load(r.environ, config.Overrides{ConfigPath: req.ConfigPath})
	if err != nil {
		return nil, dataLocalError{err}
	}
	credentialStatus, err := r.applyAccountCredentials(ctx, &cfg, req.Account)
	if err != nil {
		return nil, dataLocalError{err}
	}
	if cfg.Twitch.OAuthToken == "" {
		return nil, fmt.Errorf("auth_scope_missing: missing credentials; run twi login --capability chat-read: %w", twitch.ErrAuthFailed)
	}
	return r.newReader(cfg, credentialStatus, req)
}

// newDataReader builds the reader req selects over cfg's credentials.
func newDataReader(cfg config.Config, credentialStatus credentials.Resolution, req ReaderRequest) (*chatservice.Service, error) {
	required := []auth.Scope{auth.ScopeChatRead}
	if req.Transport == automation.TransportEventSub {
		required = []auth.Scope{auth.ScopeUserReadChat}
	}
	manager := runtimeauth.New(newRuntimeAuthConfig(cfg.Twitch.TokenCredentials(), cfg, credentialStatus, required...))
	factory := func(context.Context) (chatservice.Reader, error) {
		return irc.NewClient(headlessIRCConfig(manager, req.Channels))
	}
	if req.Transport == automation.TransportEventSub {
		var err error
		factory, err = eventSubFactory(cfg, manager, req.Channels, req.AllowPartial, req.ConnectTimeout)
		if err != nil {
			return nil, err
		}
	}
	readerFactory := factory
	factory = func(ctx context.Context) (chatservice.Reader, error) {
		if err := manager.ValidateIfDue(ctx); err != nil {
			return nil, err
		}
		return readerFactory(ctx)
	}
	selected, err := twitch.ParseChannels(req.Channels)
	if err != nil {
		return nil, err
	}
	return chatservice.New(chatservice.Config{Identity: manager.Identity, AllowPartial: req.AllowPartial, Factory: factory, Channels: selected, ConnectTimeout: req.ConnectTimeout, Validate: manager.Validate})
}
func isAuthDataError(err error) bool { return errors.Is(err, twitch.ErrAuthFailed) }

func headlessIRCConfig(manager *runtimeauth.Manager, channels []string) irc.Config {
	credentials := manager.Credentials()
	ircCfg := irc.Config{Username: manager.Identity().Login, OAuthToken: manager.Token(), Secrets: ircSecrets(credentials), Channels: channels}
	if credentials.RefreshAvailable() {
		ircCfg.RefreshOAuth = func(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
			if err := manager.Refresh(ctx); err != nil {
				return auth.RefreshResult{}, err
			}
			refreshed := manager.Credentials()
			return auth.RefreshResult{AccessToken: secret.NewSecret(twitch.NormalizeIRCOAuthToken(refreshed.OAuthToken.Reveal())), RefreshToken: refreshed.RefreshToken, RefreshedAt: at, RefreshTokenUpdated: refreshed.RefreshToken != credentials.RefreshToken}, nil
		}
	}
	return ircCfg
}

type dataLocalError struct{ error }

func (e dataLocalError) Unwrap() error { return e.error }
