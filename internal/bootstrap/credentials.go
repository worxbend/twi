package bootstrap

import (
	"context"
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// newRuntimeAuthConfig is the runtimeauth setup every authenticated command
// shares: the given credentials and scopes, plus saved-token reload and
// persistence when the active token is the saved one.
func (w wiring) newRuntimeAuthConfig(creds auth.TokenCredentials, cfg config.Config, status credentials.Resolution, required ...auth.Scope) runtimeauth.Config {
	client := &http.Client{Timeout: 15 * time.Second}
	authConfig := runtimeauth.Config{Credentials: creds, Required: required, Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{Client: client, URL: w.endpoints.oauthToken}),
		Validator: helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{HTTPClient: client, Endpoint: w.endpoints.oauthValidate}), Env: w.env}
	configureStoredRuntimeAuth(&authConfig, cfg, status)
	return authConfig
}

// newTokenManager is the runtimeauth manager of cfg's credentials as status
// resolved them, needing required. secrets, when not nil, learns every token
// the manager installs before it installs it (learnInstalledTokens).
func (w wiring) newTokenManager(cfg config.Config, status credentials.Resolution, secrets credentials.SecretSink, required ...auth.Scope) *runtimeauth.Manager {
	authConfig := w.newRuntimeAuthConfig(cfg.Twitch.TokenCredentials(), cfg, status, required...)
	if secrets != nil {
		learnInstalledTokens(&authConfig, secrets)
	}
	return runtimeauth.New(authConfig)
}

// learnInstalledTokens wraps authConfig's Refresh and Reload, the only
// sources of tokens a runtimeauth.Manager installs, so sink learns each
// token they return before the manager installs it (SEC-005).
func learnInstalledTokens(authConfig *runtimeauth.Config, sink credentials.SecretSink) {
	if refresh := authConfig.Refresh; refresh != nil {
		authConfig.Refresh = func(ctx context.Context, creds auth.TokenCredentials) (auth.RefreshResult, error) {
			result, err := refresh(ctx, creds)
			sink.AddSecrets(result.AccessToken, result.RefreshToken)
			return result, err
		}
	}
	if reload := authConfig.Reload; reload != nil {
		authConfig.Reload = func(ctx context.Context) (auth.TokenCredentials, error) {
			latest, err := reload(ctx)
			sink.AddSecrets(latest.OAuthToken, latest.RefreshToken, latest.ClientSecret)
			return latest, err
		}
	}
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
