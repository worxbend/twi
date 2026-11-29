package cli

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// Every reconnect of a chat session shares one token manager, so what the
// first connection validated still holds after ctrl+r: a token that turns
// out to belong to another Twitch account is refused, as it is within one
// connection. A manager per reconnect forgot the account each time.
func TestLiveIRCReconnectsShareOneTokenManager(t *testing.T) {
	holder := credentials.NewHolder(auth.Credential{Client: auth.ClientApp{ID: "client"}, Access: secret.NewSecret("oauth:token")}, nil)
	var validations atomic.Int32
	account := sharedIRCRefresh(runtimeauth.Config{Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			userID := map[int32]string{1: "first-account", 2: "other-account"}[validations.Add(1)]
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{UserID: userID}, Scopes: auth.RequiredChatScopes()}, nil
		})}, holder)
	cfg := config.Default()

	first := liveIRCConfig(cfg, holder, account, debuglog.Logger{})
	if err := first.ValidateOAuth(context.Background()); err != nil {
		t.Fatalf("first connection ValidateOAuth = %v", err)
	}
	reconnected := liveIRCConfig(cfg, holder, account, debuglog.Logger{})

	if err := reconnected.ValidateOAuth(context.Background()); !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("reconnect ValidateOAuth = %v, want the account change refused", err)
	}
}

// When a connection's ValidateOAuth finds the token expired, and another
// process has already saved a refreshed one, the manager adopts that token.
// The holder must follow, or the next reconnect and every Helix call keep
// the expired token until the next refresh.
func TestLiveIRCValidateAdoptionUpdatesHolder(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	holder := credentials.NewHolder(auth.Credential{Login: "viewer", Client: auth.ClientApp{ID: "client"}, Access: "oauth:stale", Refresh: "refresh-stale"}, nil)
	saved := auth.TokenCredentials{Username: "viewer", ClientID: "client", OAuthToken: "oauth:saved-elsewhere", RefreshToken: "refresh-saved-elsewhere"}
	account := sharedIRCRefresh(runtimeauth.Config{Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
			if c.OAuthToken == "oauth:stale" {
				return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
			}
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Reload: func(context.Context) (auth.TokenCredentials, error) { return saved, nil },
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{}, errors.New("granted a refresh although another process had saved one")
		}}, holder)

	if err := liveIRCConfig(config.Default(), holder, account, debuglog.Logger{}).ValidateOAuth(context.Background()); err != nil {
		t.Fatalf("ValidateOAuth = %v, want the saved token adopted", err)
	}

	if got := holder.Current(); got.Access != saved.OAuthToken || got.Refresh != saved.RefreshToken {
		t.Fatal("holder still has the expired tokens after the manager adopted the saved ones")
	}
}
