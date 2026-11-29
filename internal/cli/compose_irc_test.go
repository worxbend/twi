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
