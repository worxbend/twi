package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// fakeHelixChat answers the Helix calls a user delivery makes: the channel
// lookup and Send Chat Message, counting the sends.
func fakeHelixChat(t *testing.T, sends *atomic.Int32) helix.ClientConfig {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Query().Get("login") == "alpha":
			fmt.Fprint(w, `{"data":[{"id":"room","login":"alpha"}]}`)
		case r.Method == http.MethodPost:
			sends.Add(1)
			fmt.Fprint(w, `{"data":[{"message_id":"m1","is_sent":true}]}`)
		default:
			t.Errorf("unexpected Helix call %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return helix.ClientConfig{Endpoint: server.URL, HTTPClient: server.Client(), ClientID: "client"}
}

// validUserManager is a runtimeauth manager whose token validates offline
// with scopes for the bot account.
func validUserManager(scopes ...auth.Scope) *runtimeauth.Manager {
	return runtimeauth.New(runtimeauth.Config{Credentials: auth.TokenCredentials{Username: "bot", OAuthToken: "oauth:token", ClientID: "client"}, Required: scopes,
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "bot", UserID: "sender"}, Scopes: scopes}, nil
		})})
}

// §10.6: --transport picks the sender. Helix sends through Send Chat Message
// and refuses /me; IRC takes /me and sends over its own session, never Helix.
func TestNewUserProducerDeliverySelectsTheTransport(t *testing.T) {
	t.Parallel()
	errDial := errors.New("dial refused by test")
	for _, tt := range []struct {
		transport    automation.Transport
		scopes       []auth.Scope
		msg          producer.Message
		want         producer.Outcome
		wantSends    int32
		wantDialsMin int32
	}{
		{automation.TransportHelix, []auth.Scope{auth.ScopeUserWriteChat}, producer.Message{Channel: "alpha", Text: "hi"}, producer.OutcomeSent, 1, 0},
		{automation.TransportHelix, []auth.Scope{auth.ScopeUserWriteChat}, producer.Message{Channel: "alpha", Text: "waves", Action: true}, producer.OutcomeInvalid, 0, 0},
		{automation.TransportIRC, []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit}, producer.Message{Channel: "alpha", Text: "waves", Action: true}, producer.OutcomeUnavailable, 0, 1},
	} {
		t.Run(fmt.Sprintf("%s action=%t", tt.transport, tt.msg.Action), func(t *testing.T) {
			var sends, dials atomic.Int32
			ic := irc.ProducerConfig{Quota: sendquota.NewStore(t.TempDir(), nil), Dial: func(context.Context) (net.Conn, error) {
				dials.Add(1)
				return nil, errDial
			}}
			settings := cli.DeliverySettings{Transport: tt.transport, ConnectTimeout: time.Second, RequestTimeout: time.Second, Rate: "wait"}

			delivery, err := newUserProducerDelivery(context.Background(), validUserManager(tt.scopes...), fakeHelixChat(t, &sends), ic, settings)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = delivery.Close() })
			receipt, outcome := delivery.Deliver(context.Background(), tt.msg)

			if outcome != tt.want || sends.Load() != tt.wantSends || dials.Load() < tt.wantDialsMin || tt.wantDialsMin == 0 && dials.Load() != 0 {
				t.Fatalf("outcome=%d receipt=%+v helix sends=%d irc dials=%d; want outcome %d, %d sends, at least %d dials", outcome, receipt, sends.Load(), dials.Load(), tt.want, tt.wantSends, tt.wantDialsMin)
			}
		})
	}
}

// A chat session's manager requires only the chat scopes, so an
// --allow-send delivery over it checks its own: a token without
// user:write:chat still fails sender setup with the missing scope.
func TestUserDeliveryOverAChatManagerChecksItsOwnScopes(t *testing.T) {
	t.Parallel()
	var sends atomic.Int32
	settings := cli.DeliverySettings{Transport: automation.TransportHelix, ConnectTimeout: time.Second, RequestTimeout: time.Second, Rate: cli.RateWait}

	delivery, err := newUserProducerDelivery(context.Background(), validUserManager(auth.RequiredChatScopes()...), fakeHelixChat(t, &sends), irc.ProducerConfig{}, settings)

	missing, ok := errors.AsType[*runtimeauth.ScopeMissingError](err)
	if delivery != nil || !ok || len(missing.Missing) != 1 || missing.Missing[0] != auth.ScopeUserWriteChat || !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("newUserProducerDelivery = %v, %v; want the missing user:write:chat refused as an auth failure", delivery, err)
	}
}

// §10.6: a refresh whose saved-token write fails keeps the new token, and the
// write error reaches the IRC transport once, through OnOAuthRefresh.
func TestIRCAuthReportsPersistFailureOnce(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"replacement","refresh_token":"rotated","expires_in":3600,"scope":["chat:read","chat:edit"]}`)
	}))
	defer server.Close()
	diskFull := errors.New("disk full")
	manager := runtimeauth.New(runtimeauth.Config{Env: testEnv(t), Credentials: auth.TokenCredentials{Username: "viewer", ClientID: "client", OAuthToken: "oauth:old", RefreshToken: "refresh"},
		Required: auth.RequiredChatScopes(), Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{URL: server.URL}),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Persist: func(context.Context, secret.Secret, auth.RefreshResult) error { return diskFull }})
	account := newIRCAuth(manager, debuglog.Logger{})

	refreshed, err := account.refresh(context.Background(), time.Now())

	if current := manager.Credentials(); err != nil || current.OAuthToken.Reveal() != "oauth:replacement" || current.RefreshToken.Reveal() != "rotated" {
		t.Fatalf("refresh = %v; the manager keeps the rotated tokens: %t", err, current.OAuthToken.Reveal() == "oauth:replacement")
	}
	if err := account.onRefresh(context.Background(), refreshed); !errors.Is(err, diskFull) {
		t.Fatalf("first OnOAuthRefresh = %v, want the persist failure", err)
	}
	if err := account.onRefresh(context.Background(), refreshed); err != nil {
		t.Fatalf("second OnOAuthRefresh = %v, want nil: the failure is reported once", err)
	}
}

// CLI-007: user and app producers share one Helix config rule. It keeps the
// caller's endpoint and client ID, takes the token and request timeout, and
// turns off the retry wait only for --rate-limit fail.
func TestHelixSendConfigAppliesTheRateLimitPolicy(t *testing.T) {
	t.Parallel()
	token := func() string { return "oauth:token" }
	base := helix.ClientConfig{Endpoint: "http://127.0.0.1:1", ClientID: "client"}

	wait := helixSendConfig(base, token, cli.DeliverySettings{Rate: "wait", RequestTimeout: 3 * time.Second})
	fail := helixSendConfig(base, token, cli.DeliverySettings{Rate: "fail", RequestTimeout: time.Second})

	if wait.Endpoint != base.Endpoint || wait.ClientID != "client" || wait.OAuthTokenSource() != "oauth:token" || wait.RequestTimeout != 3*time.Second || wait.RetryPolicy != nil {
		t.Fatalf("wait config %+v", wait)
	}
	if fail.RetryPolicy == nil || fail.RetryPolicy.Wait || fail.RequestTimeout != time.Second {
		t.Fatalf("fail config %+v", fail)
	}
}

// The quota adapter maps producer roles onto the journal and reports a
// fail-fast refusal as producer.ErrLimited without dropping the cause.
func TestSendPermitsMapsProducerRoleAndLimit(t *testing.T) {
	t.Parallel()
	now := time.Now()
	permits := sendPermits{store: sendquota.NewStore(t.TempDir(), func() time.Time { return now }), settings: cli.DeliverySettings{Rate: "fail"}}
	ctx := context.Background()
	if err := permits.PermitRole(ctx, "bot", "alpha", producer.RoleNormal); err != nil {
		t.Fatalf("first normal permit: %v", err)
	}
	for _, role := range []producer.Role{producer.RoleBroadcaster, producer.RoleModerator} {
		if err := permits.PermitRole(ctx, "bot", "alpha", role); err != nil {
			t.Fatalf("%s paced as normal: %v", role, err)
		}
	}
	err := permits.PermitRole(ctx, "bot", "alpha", producer.RoleNormal)
	if !errors.Is(err, producer.ErrLimited) || !errors.Is(err, sendquota.ErrLimited) {
		t.Fatalf("second normal permit = %v, want both limit sentinels", err)
	}
	if err := permits.PermitRole(ctx, "bot", "beta", producer.Role("claimed")); err == nil || errors.Is(err, producer.ErrLimited) {
		t.Fatalf("unknown role = %v, want a local refusal", err)
	}
}
