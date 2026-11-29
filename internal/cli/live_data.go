package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
	"github.com/worxbend/twi/internal/twitch/irc"
	"os"
	"time"
)

func (r *runner) makeDataReader(ctx context.Context, o dataOptions, transport automation.Transport, partial ...bool) (*chatservice.Service, error) {
	if transport == automation.TransportEventSub && len(o.channels) > eventsub.MaxReadChannels {
		return nil, fmt.Errorf("EventSub supports up to %d selected channels", eventsub.MaxReadChannels)
	}
	allowPartial := len(partial) > 0 && partial[0]
	if err := r.selectAccount(o.account); err != nil {
		return nil, err
	}
	cfg, err := loadDataConfig(o.configPath)
	if err != nil {
		return nil, dataLocalError{err}
	}
	credentialStatus, err := r.applyStoredCredentials(ctx, &cfg)
	if err != nil {
		return nil, dataLocalError{err}
	}
	if cfg.Twitch.OAuthToken == "" {
		return nil, fmt.Errorf("auth_scope_missing: missing credentials; run twi login --capability chat-read: %w", twitch.ErrAuthFailed)
	}
	required := []auth.Scope{auth.ScopeChatRead}
	if transport == automation.TransportEventSub {
		required = []auth.Scope{auth.ScopeUserReadChat}
	}
	manager := runtimeauth.New(newRuntimeAuthConfig(cfg.Twitch.TokenCredentials(), cfg, credentialStatus, required...))
	factory := func(context.Context) (chatservice.Reader, error) {
		return irc.NewClient(headlessIRCConfig(manager, []string(o.channels)))
	}
	if transport == automation.TransportEventSub {
		factory, err = eventSubFactory(cfg, manager, []string(o.channels), allowPartial, o.connectTimeout)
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
	selected, err := twitch.ParseChannels(o.channels)
	if err != nil {
		return nil, err
	}
	return chatservice.New(chatservice.Config{Identity: manager.Identity, AllowPartial: allowPartial, Factory: factory, Channels: selected, ConnectTimeout: o.connectTimeout, Validate: manager.Validate})
}
func isAuthDataError(err error) bool { return errors.Is(err, twitch.ErrAuthFailed) }

func loadDataConfig(path string) (config.Config, error) {
	return config.Load(os.Environ(), config.Overrides{ConfigPath: path})
}

func headlessIRCConfig(manager *runtimeauth.Manager, channels []string) irc.Config {
	credentials := manager.Credentials()
	ircCfg := irc.Config{Username: manager.Identity().Login, OAuthToken: manager.Token(), Secrets: ircSecrets(credentials), Channels: channels}
	if credentials.RefreshAvailable() {
		ircCfg.RefreshOAuth = func(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
			if err := manager.Refresh(ctx); err != nil {
				return auth.RefreshResult{}, err
			}
			refreshed := manager.Credentials()
			return auth.RefreshResult{AccessToken: secret.NewSecret(twitch.NormalizeIRCOAuthToken(refreshed.OAuthToken)), RefreshToken: secret.NewSecret(refreshed.RefreshToken), RefreshedAt: at, RefreshTokenUpdated: refreshed.RefreshToken != credentials.RefreshToken}, nil
		}
	}
	return ircCfg
}

type dataLocalError struct{ error }

func (e dataLocalError) Unwrap() error { return e.error }
