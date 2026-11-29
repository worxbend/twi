package doctor

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/report.golden from the current output")

// goldenExpiry is a fixed token expiry, so the golden report is stable.
var goldenExpiry = time.Date(2026, 7, 2, 12, 30, 0, 0, time.UTC)

// TestReportCheckOrder pins the order `twi doctor` prints its checks in.
func TestReportCheckOrder(t *testing.T) {
	report := RunWithOptions(context.Background(), config.Default(), Options{
		Environ:           []string{},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context) error { return nil },
	})

	want := []string{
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
	var out strings.Builder
	for _, scenario := range append(environmentScenarios(), tokenScenarios()...) {
		root := t.TempDir()
		cfg := config.Default()
		cfg.Path = filepath.Join(root, "missing.toml")
		opts := Options{
			Environ:           []string{"TERM=xterm-256color"},
			ThemeNames:        theme.Names(),
			CacheDir:          filepath.Join(root, "cache"),
			ReachabilityProbe: func(context.Context) error { return nil },
		}
		scenario.setup(t, root, &cfg, &opts)

		fmt.Fprintf(&out, "## %s\n", scenario.name)
		for _, check := range RunWithOptions(context.Background(), cfg, opts).Checks {
			if scenario.tokenOnly && check.Name != "token validation" {
				continue
			}
			detail := strings.ReplaceAll(check.Detail, root, "$TMP")
			fmt.Fprintf(&out, "%s | %s | %s\n", check.Name, check.Status, detail)
		}
	}
	assertGolden(t, filepath.Join("testdata", "report.golden"), out.String())
}

func assertGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("report differs from %s (run with -update after an intended change)\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

func environmentScenarios() []goldenScenario {
	return []goldenScenario{
		{name: "no credentials", setup: func(_ *testing.T, _ string, _ *config.Config, opts *Options) {
			opts.Environ = []string{"TERM=dumb"}
			opts.ReachabilityProbe = func(context.Context) error { return errors.New("network unavailable") }
		}},
		{name: "full setup", setup: fullSetup},
		{name: "odd environment", setup: func(t *testing.T, root string, cfg *config.Config, opts *Options) {
			mkdirFixture(t, filepath.Join(root, "config.toml"), 0o700)
			cfg.Path = filepath.Join(root, "config.toml")
			cfg.Twitch.ClientID = "client-id"
			cfg.Twitch.RefreshToken = "refresh-secret"
			cfg.DefaultChannels = []string{"alpha"}
			cfg.Features.ThemeName = "bogus"
			cfg.Features.MessageLayout = "sideways"
			cfg.Features.StreamStatusMode = "off"
			writeFixture(t, filepath.Join(root, "cache"), "not a directory")
			opts.Environ = []string{"TERM=xterm"}
			opts.ReachabilityProbe = nil
		}},
		{name: "direct-color terminal", setup: func(_ *testing.T, _ string, cfg *config.Config, opts *Options) {
			cfg.Twitch.ClientID = "client-id"
			opts.Environ = []string{"TERM=xterm-direct"}
			opts.ConfigLoadError = errors.New("parse error at line 3")
		}},
		{name: "config path unavailable", setup: func(_ *testing.T, _ string, cfg *config.Config, opts *Options) {
			cfg.Path = ""
			opts.Environ = []string{"TERM=screen-truecolor"}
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
	cfg.DefaultChannels = []string{"alpha", "beta"}
	writeFixture(t, filepath.Join(root, "cache", "assets", "emote.png"), "12345")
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
		tokenScenario("token: wrong user", ptr(withStatus(auth.TokenValidationWrongUser)), nil),
		tokenScenario("token: missing scope listed", &auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil),
		tokenScenario("token: missing scope unlisted", ptr(withStatus(auth.TokenValidationMissingScope)), nil),
		tokenScenario("token: unknown state", ptr(withStatus(auth.TokenValidationStatus("mystery"))), nil),
		tokenScenario("token: valid", &valid, nil),
		tokenScenario("token: valid without scopes", &auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{UserID: "42"}}, nil),
		tokenScenario("token: valid display name only", &auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{DisplayName: "Viewer"}, Scopes: auth.RequiredChatScopes()}, nil),
	}
	stale := tokenScenario("token: valid but username stale", &valid, nil)
	stale.setup = withUsername(stale.setup, "old_name")
	wrongUser := tokenScenario("token: wrong user with stale username", ptr(withStatus(auth.TokenValidationWrongUser)), nil)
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

func ptr[T any](value T) *T {
	return &value
}
