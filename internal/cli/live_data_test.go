package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

type readOnlyValidator func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error)

func (f readOnlyValidator) ValidateToken(ctx context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
	return f(ctx, c)
}
func TestHeadlessIRCRefreshKeepsReadOnlyCapabilityAndSinglePersistence(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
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
	manager := runtimeauth.New(runtimeauth.Config{Credentials: creds, Required: []auth.Scope{auth.ScopeChatRead}, Refresh: runtimeauth.EndpointRefresh(auth.TokenEndpoint{URL: server.URL}), Validator: readOnlyValidator(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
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

func TestDataErrorCodeClassifiesFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		err      error
		wantAuth bool
		wantCode exitCode
	}{
		{name: "auth failure", err: fmt.Errorf("validate: %w", twitch.ErrAuthFailed), wantAuth: true, wantCode: 3},
		{name: "local config failure", err: dataLocalError{errors.New("bad config")}, wantCode: 7},
		{name: "path failure", err: &os.PathError{Op: "open", Path: "/x", Err: os.ErrPermission}, wantCode: 7},
		{name: "auth wins over local", err: dataLocalError{twitch.ErrAuthFailed}, wantAuth: true, wantCode: 3},
		{name: "anything else is a connection failure", err: errors.New("dial tcp: refused"), wantCode: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isAuthDataError(tt.err); got != tt.wantAuth {
				t.Errorf("isAuthDataError = %v, want %v", got, tt.wantAuth)
			}
			if got := classifyDataError(tt.err); got != tt.wantCode {
				t.Errorf("classifyDataError = %d, want %d", got, tt.wantCode)
			}
		})
	}
}

// makeDataReaderCase drives makeDataReader up to the point it returns a
// service; nothing here reaches the network, because chatservice.New only
// validates its config.
type makeDataReaderCase struct {
	name         string
	transport    automation.Transport
	channels     int
	account      string
	configBody   string
	token        string
	wantChannels int
	wantErr      string
	wantCode     exitCode
}

var makeDataReaderCases = []makeDataReaderCase{
	{name: "eventsub is capped at MaxReadChannels", transport: "eventsub", channels: 43, token: "tok", wantErr: "EventSub supports up to 42 selected channels", wantCode: 4},
	{name: "irc is not held to the eventsub cap", transport: "irc", channels: 43, token: "tok", wantChannels: 43},
	{name: "eventsub within the cap builds a service", transport: "eventsub", channels: 1, token: "tok", wantChannels: 1},
	// CLI-004: an invalid --account is a usage error but exits 4 (remote).
	{name: "invalid account name", transport: "irc", channels: 1, account: "-bad", token: "tok", wantErr: "invalid account name", wantCode: 4},
	{name: "unparsable config is a local error", transport: "irc", channels: 1, configBody: "not a key value line\n", token: "tok", wantErr: ":1: expected key = value", wantCode: 7},
	{name: "missing token is an auth error", transport: "irc", channels: 1, wantErr: "auth_scope_missing", wantCode: 3},
}

func TestMakeDataReaderSelectsTransportAndClassifiesErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range makeDataReaderCases {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRunner(t, "TWI_TWITCH_OAUTH_TOKEN="+tt.token)
			r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, nil }

			service, err := r.makeDataReader(context.Background(), tt.options(t).readerRequest(tt.transport, false))

			if tt.wantCode != 0 {
				if service != nil || err == nil || !strings.Contains(err.Error(), tt.wantErr) || classifyDataError(err) != tt.wantCode {
					t.Fatalf("makeDataReader = %v, %v (code %d); want error containing %q with code %d", service, err, classifyDataError(err), tt.wantErr, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("makeDataReader error = %v", err)
			}
			if got := len(service.SelectedChannels()); got != tt.wantChannels {
				t.Fatalf("selected channels = %d, want %d", got, tt.wantChannels)
			}
		})
	}
}

func (c makeDataReaderCase) options(t *testing.T) dataOptions {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(c.configBody), 0o600); err != nil {
		t.Fatal(err)
	}
	channels := make(stringList, c.channels)
	for i := range channels {
		channels[i] = fmt.Sprintf("chan%02d", i)
	}
	return dataOptions{account: c.account, channels: channels, configPath: path, connectTimeout: time.Second}
}
