package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestChatDebugLogFlagWritesRedactedMockLog(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:debug-access-secret")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=debug-refresh-secret")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=debug-client-secret")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log",
		"--debug-log-path", logPath,
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile debug log returned error: %v", err)
	}
	output := string(data)
	for _, want := range []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"app.start"`, `"mock":true`} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
	assertOutputDoesNotContain(t, output, "oauth:debug-access-secret", "debug-access-secret", "debug-refresh-secret", "debug-client-secret")
}

func TestDebugLogFlagCanDisableEnvLogging(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_DEBUG_LOG=true")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log=false",
		"--debug-log-path", logPath,
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("debug log stat error = %v, want not exist", err)
	}
}

func TestDebugLogRejectsExistingGroupReadableFile(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(logPath, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log",
		"--debug-log-path", logPath,
	)

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "open debug log") || !strings.Contains(run.stderr, "private user-only") {
		t.Fatalf("stderr missing private-permission failure: %q", run.stderr)
	}
}

type chatDebugLogCase struct {
	name       string
	source     string
	extraArgs  []string
	runErr     error
	wantCode   int
	wantEvents []string
}

func TestHistoryAndServiceChatDebugLogFlagWritesRedactedEvents(t *testing.T) {
	t.Parallel()
	historyPath, _, _ := historyFixture(t, 1)
	cases := []chatDebugLogCase{
		{name: "history complete", source: `"source":"history"`, extraArgs: []string{"--history", historyPath}, wantEvents: []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"cli.chat.complete"`}},
		{name: "history failed", source: `"source":"history"`, extraArgs: []string{"--history", historyPath}, runErr: errors.New("terminal failed oauth:debug-access-secret"), wantCode: 1, wantEvents: []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"cli.chat.failed"`}},
		{name: "service complete", source: `"source":"eventsub"`, extraArgs: []string{"--transport", "eventsub"}, wantEvents: []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"cli.chat.complete"`}},
		{name: "service failed", source: `"source":"eventsub"`, extraArgs: []string{"--transport", "eventsub"}, runErr: errors.New("terminal failed debug-refresh-secret"), wantCode: 1, wantEvents: []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"cli.chat.failed"`}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:debug-access-secret", "TWI_TWITCH_REFRESH_TOKEN=debug-refresh-secret", "TWI_TWITCH_CLIENT_SECRET=debug-client-secret")
			r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
				return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
			}
			r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
				if !opts.DebugLogger.Enabled() {
					return errors.New("debug logger was not wired")
				}
				return tt.runErr
			}
			logPath := filepath.Join(t.TempDir(), "debug.log")
			args := append([]string{"chat", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--channel", "alpha", "--debug-log", "--debug-log-path", logPath}, tt.extraArgs...)
			run := runCLI(t, r, args...)
			if run.code != tt.wantCode {
				t.Fatalf("Run returned %d, want %d; stderr=%q", run.code, tt.wantCode, run.stderr)
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("ReadFile debug log returned error: %v", err)
			}
			output := string(data)
			for _, want := range append(tt.wantEvents, tt.source) {
				if !strings.Contains(output, want) {
					t.Fatalf("debug log missing %q:\n%s", want, output)
				}
			}
			assertOutputDoesNotContain(t, output, "oauth:debug-access-secret", "debug-access-secret", "debug-refresh-secret", "debug-client-secret")
			assertOutputDoesNotContain(t, run.stderr, "oauth:debug-access-secret", "debug-access-secret", "debug-refresh-secret", "debug-client-secret")
		})
	}
}

// EventSub chat and the history sender load saved credentials after the
// debug log opened, and an EventSub reader refresh or an --allow-send
// delivery refresh installs tokens later still. The session learns each, so
// a failure quoting one bare prints it on neither the debug log nor stderr.
func TestServiceAndHistorySendChatRedactLoadedAndRotatedTokens(t *testing.T) {
	t.Parallel()
	const savedAccess, savedRefresh, rotatedAccess = "savedaccessfixture", "savedrefreshfixture", "rotatedaccessfixture"
	const rotatedSender = "rotatedsenderfixture"
	historyPath, _, _ := historyFixture(t, 1)
	for _, tt := range []struct {
		name   string
		args   []string
		leaked []string
	}{
		{name: "eventsub", args: []string{"--transport", "eventsub"}, leaked: []string{savedAccess, savedRefresh, rotatedAccess}},
		{name: "eventsub allow-send", args: []string{"--transport", "eventsub", "--allow-send"}, leaked: []string{savedAccess, savedRefresh, rotatedAccess, rotatedSender}},
		{name: "history allow-send", args: []string{"--history", historyPath, "--allow-send"}, leaked: []string{savedAccess, savedRefresh, rotatedSender}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			installMemoryCredentialStore(r).SetCredentials(auth.SavedCredential{Login: "viewer", ClientID: "client", AccessToken: savedAccess, RefreshToken: savedRefresh})
			r.newReader = func(_ config.Config, _ credentials.Resolution, req ReaderRequest) (*chatservice.Service, error) {
				req.Secrets.AddSecrets(secret.NewSecret(rotatedAccess)) // as the reader's token manager does on a refresh
				return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
			}
			r.openDelivery = func(_ context.Context, _ config.Config, _ credentials.Resolution, settings DeliverySettings) (*producer.Service, error) {
				if settings.Secrets == nil {
					return nil, errors.New("delivery settings carry no secret sink")
				}
				settings.Secrets.AddSecrets(secret.NewSecret(rotatedSender)) // as the delivery's token manager does on a refresh
				var closed int
				return newClosingDelivery(t, &closed), nil
			}
			r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error {
				return errors.New("terminal failed " + strings.Join(tt.leaked, " "))
			}
			logPath := filepath.Join(t.TempDir(), "debug.log")
			args := append([]string{"chat", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--channel", "alpha", "--debug-log", "--debug-log-path", logPath}, tt.args...)

			run := runCLI(t, r, args...)

			if run.code != 1 || !strings.Contains(run.stderr, "terminal failed") {
				t.Fatalf("Run returned %d, stderr %q; want 1 and the redacted TUI failure", run.code, run.stderr)
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("ReadFile debug log returned error: %v", err)
			}
			if !strings.Contains(string(data), `"event":"cli.chat.failed"`) {
				t.Fatal("debug log missing the cli.chat.failed event")
			}
			for _, token := range tt.leaked {
				if strings.Contains(run.stderr, token) {
					t.Errorf("stderr leaked a loaded token: %q", run.stderr)
				}
				if strings.Contains(string(data), token) {
					t.Error("debug log leaked a loaded token")
				}
			}
		})
	}
}
