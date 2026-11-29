package cli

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
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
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
	t.Setenv("XDG_STATE_HOME", t.TempDir())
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
			settings := DeliverySettings{Transport: tt.transport, ConnectTimeout: time.Second, RequestTimeout: time.Second, Rate: "wait"}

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

// The TUI sender reports a delivery by its Outcome: accepted with a time, a
// local rate refusal as twitch.ErrRateLimited, anything else as a redacted
// send error carrying the drop message.
func TestAcknowledgedSenderMapsOutcomes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		quota       error
		wantErr     error
		wantText    string
		wantLimited bool
	}{
		{name: "accepted"},
		{name: "rate limited", quota: sendquota.ErrLimited, wantErr: twitch.ErrRateLimited, wantLimited: true},
		{name: "quota failure", quota: errors.New("journal unreadable"), wantText: "Twitch send rejected: send permit unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			delivery, err := producer.New(producer.Config{Auth: transportAuth{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
				Quota: permitFunc(func(context.Context, string, string, sendquota.Role) error { return tt.quota }),
				Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
					return producer.Acknowledgement{MessageID: "m1", Sent: true}, nil
				})})
			if err != nil {
				t.Fatal(err)
			}

			result, err := (&acknowledgedSender{delivery: delivery}).Send(context.Background(), livechat.SendRequest{Channel: "alpha", Text: "hi"})

			switch {
			case tt.quota == nil && (err != nil || result.MessageID != "m1" || result.AcceptedAt.IsZero()):
				t.Fatalf("accepted send = %+v, %v", result, err)
			case tt.wantErr != nil && (!errors.Is(err, tt.wantErr) || !result.RateLimited || result.Detail != "send permit unavailable"):
				t.Fatalf("rate-limited send = %+v, %v", result, err)
			case tt.wantText != "" && (err == nil || err.Error() != tt.wantText || result.RateLimited):
				t.Fatalf("failed send = %+v, %v; want error %q", result, err, tt.wantText)
			}
		})
	}
}

// §10.6: a refresh whose saved-token write fails keeps the new token, and the
// write error reaches the IRC transport once, through OnOAuthRefresh.
func TestSharedIRCRefreshReportsPersistFailureOnce(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"replacement","refresh_token":"rotated","expires_in":3600,"scope":["chat:read","chat:edit"]}`)
	}))
	defer server.Close()
	holder := credentials.NewHolder(auth.Credential{Login: "viewer", Client: auth.ClientApp{ID: "client"}, Access: secret.NewSecret("oauth:old"), Refresh: secret.NewSecret("refresh")}, nil)
	diskFull := errors.New("disk full")
	authConfig := runtimeauth.Config{Credentials: auth.TokenCredentialsFor(holder.Current()), Required: auth.RequiredChatScopes(), Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{URL: server.URL}),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Persist: func(context.Context, secret.Secret, auth.RefreshResult) error { return diskFull }}
	account := sharedIRCRefresh(authConfig, holder, debuglog.Logger{})

	refreshed, err := account.refresh(context.Background(), time.Now())

	if err != nil || holder.Current().Access.Reveal() != "oauth:replacement" || holder.Current().Refresh.Reveal() != "rotated" {
		t.Fatalf("refresh = %v; holder keeps the rotated tokens: %t", err, holder.Current().Access.Reveal() == "oauth:replacement")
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

	wait := helixSendConfig(base, token, DeliverySettings{Rate: "wait", RequestTimeout: 3 * time.Second})
	fail := helixSendConfig(base, token, DeliverySettings{Rate: "fail", RequestTimeout: time.Second})

	if wait.Endpoint != base.Endpoint || wait.ClientID != "client" || wait.OAuthTokenSource() != "oauth:token" || wait.RequestTimeout != 3*time.Second || wait.RetryPolicy != nil {
		t.Fatalf("wait config %+v", wait)
	}
	if fail.RetryPolicy == nil || fail.RetryPolicy.Wait || fail.RequestTimeout != time.Second {
		t.Fatalf("fail config %+v", fail)
	}
}
