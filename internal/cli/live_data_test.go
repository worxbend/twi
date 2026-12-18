package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/twitch"
)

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

// makeDataReaderCase drives makeDataReader up to the point it hands the
// request to Dependencies.NewReader; bootstrap's reader tests cover what
// that builds.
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
			r.newCredentialStore = func() (credentials.Store, error) { return nil, nil }
			var built ReaderRequest
			r.newReader = func(_ config.Config, _ credentials.Resolution, req ReaderRequest) (*chatservice.Service, error) {
				built = req
				return &chatservice.Service{}, nil
			}

			service, err := r.makeDataReader(context.Background(), readerRequest(tt.options(t), tt.transport, false))

			if tt.wantCode != 0 {
				if service != nil || err == nil || !strings.Contains(err.Error(), tt.wantErr) || classifyDataError(err) != tt.wantCode {
					t.Fatalf("makeDataReader = %v, %v (code %d); want error containing %q with code %d", service, err, classifyDataError(err), tt.wantErr, tt.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("makeDataReader error = %v", err)
			}
			if got := len(built.Channels); got != tt.wantChannels || built.Transport != tt.transport {
				t.Fatalf("reader built for %d %s channels, want %d %s", got, built.Transport, tt.wantChannels, tt.transport)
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
	channels := make(parse.StringList, c.channels)
	for i := range channels {
		channels[i] = fmt.Sprintf("chan%02d", i)
	}
	return dataOptions{Account: c.account, Channels: channels, ConfigPath: path, ConnectTimeout: time.Second}
}
