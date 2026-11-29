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
