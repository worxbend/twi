package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// rotatingTwitch fakes the Twitch endpoints a live chat with --allow-send
// calls. Like Twitch's, its refresh tokens are single use: each grant
// rotates both tokens and refuses a refresh token already spent. Its Helix
// send answers 401 to the starting access token, which has expired.
type rotatingTwitch struct {
	mu         sync.Mutex
	generation int // of the one refresh token the grant accepts
	refused    int // grants that presented a spent refresh token
}

func newRotatingTwitch(t *testing.T) (*rotatingTwitch, twitchEndpoints) {
	t.Helper()
	fake := &rotatingTwitch{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", fake.grant)
	mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"client_id":"client","login":"viewer","user_id":"1","scopes":["chat:read","chat:edit","user:read:chat","user:write:chat"],"expires_in":3600}`)
	})
	mux.HandleFunc("GET /helix", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"room","login":"alpha"}]}`)
	})
	mux.HandleFunc("POST /helix", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer access-0" {
			http.Error(w, `{"status":401,"message":"invalid access token"}`, http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":[{"message_id":"m1","is_sent":true}]}`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fake, twitchEndpoints{oauthToken: server.URL + "/token", oauthValidate: server.URL + "/validate", helix: server.URL + "/helix"}
}

func (f *rotatingTwitch) grant(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.FormValue("refresh_token") != fmt.Sprintf("refresh-%d", f.generation) {
		f.refused++
		http.Error(w, `{"status":400,"message":"Invalid refresh token"}`, http.StatusBadRequest)
		return
	}
	f.generation++
	fmt.Fprintf(w, `{"access_token":"access-%d","refresh_token":"refresh-%d","expires_in":14400,"token_type":"bearer"}`, f.generation, f.generation)
}

// refusedGrants is how many grants presented a spent refresh token.
func (f *rotatingTwitch) refusedGrants() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refused
}

// environmentChat is a live chat config with environment credentials: no
// saved record, so no other process can hand the session a rotation.
func environmentChat() config.Config {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha"}
	cfg.Twitch = config.TwitchConfig{Username: "viewer", ClientID: "client", OAuthToken: "oauth:access-0", RefreshToken: "refresh-0"}
	return cfg
}

// GAP2-2: `twi chat --allow-send` with environment credentials built one
// token manager for IRC and one for the Helix sender, both holding the
// starting refresh token. The first refresh spent it, and the other
// manager's next refresh was refused, which ended chat or the sends.
// One manager serves both now: the refresh the sender makes is the token
// the next IRC connection uses, and that connection's own refresh redeems
// the rotated refresh token.
func TestLiveChatSenderRefreshReachesTheNextIRCConnection(t *testing.T) {
	t.Parallel()
	twitchFake, endpoints := newRotatingTwitch(t)
	w := testState(t)
	w.endpoints = endpoints
	var connections []irc.Config
	w.newIRCClient = func(cfg irc.Config) (twitch.ChatClient, error) {
		connections = append(connections, cfg)
		return nil, nil
	}
	cfg := environmentChat()
	ctx := t.Context()
	session := w.newChatAuth(cfg, credentials.Resolution{}, nil)
	connect := w.liveIRCTransportFactory(cfg, session, debuglog.Logger{})
	if _, err := connect(ctx); err != nil {
		t.Fatalf("first IRC connection: %v", err)
	}
	sender, err := w.newProducerDelivery(ctx, cfg, credentials.Resolution{}, cli.DeliverySettings{Transport: automation.TransportHelix, Auth: automation.AuthorizationUser, Rate: cli.RateWait,
		RequestTimeout: time.Second, ConnectTimeout: time.Second, Session: session})
	if err != nil {
		t.Fatalf("sender setup: %v", err)
	}
	t.Cleanup(func() { _ = sender.Close() })

	// The starting token has expired: the send refreshes once and resends.
	if receipt, outcome := sender.Deliver(ctx, producer.Message{Channel: "alpha", Text: "hi"}); outcome != producer.OutcomeSent {
		t.Fatalf("send outcome %d, receipt %+v; want sent after one refresh", outcome, receipt)
	}
	if _, err := connect(ctx); err != nil {
		t.Fatalf("second IRC connection: %v", err)
	}
	next := connections[1]
	if next.OAuthToken != "oauth:access-1" {
		t.Fatalf("the next IRC connection logs in with %q, want the sender's oauth:access-1", next.OAuthToken)
	}
	refreshed, err := next.RefreshOAuth(ctx, time.Now())

	if err != nil || refreshed.AccessToken != "oauth:access-2" {
		t.Fatalf("IRC refresh after the sender's = %+v, %v; want oauth:access-2 from the rotated refresh token", refreshed, err)
	}
	if refused := twitchFake.refusedGrants(); refused != 0 {
		t.Fatalf("Twitch refused %d grants for a spent refresh token, want none", refused)
	}
	if got := session.Token(); got != "oauth:access-2" {
		t.Fatalf("the Helix features read %q, want the IRC refresh's oauth:access-2", got)
	}
}

// GAP2-2 on `twi chat --transport eventsub --allow-send`: the EventSub
// reader and the sender each built a token manager over the same
// environment refresh token, and ctrl+r built the reader another, so the
// first refresh spent the token the others still held. The chat's
// SessionAuth holds its first reader's manager now: a reconnect's reader and
// the sender use it, so the reader's next refresh redeems the token the
// sender's refresh rotated.
func TestEventSubChatReadersAndSenderShareOneManager(t *testing.T) {
	t.Parallel()
	twitchFake, endpoints := newRotatingTwitch(t)
	w := testState(t)
	w.endpoints = endpoints
	cfg := environmentChat()
	ctx := t.Context()
	session := &cli.SessionAuth{}
	req := cli.ReaderRequest{Channels: cfg.Chat.DefaultChannels, Transport: automation.TransportEventSub, ConnectTimeout: time.Second, Interactive: true, Session: session}
	held := func() *runtimeauth.Manager {
		return session.Manager(func() *runtimeauth.Manager {
			t.Fatal("no reader built the chat's token manager")
			return nil
		})
	}
	first, err := w.newDataReader(cfg, credentials.Resolution{}, req)
	if err != nil {
		t.Fatalf("first reader: %v", err)
	}
	reader := held()
	sender, err := w.newProducerDelivery(ctx, cfg, credentials.Resolution{}, cli.DeliverySettings{Transport: automation.TransportHelix, Auth: automation.AuthorizationUser, Rate: cli.RateWait,
		RequestTimeout: time.Second, ConnectTimeout: time.Second, Session: reader})
	if err != nil {
		t.Fatalf("sender setup: %v", err)
	}
	t.Cleanup(func() { _ = sender.Close() })

	// The starting token has expired: the send refreshes once and resends.
	if receipt, outcome := sender.Deliver(ctx, producer.Message{Channel: "alpha", Text: "hi"}); outcome != producer.OutcomeSent {
		t.Fatalf("send outcome %d, receipt %+v; want sent after one refresh", outcome, receipt)
	}
	second, err := w.newDataReader(cfg, credentials.Resolution{}, req)
	if err != nil {
		t.Fatalf("reconnect's reader: %v", err)
	}
	// Only the sender validated a manager: a reader over another one would
	// know no identity.
	if held() != reader || first.Identity().Login != "viewer" || second.Identity().Login != "viewer" {
		t.Fatalf("reader identities %q and %q; want both readers on the sender's validated manager", first.Identity().Login, second.Identity().Login)
	}
	if got := reader.Token(); got != "oauth:access-1" {
		t.Fatalf("the chat's manager holds %q, want the sender's oauth:access-1", got)
	}

	if err := reader.Refresh(ctx); err != nil || reader.Token() != "oauth:access-2" {
		t.Fatalf("reader refresh after the sender's = %q, %v; want oauth:access-2 from the rotated refresh token", reader.Token(), err)
	}
	if refused := twitchFake.refusedGrants(); refused != 0 {
		t.Fatalf("Twitch refused %d grants for a spent refresh token, want none", refused)
	}
}

// The transport factory reads the manager on every connection, so ctrl+r
// after a refresh logs in with the rotated tokens. It once closed over a
// config.Config by value and rebuilt the client with the pre-refresh access
// token and the already-rotated refresh token, which Twitch had invalidated:
// the documented way out of a dropped chat was what made it unrecoverable.
func TestTransportFactoryUsesRefreshedCredentials(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "viewer", OAuthToken: "oauth:stale", RefreshToken: "refresh-stale", ClientID: "client-id", ClientSecret: "client-secret"}
	manager := runtimeauth.New(runtimeauth.Config{Env: testEnv(t), Credentials: cfg.Twitch.TokenCredentials(), Required: auth.RequiredChatScopes(),
		Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer", UserID: "1"}, Scopes: auth.RequiredChatScopes()}, nil
		}),
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: "fresh", RefreshToken: "refresh-fresh"}, nil
		}})
	// A refresh lands mid-session, rotating both tokens.
	if err := manager.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	// What a subsequent ctrl+r would build the replacement transport from.
	ircCfg := liveIRCConfig(cfg, manager, newIRCAuth(manager, debuglog.Logger{}), debuglog.Logger{})

	if ircCfg.OAuthToken != "oauth:fresh" {
		t.Errorf("reconnect would use token %q, want the refreshed %q", ircCfg.OAuthToken, "oauth:fresh")
	}
	if ircCfg.RefreshOAuth == nil {
		t.Error("reconnect lost the ability to refresh")
	}
	if !slices.Contains(ircCfg.Secrets, secret.NewSecret("refresh-fresh")) {
		t.Error("reconnect would not redact the rotated refresh token")
	}
	if !slices.Contains(ircCfg.Secrets, secret.NewSecret("client-secret")) {
		t.Error("reconnect would not redact the client secret")
	}
}

// TestRotatedTokensAreRedactedFromDebugLog pins SEC-005. The debug logger
// learned its secrets once, at open, and the IRC transport took its own copy
// before any refresh. A mid-session refresh then minted tokens no copy knew
// about, so an error echoing the bare new token reached the log in clear.
// The chat's manager has the logger learn each token before installing it.
// Failure messages name the leak but never print the log, which would hold
// the token.
func TestRotatedTokensAreRedactedFromDebugLog(t *testing.T) {
	t.Parallel()
	const rotatedAccess, rotatedRefresh = "rotatedaccesstokenfixture", "rotatedrefreshtokenfixture"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":3600,"token_type":"bearer"}`, rotatedAccess, rotatedRefresh)
	})
	mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"client_id":"client","login":"viewer","user_id":"1","scopes":["chat:read","chat:edit"],"expires_in":3600}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	w := testState(t)
	w.endpoints.oauthToken, w.endpoints.oauthValidate = server.URL+"/token", server.URL+"/validate"
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "viewer", ClientID: "client", OAuthToken: "oauth:startupaccessfixture", RefreshToken: "startuprefreshfixture"}
	var buf bytes.Buffer
	logger := debuglog.New(&buf, debuglog.Options{Enabled: true, Secrets: []secret.Secret{cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken}})
	manager := w.newChatAuth(cfg, credentials.Resolution{}, logger)
	ircCfg := liveIRCConfig(cfg, manager, newIRCAuth(manager, logger), logger)
	// irc.NewClient registers its token like this, before any refresh happens.
	transportLogger := ircCfg.DebugLogger
	transportLogger.AddSecrets(secret.NewSecret(ircCfg.OAuthToken))

	if _, err := ircCfg.RefreshOAuth(t.Context(), time.Now()); err != nil {
		t.Fatalf("RefreshOAuth: %v", err)
	}
	transportLogger.Log(t.Context(), "test.rotated_token", debuglog.Err("error", fmt.Errorf("login rejected %s; refresh %s", rotatedAccess, rotatedRefresh)))

	if output := buf.String(); strings.Contains(output, rotatedAccess) || strings.Contains(output, rotatedRefresh) {
		t.Error("debug log contains a rotated token unredacted")
	}
	if manager.Token() != "oauth:"+rotatedAccess {
		t.Fatal("the manager did not install the rotated access token")
	}
}
