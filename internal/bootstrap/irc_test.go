package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// The transport factory builds its token manager once, not per transport:
// the second connection's validation runs on the manager that validated
// the first, so a token that now names another account is refused. Twitch's
// validation endpoint is a fake that answers with another account the
// second time.
func TestLiveIRCTransportFactoryBuildsOneTokenManager(t *testing.T) {
	t.Parallel()
	var validations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		userID := map[int32]string{1: "first-account", 2: "other-account"}[validations.Add(1)]
		fmt.Fprintf(w, `{"client_id":"client","login":"viewer","user_id":%q,"scopes":["chat:read","chat:edit"],"expires_in":3600}`, userID)
	}))
	defer server.Close()
	w := testState(t)
	w.endpoints.oauthValidate = server.URL
	var built []irc.Config
	w.newIRCClient = func(cfg irc.Config) (twitch.ChatClient, error) {
		built = append(built, cfg)
		return nil, nil
	}
	holder := credentials.NewHolder(auth.Credential{Client: auth.ClientApp{ID: "client"}, Access: secret.NewSecret("oauth:token")}, nil)
	factory := w.liveIRCTransportFactory(config.Default(), holder, debuglog.Logger{}, credentials.Resolution{})

	for range 2 {
		if _, err := factory(context.Background()); err != nil {
			t.Fatalf("factory = %v", err)
		}
	}

	if err := built[0].ValidateOAuth(context.Background()); err != nil {
		t.Fatalf("first connection ValidateOAuth = %v", err)
	}
	if err := built[1].ValidateOAuth(context.Background()); !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("second connection ValidateOAuth = %v, want the account change refused", err)
	}
}

// Every reconnect of a chat session shares one token manager, so what the
// first connection validated still holds after ctrl+r: a token that turns
// out to belong to another Twitch account is refused, as it is within one
// connection. A manager per reconnect forgot the account each time.
func TestLiveIRCReconnectsShareOneTokenManager(t *testing.T) {
	holder := credentials.NewHolder(auth.Credential{Client: auth.ClientApp{ID: "client"}, Access: secret.NewSecret("oauth:token")}, nil)
	var validations atomic.Int32
	account := sharedIRCRefresh(runtimeauth.Config{Env: testEnv(t), Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			userID := map[int32]string{1: "first-account", 2: "other-account"}[validations.Add(1)]
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{UserID: userID}, Scopes: auth.RequiredChatScopes()}, nil
		})}, holder, debuglog.Logger{})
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
	t.Parallel()
	holder := credentials.NewHolder(auth.Credential{Login: "viewer", Client: auth.ClientApp{ID: "client"}, Access: "oauth:stale", Refresh: "refresh-stale"}, nil)
	saved := auth.TokenCredentials{Username: "viewer", ClientID: "client", OAuthToken: "oauth:saved-elsewhere", RefreshToken: "refresh-saved-elsewhere"}
	account := sharedIRCRefresh(runtimeauth.Config{Env: testEnv(t), Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
			if c.OAuthToken == "oauth:stale" {
				return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
			}
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Reload: func(context.Context) (auth.TokenCredentials, error) { return saved, nil },
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{}, errors.New("granted a refresh although another process had saved one")
		}}, holder, debuglog.Logger{})

	if err := liveIRCConfig(config.Default(), holder, account, debuglog.Logger{}).ValidateOAuth(context.Background()); err != nil {
		t.Fatalf("ValidateOAuth = %v, want the saved token adopted", err)
	}

	if got := holder.Current(); got.Access != saved.OAuthToken || got.Refresh != saved.RefreshToken {
		t.Fatal("holder still has the expired tokens after the manager adopted the saved ones")
	}
}

// SEC-012: a save failure belongs to the rotation that failed. The hourly
// validation's refresh could not save its token; the later IRC refresh
// adopted a token another process saved, so its OnOAuthRefresh reports
// nothing. The old Persist wrapper parked the first failure and handed it
// to whichever OnOAuthRefresh came next; the validation's failure is logged.
func TestSharedIRCRefreshReportsOnlyItsOwnPersistFailure(t *testing.T) {
	t.Parallel()
	var debugLog bytes.Buffer
	logger := debuglog.New(&debugLog, debuglog.Options{Enabled: true})
	holder := credentials.NewHolder(auth.Credential{Login: "viewer", Client: auth.ClientApp{ID: "client"}, Access: "oauth:old", Refresh: "refresh-old"}, nil)
	saved := auth.TokenCredentials{Username: "viewer", ClientID: "client", OAuthToken: "oauth:old", RefreshToken: "refresh-old"}
	account := sharedIRCRefresh(runtimeauth.Config{Env: testEnv(t), Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
			if c.OAuthToken == "oauth:old" {
				return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
			}
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Reload: func(context.Context) (auth.TokenCredentials, error) { return saved, nil },
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: "oauth:rotated", RefreshToken: "refresh-rotated"}, nil
		},
		Persist: func(context.Context, secret.Secret, auth.RefreshResult) error { return errors.New("disk full") }}, holder, logger)

	if err := account.validate(context.Background()); err != nil {
		t.Fatalf("validate = %v, want the unsaved rotation kept for this session", err)
	}
	if want := `"event":"cli.irc.validate_refresh.persistence_failed","error":"disk full"`; !strings.Contains(debugLog.String(), want) {
		t.Fatalf("debug log missing %s:\n%s", want, debugLog.String())
	}
	if holder.Current().Access != "oauth:rotated" {
		t.Fatal("holder lost the rotation the store could not save")
	}
	saved = auth.TokenCredentials{Username: "viewer", ClientID: "client", OAuthToken: "oauth:saved-elsewhere", RefreshToken: "refresh-elsewhere"}
	refreshed, err := account.refresh(context.Background(), time.Now())
	if err != nil || refreshed.AccessToken != "oauth:saved-elsewhere" {
		t.Fatalf("refresh = %v, want the saved token adopted", err)
	}

	if err := account.onRefresh(context.Background(), refreshed); err != nil {
		t.Fatalf("OnOAuthRefresh = %v, want nil: this refresh saved nothing that failed", err)
	}
}

func TestSharedIRCRefreshReportsAccurateRefreshTokenUpdatedAndNormalizesAccess(t *testing.T) {
	t.Parallel()
	holder := credentials.NewHolder(auth.Credential{Login: "viewer", Client: auth.ClientApp{ID: "client"}, Access: "oauth:old", Refresh: "refresh-1"}, nil)
	step := 0
	account := sharedIRCRefresh(runtimeauth.Config{
		Env:         testEnv(t),
		Credentials: auth.TokenCredentialsFor(holder.Current()),
		Required:    auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			step++
			if step == 1 {
				return auth.RefreshResult{AccessToken: "bare-rotated", RefreshToken: "refresh-2"}, nil
			}
			return auth.RefreshResult{AccessToken: "bare-unchanged"}, nil
		},
	}, holder, debuglog.Logger{})

	first, err := account.refresh(context.Background(), time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("first refresh error = %v", err)
	}
	if first.AccessToken != "oauth:bare-rotated" || first.RefreshToken != "refresh-2" || !first.RefreshTokenUpdated {
		t.Fatalf("first refresh = %+v, want normalized oauth:bare-rotated with RefreshTokenUpdated=true", first)
	}

	second, err := account.refresh(context.Background(), time.Date(2026, 9, 1, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("second refresh error = %v", err)
	}
	if second.AccessToken != "oauth:bare-unchanged" || second.RefreshToken != "refresh-2" || second.RefreshTokenUpdated {
		t.Fatalf("second refresh = %+v, want normalized oauth:bare-unchanged with RefreshTokenUpdated=false", second)
	}
}
