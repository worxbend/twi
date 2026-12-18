package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// goldenExpiry is a fixed token expiry, so the golden report is stable.
var goldenExpiry = time.Date(2026, 7, 2, 12, 30, 0, 0, time.UTC)

// goldenBuild is a fixed build, so the golden report does not depend on
// the toolchain or platform that runs it.
var goldenBuild = Build{Version: "v1.2.3", Revision: "0123abc", GoVersion: "go1.27.5", Platform: "linux/amd64"}

// TestReportCheckOrder pins the order `twi doctor` prints its checks in.
func TestReportCheckOrder(t *testing.T) {
	t.Parallel()
	report := RunWithOptions(t.Context(), config.Default(), Options{
		Environ:           []string{},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	want := []string{
		"build",
		"config file",
		"twitch username",
		"oauth token",
		"refresh token",
		"client id",
		"client secret",
		"channels",
		"token validation",
		"twitch reachability",
		"terminal",
		"terminal color",
		"terminal mouse",
		"cache directory",
		"legacy asset cache",
		"debug log",
		"history store",
		"feature modes",
		"stream status polling",
	}
	got := make([]string, 0, len(report.Checks))
	for _, check := range report.Checks {
		got = append(got, check.Name)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("check order:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// goldenScenario is one doctor run whose output testdata/report.golden pins.
// tokenOnly keeps just the token validation line, for the many token states
// that differ nowhere else.
type goldenScenario struct {
	name      string
	tokenOnly bool
	setup     func(t *testing.T, root string, cfg *config.Config, opts *Options)
}

// TestReportGolden pins the full text of the report, line by line, across
// every check's states, so restructuring the checks cannot change the output.
func TestReportGolden(t *testing.T) {
	if !goldentest.Updating() {
		t.Parallel()
	}
	var out strings.Builder
	for _, scenario := range append(environmentScenarios(), tokenScenarios()...) {
		root := t.TempDir()
		cfg := config.Default()
		cfg.Path = filepath.Join(root, "missing.toml")
		opts := Options{
			Environ:           []string{"TERM=xterm-256color"},
			ThemeNames:        theme.Names(),
			Build:             goldenBuild,
			CacheDir:          filepath.Join(root, "cache"),
			HistoryPath:       filepath.Join(root, "state", "history.sqlite3"),
			ReachabilityProbe: func(context.Context, string) error { return nil },
		}
		scenario.setup(t, root, &cfg, &opts)

		fmt.Fprintf(&out, "## %s\n", scenario.name)
		for _, check := range RunWithOptions(t.Context(), cfg, opts).Checks {
			if scenario.tokenOnly && check.Name != "token validation" {
				continue
			}
			detail := strings.ReplaceAll(check.Detail, root, "$TMP")
			fmt.Fprintf(&out, "%s | %s | %s\n", check.Name, check.Status, detail)
		}
	}
	goldentest.Assert(t, filepath.Join("testdata", "report.golden"), out.String())
}

func environmentScenarios() []goldenScenario {
	return []goldenScenario{
		{name: "no credentials", setup: func(_ *testing.T, _ string, _ *config.Config, opts *Options) {
			opts.Environ = []string{"TERM=dumb"}
			opts.ReachabilityProbe = func(context.Context, string) error { return errors.New("network unavailable") }
		}},
		{name: "full setup", setup: fullSetup},
		{name: "odd environment", setup: func(t *testing.T, root string, cfg *config.Config, opts *Options) {
			mkdirFixture(t, filepath.Join(root, "config.toml"), 0o700)
			cfg.Path = filepath.Join(root, "config.toml")
			cfg.Twitch.ClientID = "client-id"
			cfg.Twitch.RefreshToken = "refresh-secret"
			cfg.Chat.DefaultChannels = []string{"alpha"}
			cfg.UI.ThemeName = "bogus"
			cfg.UI.MessageLayout = "sideways"
			cfg.UI.StreamStatusMode = "off"
			writeFixture(t, filepath.Join(root, "cache"), "not a directory")
			cfg.Debug = config.DebugConfig{Enabled: true, LogPath: filepath.Join(root, "logs", "twi.log")}
			mkdirFixture(t, filepath.Dir(opts.HistoryPath), 0o700)
			mkdirFixture(t, opts.HistoryPath, 0o700)
			opts.Environ = []string{"TERM=xterm"}
			opts.ReachabilityProbe = func(_ context.Context, address string) error {
				if address == "eventsub.wss.twitch.tv:443" {
					return errors.New("tls: handshake failure")
				}
				return nil
			}
		}},
		{name: "direct-color terminal", setup: func(_ *testing.T, _ string, cfg *config.Config, opts *Options) {
			cfg.Twitch.ClientID = "client-id"
			opts.Environ = []string{"TERM=xterm-direct"}
			opts.ConfigLoadError = errors.New("parse error at line 3")
		}},
		{name: "config path unavailable", setup: func(_ *testing.T, _ string, cfg *config.Config, opts *Options) {
			cfg.Path = ""
			opts.Environ = []string{"TERM=screen-truecolor"}
			opts.Build, opts.HistoryPath = Build{}, ""
		}},
		{name: "config loaded with warnings", setup: func(t *testing.T, root string, cfg *config.Config, _ *Options) {
			cfg.Path = filepath.Join(root, "config.toml")
			writeFixture(t, cfg.Path, "")
			cfg.Warnings = []string{"config file is readable by other users", "second warning"}
		}},
	}
}

// fullSetup is a machine with every credential, a readable config file, a
// rich terminal and a leftover asset cache.
func fullSetup(t *testing.T, root string, cfg *config.Config, opts *Options) {
	cfg.Path = filepath.Join(root, "config.toml")
	writeFixture(t, cfg.Path, "")
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-secret"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	cfg.Debug.Enabled = true
	writeFixture(t, filepath.Join(root, "cache", "assets", "emote.png"), "12345")
	writeFixture(t, filepath.Join(root, "cache", "debug.log"), "{}\n")
	writeFixture(t, opts.HistoryPath, "")
	if err := os.Truncate(opts.HistoryPath, 2_500_000); err != nil {
		t.Fatal(err)
	}
	opts.Environ = []string{"TERM=xterm-256color", "COLORTERM=truecolor"}
	opts.TokenValidator = fakeValidator(auth.TokenValidationResult{
		Status:           auth.TokenValidationValid,
		Identity:         auth.TokenIdentity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
		Scopes:           auth.RequiredChatScopes(),
		ExpiresAt:        goldenExpiry,
		RefreshAvailable: true,
	}, nil)
}

func tokenScenarios() []goldenScenario {
	valid := auth.TokenValidationResult{
		Status:    auth.TokenValidationValid,
		Identity:  auth.TokenIdentity{Login: "viewer"},
		Scopes:    auth.RequiredChatScopes(),
		ExpiresAt: goldenExpiry,
	}
	withStatus := func(status auth.TokenValidationStatus) auth.TokenValidationResult {
		result := valid
		result.Status = status
		return result
	}
	scenarios := []goldenScenario{
		tokenScenario("token: validator unavailable", nil, nil),
		tokenScenario("token: validator error", nil, errors.New("HTTP 500 oauth:secret-token")),
		tokenScenario("token: validator canceled", nil, context.Canceled),
		tokenScenario("token: malformed", &auth.TokenValidationResult{Status: auth.TokenValidationMalformed}, nil),
		tokenScenario("token: malformed with detail", &auth.TokenValidationResult{Status: auth.TokenValidationMalformed, Detail: "token is not hex"}, nil),
		tokenScenario("token: expired", &auth.TokenValidationResult{Status: auth.TokenValidationExpired, ExpiresAt: goldenExpiry}, nil),
		tokenScenario("token: expired with refresh", &auth.TokenValidationResult{Status: auth.TokenValidationExpired, RefreshAvailable: true}, nil),
		tokenScenario("token: wrong user", new(withStatus(auth.TokenValidationWrongUser)), nil),
		tokenScenario("token: missing scope listed", &auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil),
		tokenScenario("token: missing scope unlisted", new(withStatus(auth.TokenValidationMissingScope)), nil),
		tokenScenario("token: unknown state", new(withStatus(auth.TokenValidationStatus("mystery"))), nil),
		tokenScenario("token: valid", &valid, nil),
		tokenScenario("token: valid without scopes", &auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{UserID: "42"}}, nil),
		tokenScenario("token: valid display name only", &auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{DisplayName: "Viewer"}, Scopes: auth.RequiredChatScopes()}, nil),
	}
	stale := tokenScenario("token: valid but username stale", &valid, nil)
	stale.setup = withUsername(stale.setup, "old_name")
	wrongUser := tokenScenario("token: wrong user with stale username", new(withStatus(auth.TokenValidationWrongUser)), nil)
	wrongUser.setup = withUsername(wrongUser.setup, "old_name")
	return append(scenarios, stale, wrongUser)
}

// tokenScenario runs the token check with an OAuth token configured and the
// validator answering result or err. A nil result and nil err means no
// validator at all.
func tokenScenario(name string, result *auth.TokenValidationResult, err error) goldenScenario {
	return goldenScenario{name: name, tokenOnly: true, setup: func(_ *testing.T, _ string, cfg *config.Config, opts *Options) {
		cfg.Twitch.OAuthToken = "oauth:secret-token"
		cfg.Twitch.ClientID = "client-id"
		if result == nil && err == nil {
			return
		}
		var answer auth.TokenValidationResult
		if result != nil {
			answer = *result
		}
		opts.TokenValidator = fakeValidator(answer, err)
	}}
}

func withUsername(setup func(*testing.T, string, *config.Config, *Options), username string) func(*testing.T, string, *config.Config, *Options) {
	return func(t *testing.T, root string, cfg *config.Config, opts *Options) {
		setup(t, root, cfg, opts)
		cfg.Twitch.Username = username
	}
}

func fakeValidator(result auth.TokenValidationResult, err error) auth.TokenValidator {
	return twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{Result: result, Err: err})
}

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
