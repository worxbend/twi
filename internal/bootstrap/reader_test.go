package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage/storagetest"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// The reader builds over the transport the request selects without reaching
// the network: chatservice.New only validates its config. IRC is not held
// to the EventSub cap.
func TestNewDataReaderSelectsTransport(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		transport automation.Transport
		channels  int
	}{{automation.TransportIRC, 43}, {automation.TransportEventSub, 1}} {
		t.Run(string(tt.transport), func(t *testing.T) {
			channels := make([]string, tt.channels)
			for i := range channels {
				channels[i] = fmt.Sprintf("chan%02d", i)
			}
			cfg := config.Default()
			cfg.Twitch.OAuthToken = "tok"

			service, err := testState(t).newDataReader(cfg, credentials.Resolution{}, cli.ReaderRequest{Channels: channels, Transport: tt.transport, ConnectTimeout: time.Second})

			if err != nil || len(service.SelectedChannels()) != tt.channels {
				t.Fatalf("newDataReader = %v, %v; want %d selected channels", service, err, tt.channels)
			}
		})
	}
}

// RUN-6: the TUI's EventSub reader reconnects until the user quits; a
// headless reader keeps chatservice's default budget, so consume and record
// still exit after five failed reconnects.
func TestReaderReconnectsUntilQuitOnlyWhenInteractive(t *testing.T) {
	t.Parallel()
	if got := readerReconnects(cli.ReaderRequest{Interactive: true}); got != math.MaxInt {
		t.Errorf("interactive reader budget = %d, want math.MaxInt", got)
	}
	if got := readerReconnects(cli.ReaderRequest{}); got != 0 {
		t.Errorf("headless reader budget = %d, want 0, chatservice's default", got)
	}
}

func TestEventSubPartialIdentityResolution(t *testing.T) {
	t.Parallel()
	selected := []string{"alpha", "missing", "beta"}
	users := []broadcast.UserIdentity{{Login: "BETA", UserID: "2"}, {Login: "alpha", UserID: "1"}}
	if _, _, err := resolveEventSubChannels(selected, users, false); err == nil {
		t.Fatal("strict resolution accepted missing channel")
	}
	resolved, excluded, err := resolveEventSubChannels(selected, users, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != 2 || resolved[0].Login != "alpha" || resolved[0].ID != "1" || resolved[1].Login != "beta" || resolved[1].ID != "2" || len(excluded) != 1 || excluded[0] != "missing" {
		t.Fatalf("resolution=%+v exclusions=%v", resolved, excluded)
	}
	if _, _, err := resolveEventSubChannels([]string{"missing"}, users, true); err == nil {
		t.Fatal("partial selection without healthy channels succeeded")
	}
}

// TestEventSubSubscriberAdaptsHelix pins NET-010: the cli adapter hands the
// eventsub port Helix's cost and its typed rate-limit error unchanged.
func TestEventSubSubscriberAdaptsHelix(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	status.Store(http.StatusAccepted)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, `{"total_cost":2,"max_total_cost":10}`)
	}))
	defer server.Close()
	subscriber := eventSubSubscriber{helix.NewEventSubSubscriptionsClient(helix.ClientConfig{Endpoint: server.URL, HTTPClient: server.Client(), ClientID: "client", OAuthToken: "token"})}
	sub := eventsub.Subscription{Type: "channel.chat.message", Version: "1", Condition: map[string]string{"broadcaster_user_id": "1", "user_id": "2"}, SessionID: "session"}
	cost, err := subscriber.Create(context.Background(), sub)
	if err != nil || cost != (eventsub.Cost{Total: 2, Max: 10}) {
		t.Fatalf("Create = %+v, %v; want {2 10}, nil", cost, err)
	}
	status.Store(http.StatusTooManyRequests)
	_, err = subscriber.Create(context.Background(), sub)
	var httpErr *helix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || httpErr.RetryAfter == 0 {
		t.Fatalf("Create error = %v, want *helix.HTTPError 429 with Retry-After", err)
	}
}

func TestHeadlessIRCRefreshKeepsReadOnlyCapabilityAndSinglePersistence(t *testing.T) {
	t.Parallel()
	var refreshCalls, persistCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("refresh_token") != "refresh" {
			t.Error("wrong refresh token")
		}
		fmt.Fprint(w, `{"access_token":"replacement","refresh_token":"rotated","expires_in":3600,"scope":["chat:read"]}`)
	}))
	defer server.Close()
	creds := auth.TokenCredentials{Username: "reader", OAuthToken: "old", RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}
	manager := runtimeauth.New(runtimeauth.Config{Env: testEnv(t), Credentials: creds, Required: []auth.Scope{auth.ScopeChatRead}, Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{URL: server.URL}), Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Identity: auth.TokenIdentity{UserID: "1", Login: "reader"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
	}), Persist: func(context.Context, secret.Secret, auth.RefreshResult) error { persistCalls.Add(1); return nil }})
	if err := manager.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	config := headlessIRCConfig(manager, []string{"alpha"})
	refreshed, err := config.RefreshOAuth(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.AccessToken.Reveal() != "oauth:replacement" || refreshed.RefreshToken.Reveal() != "rotated" || manager.Token() != "oauth:replacement" {
		t.Fatal("refreshed credentials not shared")
	}
	if config.OnOAuthRefresh != nil || refreshCalls.Load() != 1 || persistCalls.Load() != 1 {
		t.Fatalf("duplicate persistence refresh=%d persist=%d", refreshCalls.Load(), persistCalls.Load())
	}
	if next := headlessIRCConfig(manager, []string{"alpha"}); next.OAuthToken != "oauth:replacement" || !slices.Contains(next.Secrets, secret.NewSecret("rotated")) {
		t.Fatal("reconnect factory retained stale credentials")
	}
}

func TestHeadlessIRCRefreshReportsAccurateRefreshTokenUpdatedAcrossRefreshes(t *testing.T) {
	t.Parallel()
	var step atomic.Int32
	creds := auth.TokenCredentials{Username: "reader", OAuthToken: "old", RefreshToken: "refresh-1", ClientID: "client", ClientSecret: "secret"}
	manager := runtimeauth.New(runtimeauth.Config{
		Env:         testEnv(t),
		Credentials: creds,
		Required:    []auth.Scope{auth.ScopeChatRead},
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Identity: auth.TokenIdentity{UserID: "1", Login: "reader"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
		}),
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			if step.Add(1) == 1 {
				return auth.RefreshResult{AccessToken: "bare-1", RefreshToken: "refresh-2"}, nil
			}
			return auth.RefreshResult{AccessToken: "bare-2"}, nil
		},
	})
	if err := manager.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	ircCfg := headlessIRCConfig(manager, []string{"alpha"})

	first, err := ircCfg.RefreshOAuth(context.Background(), time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("first RefreshOAuth error = %v", err)
	}
	if first.AccessToken != "oauth:bare-1" || first.RefreshToken != "refresh-2" || !first.RefreshTokenUpdated {
		t.Fatalf("first RefreshOAuth = %+v, want oauth:bare-1 / refresh-2 / RefreshTokenUpdated=true", first)
	}

	second, err := ircCfg.RefreshOAuth(context.Background(), time.Date(2026, 9, 1, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("second RefreshOAuth error = %v", err)
	}
	if second.AccessToken != "oauth:bare-2" || second.RefreshToken != "refresh-2" || second.RefreshTokenUpdated {
		t.Fatalf("second RefreshOAuth = %+v, want oauth:bare-2 / refresh-2 / RefreshTokenUpdated=false", second)
	}
}

// The TUI's reader reconnects until the user quits and shows no cause while
// it does, so the chat's debug log records, redacted, why each connection
// attempt failed.
func TestReaderLogsEachFailedConnection(t *testing.T) {
	t.Parallel()
	const token = "readeraccessfixture"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"client_id":"client","login":"reader","user_id":"1","scopes":["user:read:chat"],"expires_in":3600}`)
	})
	mux.HandleFunc("GET /helix", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"status":404,"message":"no user for `+token+`"}`, http.StatusNotFound)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	w := testState(t)
	w.endpoints.oauthValidate, w.endpoints.helix = server.URL+"/validate", server.URL+"/helix"
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "reader", ClientID: "client", OAuthToken: "oauth:" + token}
	var buf bytes.Buffer
	logger := debuglog.New(&buf, debuglog.Options{Enabled: true, Secrets: []secret.Secret{cfg.Twitch.OAuthToken, token}})
	service, err := w.newDataReader(cfg, credentials.Resolution{}, cli.ReaderRequest{Channels: []string{"alpha"}, Transport: automation.TransportEventSub, ConnectTimeout: time.Second, Interactive: true, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.Run(t.Context()); err == nil {
		t.Fatal("Run succeeded; want the user lookup's failure")
	}

	log := buf.String()
	if !strings.Contains(log, `"event":"chat.reader.connect.failed"`) || !strings.Contains(log, `"transport":"eventsub"`) || !strings.Contains(log, "HTTP 404") {
		t.Error("debug log does not record the failed EventSub connection and its cause")
	}
	if strings.Contains(log, token) {
		t.Error("debug log contains the access token unredacted")
	}
}

func TestEventSubFactoryClassifiesHelixAuthFailures(t *testing.T) {
	t.Parallel()
	scopes, _ := auth.CapabilityScopes("moderation-read")
	cases := []struct {
		name            string
		userStatus      int
		moderatedStatus int
		wantStatus      int
		wantAuth        bool
	}{
		{name: "users 401", userStatus: http.StatusUnauthorized, wantStatus: http.StatusUnauthorized, wantAuth: true},
		{name: "users 403", userStatus: http.StatusForbidden, wantStatus: http.StatusForbidden, wantAuth: true},
		{name: "users 500", userStatus: http.StatusInternalServerError, wantStatus: http.StatusInternalServerError, wantAuth: false},
		{name: "moderated 401", userStatus: http.StatusOK, moderatedStatus: http.StatusUnauthorized, wantStatus: http.StatusUnauthorized, wantAuth: true},
		{name: "moderated 403", userStatus: http.StatusOK, moderatedStatus: http.StatusForbidden, wantStatus: http.StatusForbidden, wantAuth: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Has("login") {
					if tc.userStatus != http.StatusOK {
						writeHelixError(w, tc.userStatus)
						return
					}
					fmt.Fprint(w, `{"data":[{"id":"2","login":"alpha"}]}`)
					return
				}
				writeHelixError(w, tc.moderatedStatus)
			}))
			defer server.Close()
			w := testState(t)
			w.endpoints.helix = server.URL
			manager := runtimeauth.New(runtimeauth.Config{
				Env: testEnv(t), Credentials: auth.TokenCredentials{Username: "reader", OAuthToken: "tok", ClientID: "client"},
				Required: []auth.Scope{auth.ScopeUserReadChat},
				Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
					return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{UserID: "1", Login: "reader"}, Scopes: scopes}, nil
				}),
			})
			if err := manager.Validate(context.Background()); err != nil {
				t.Fatal(err)
			}
			cfg := config.Default()
			cfg.Twitch.ClientID = "client"
			factory := w.eventSubFactory(cfg, manager, []string{"alpha"}, false, time.Second)
			_, err := factory(context.Background())
			httpErr, ok := errors.AsType[*helix.HTTPError](err)
			if !ok || httpErr.StatusCode != tc.wantStatus {
				t.Fatalf("factory error = %v, want *helix.HTTPError with status %d", err, tc.wantStatus)
			}
			if errors.Is(err, twitch.ErrAuthFailed) != tc.wantAuth {
				t.Fatalf("errors.Is(%v, twitch.ErrAuthFailed) = %v, want %v", err, !tc.wantAuth, tc.wantAuth)
			}
		})
	}
}

// A reader's token manager registers every token it installs on
// req.Secrets before installing it, and the live chat's on its sink: a
// refresh grant's tokens and saved tokens another process wrote. The chat
// session is that sink, so its debug log never prints a rotated token bare.
func TestReaderAuthRegistersInstalledTokensOnSecrets(t *testing.T) {
	t.Parallel()
	const adoptedAccess, adoptedRefresh = "adoptedaccessfixture", "adoptedrefreshfixture"
	for _, tt := range []struct {
		name   string
		status func(t *testing.T) credentials.Resolution
		tokens []string
	}{
		{name: "refresh grant", status: func(*testing.T) credentials.Resolution { return credentials.Resolution{} }, tokens: []string{grantedAccess, grantedRefresh}},
		{name: "saved by another process", status: func(t *testing.T) credentials.Resolution {
			store := storagetest.NewMemoryCredentialStore()
			if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "reader", ClientID: "client", AccessToken: adoptedAccess, RefreshToken: adoptedRefresh}); err != nil {
				t.Fatal(err)
			}
			return credentials.Resolution{Source: credentials.SourceStore, Store: store}
		}, tokens: []string{adoptedAccess, adoptedRefresh}},
	} {
		for _, build := range []struct {
			name    string
			manager func(w wiring, cfg config.Config, status credentials.Resolution, sink credentials.SecretSink) *runtimeauth.Manager
		}{
			{name: "reader", manager: func(w wiring, cfg config.Config, status credentials.Resolution, sink credentials.SecretSink) *runtimeauth.Manager {
				return w.readerAuth(cfg, status, cli.ReaderRequest{Transport: automation.TransportEventSub, Secrets: sink})
			}},
			{name: "live chat", manager: wiring.newChatAuth},
		} {
			t.Run(build.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				assertInstalledTokensLearned(t, build.manager, tt.status(t), tt.tokens)
			})
		}
	}
}

// grantedAccess and grantedRefresh are what assertInstalledTokensLearned's
// token endpoint grants.
const grantedAccess, grantedRefresh = "grantedaccessfixture", "grantedrefreshfixture"

// assertInstalledTokensLearned refreshes the manager build makes over status
// and checks that its sink learned tokens, the ones it installs, first.
func assertInstalledTokensLearned(t *testing.T, build func(wiring, config.Config, credentials.Resolution, credentials.SecretSink) *runtimeauth.Manager, status credentials.Resolution, tokens []string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":3600,"token_type":"bearer"}`, grantedAccess, grantedRefresh)
	})
	mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"client_id":"client","login":"reader","user_id":"1","scopes":["user:read:chat","chat:read","chat:edit"],"expires_in":3600}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	w := testState(t)
	w.endpoints.oauthToken, w.endpoints.oauthValidate = server.URL+"/token", server.URL+"/validate"
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "reader", ClientID: "client", OAuthToken: "oauth:startupaccess", RefreshToken: "startuprefresh"}
	var buf bytes.Buffer
	logger := debuglog.New(&buf, debuglog.Options{Enabled: true})

	manager := build(w, cfg, status, logger)
	if err := manager.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh returned error: %v", err)
	}
	logger.Log(context.Background(), "test.installed_token", debuglog.Err("error", errors.New("rejected "+strings.Join(tokens, " "))))

	if got := manager.Credentials().OAuthToken.Reveal(); got != "oauth:"+tokens[0] {
		t.Fatal("manager did not install the expected access token")
	}
	for _, token := range tokens {
		if strings.Contains(buf.String(), token) {
			t.Error("debug log contains an installed token unredacted")
		}
	}
}
