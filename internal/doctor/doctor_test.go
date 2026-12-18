package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestDoctorRunsWithoutCredentialsAndUsesWarnings(t *testing.T) {
	t.Parallel()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:  []string{"TERM=dumb"},
		CacheDir: cacheDir,
		ReachabilityProbe: func(context.Context, string) error {
			return errors.New("network unavailable")
		},
	})

	// twitch username is deliberately absent: the login is derived from the
	// OAuth token, so not configuring one is not a problem to warn about.
	for _, name := range []string{"config file", "oauth token", "token validation", "twitch reachability", "terminal"} {
		check := doctorCheck(t, report, name)
		if check.Status != StatusWarn {
			t.Fatalf("%s status = %q, want warn; detail=%q", name, check.Status, check.Detail)
		}
	}
	if check := doctorCheck(t, report, "cache directory"); check.Status != StatusOK {
		t.Fatalf("cache status = %q, want ok; detail=%q", check.Status, check.Detail)
	}
	if check := doctorCheck(t, report, "legacy asset cache"); check.Status != StatusOK {
		t.Fatalf("cache pruning status = %q, want ok; detail=%q", check.Status, check.Detail)
	}
	if _, err := os.Stat(cacheDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache diagnostics created %s (stat err=%v); doctor must stay read-only", cacheDir, err)
	}
}

func TestDoctorReportsCredentialPresenceAndValidationWithoutSecrets(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-secret"

	validator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:        auth.TokenValidationMissingScope,
			Identity:      auth.TokenIdentity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
			Scopes:        []auth.Scope{auth.ScopeChatRead},
			MissingScopes: []auth.Scope{auth.ScopeChatEdit},
		},
	})

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color", "COLORTERM=truecolor"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
		TokenValidator:    validator,
	})

	for _, name := range []string{"oauth token", "refresh token", "client id"} {
		check := doctorCheck(t, report, name)
		if check.Status != StatusOK || check.Detail != "present" {
			t.Fatalf("%s = (%q, %q), want ok present", name, check.Status, check.Detail)
		}
	}
	// twitch username reports how the login is resolved rather than bare
	// presence, since it is derived from the token and only a fallback.
	if user := doctorCheck(t, report, "twitch username"); user.Status != StatusOK {
		t.Fatalf("twitch username = (%q, %q), want ok", user.Status, user.Detail)
	}
	// The client secret check reports what refresh will send rather than bare
	// presence. See TestDoctorAcceptsSecretlessPublicClientRefresh.
	if secret := doctorCheck(t, report, "client secret"); secret.Status != StatusOK {
		t.Fatalf("client secret = (%q, %q), want ok when a secret is configured", secret.Status, secret.Detail)
	}
	validation := doctorCheck(t, report, "token validation")
	if validation.Status != StatusWarn || !strings.Contains(validation.Detail, "chat:edit") {
		t.Fatalf("token validation = (%q, %q), want missing chat:edit warning", validation.Status, validation.Detail)
	}
	requests := validator.Requests()
	if len(requests) != 1 {
		t.Fatalf("validator requests = %d, want 1", len(requests))
	}
	if requests[0].Username != "viewer" ||
		requests[0].OAuthToken != "oauth:secret-token" ||
		requests[0].RefreshToken != "refresh-secret" ||
		requests[0].ClientID != "client-id" ||
		requests[0].ClientSecret != "client-secret" {
		t.Fatalf("validator request = %#v, want config Twitch credentials", requests[0])
	}
	assertDoctorDoesNotLeak(t, report, "oauth:secret-token", "refresh-secret", "client-secret")
}

func TestDoctorReportsMultipleChannelsAsConfigured(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	check := doctorCheck(t, report, "channels")
	if check.Status != StatusOK || !strings.Contains(check.Detail, "2 configured") {
		t.Fatalf("channels check = (%q, %q), want ok 2 configured", check.Status, check.Detail)
	}
}

type doctorTokenValidationStateCase struct {
	name       string
	result     auth.TokenValidationResult
	wantDetail string
}

var (
	doctorTokenValidationExpiresAt  = time.Date(2026, 7, 2, 12, 30, 0, 0, time.UTC)
	doctorTokenValidationStateCases = []doctorTokenValidationStateCase{
		{name: "malformed", result: auth.TokenValidationResult{Status: auth.TokenValidationMalformed}, wantDetail: "malformed"},
		{
			name: "expired with refresh",
			result: auth.TokenValidationResult{
				Status:           auth.TokenValidationExpired,
				RefreshAvailable: true,
				ExpiresAt:        doctorTokenValidationExpiresAt,
			},
			wantDetail: "refresh credentials are available",
		},
		{
			name: "wrong user",
			result: auth.TokenValidationResult{
				Status:    auth.TokenValidationWrongUser,
				Identity:  auth.TokenIdentity{UserID: "42", Login: "other_viewer"},
				Scopes:    auth.RequiredChatScopes(),
				ExpiresAt: doctorTokenValidationExpiresAt,
			},
			wantDetail: "other_viewer",
		},
		{
			name: "valid but username is stale",
			result: auth.TokenValidationResult{
				Status:    auth.TokenValidationValid,
				Identity:  auth.TokenIdentity{Login: "other_viewer"},
				Scopes:    auth.RequiredChatScopes(),
				ExpiresAt: doctorTokenValidationExpiresAt,
			},
			// The token owns the identity, so a disagreeing twitch_username is
			// reported as stale config rather than as a token problem.
			wantDetail: "is stale; the token belongs to \"other_viewer\"",
		},
		{
			name: "valid",
			result: auth.TokenValidationResult{
				Status:           auth.TokenValidationValid,
				Identity:         auth.TokenIdentity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
				Scopes:           auth.RequiredChatScopes(),
				ExpiresAt:        doctorTokenValidationExpiresAt,
				RefreshAvailable: true,
			},
			wantDetail: "required scopes present: chat:read, chat:edit",
		},
	}
)

func TestDoctorReportsTokenValidationStates(t *testing.T) {
	t.Parallel()
	for _, tt := range doctorTokenValidationStateCases {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
			cfg.Twitch.Username = "viewer"
			cfg.Twitch.OAuthToken = "oauth:secret-token"

			report := RunWithOptions(t.Context(), cfg, Options{
				Environ:           []string{"TERM=xterm-256color"},
				CacheDir:          filepath.Join(t.TempDir(), "cache"),
				ReachabilityProbe: func(context.Context, string) error { return nil },
				TokenValidator: twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
					Result: tt.result,
				}),
			})

			validation := doctorCheck(t, report, "token validation")
			if !strings.Contains(validation.Detail, tt.wantDetail) {
				t.Fatalf("token validation detail = %q, want it to contain %q", validation.Detail, tt.wantDetail)
			}
		})
	}
}

func TestDoctorReportsTokenValidationContext(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-secret"
	expiresAt := time.Date(2026, 7, 2, 12, 30, 0, 0, time.UTC)

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
		TokenValidator: twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
			Result: auth.TokenValidationResult{
				Status:           auth.TokenValidationMissingScope,
				Identity:         auth.TokenIdentity{UserID: "42", Login: "viewer"},
				Scopes:           []auth.Scope{auth.ScopeChatRead},
				MissingScopes:    []auth.Scope{auth.ScopeChatEdit},
				ExpiresAt:        expiresAt,
				RefreshAvailable: true,
			},
		}),
	})

	detail := doctorCheck(t, report, "token validation").Detail
	for _, want := range []string{
		"missing required scopes: chat:edit",
		"identity viewer (id 42)",
		"granted scopes: chat:read",
		"expires at 2026-07-02T12:30:00Z",
		"refresh credentials are available",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("token validation detail = %q, want it to contain %q", detail, want)
		}
	}
	assertDoctorDoesNotLeak(t, report, "oauth:secret-token", "secret-token", "refresh-secret", "client-secret")
}

func TestDoctorRedactsValidatorErrors(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientSecret = "client-secret"

	validator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Err: errors.New("Bearer bearer-secret rejected with client-secret and authorization_code=auth-code-secret"),
	})

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:  []string{"TERM=xterm-256color"},
		CacheDir: filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error {
			return nil
		},
		TokenValidator: validator,
	})

	validation := doctorCheck(t, report, "token validation")
	if validation.Status != StatusWarn {
		t.Fatalf("token validation status = %q, want warn", validation.Status)
	}
	if !strings.Contains(validation.Detail, "[redacted]") {
		t.Fatalf("token validation detail = %q, want redaction marker", validation.Detail)
	}
	assertDoctorDoesNotLeak(t, report, "oauth:secret-token", "refresh-secret", "client-secret")
	assertDoctorDoesNotLeak(t, report, "secret-token", "bearer-secret", "auth-code-secret")
}

// TestDoctorStripsControlsBeforeRedacting pins T-183: a validator error is
// remote text. Controls go before redaction, so an escape byte inside a
// configured secret cannot hide it from the redactor and then vanish.
func TestDoctorStripsControlsBeforeRedacting(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.ClientSecret = "client-secret"

	validator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Err: errors.New("\x1b]0;pwned\x07 rejected client-\x1bsecret"),
	})
	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
		TokenValidator:    validator,
	})

	validation := doctorCheck(t, report, "token validation")
	if strings.ContainsAny(validation.Detail, "\x1b\x07") {
		t.Fatalf("token validation detail = %q, want terminal controls removed", validation.Detail)
	}
	assertDoctorDoesNotLeak(t, report, "client-secret", "secret-token")
}

func TestDoctorContinuesWhenValidationCanceled(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	report := RunWithOptions(ctx, cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
		TokenValidator: twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
			Result: auth.TokenValidationResult{Status: auth.TokenValidationValid},
		}),
	})

	validation := doctorCheck(t, report, "token validation")
	if validation.Status != StatusWarn || !strings.Contains(validation.Detail, "canceled") {
		t.Fatalf("token validation = (%q, %q), want canceled warning", validation.Status, validation.Detail)
	}
	if check := doctorCheck(t, report, "cache directory"); check.Status != StatusOK {
		t.Fatalf("cache status = %q, want ok; detail=%q", check.Status, check.Detail)
	}
}

// TestDoctorReportsLeftoverAssetCache covers the upgrade case: an
// installation that ran a version with the image renderer can still be holding
// a cache directory that nothing will ever read again.
func TestDoctorReportsLeftoverAssetCache(t *testing.T) {
	t.Parallel()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	assetDir := filepath.Join(cacheDir, "assets", "avatar")
	if err := os.MkdirAll(assetDir, 0o700); err != nil {
		t.Fatalf("MkdirAll fixture returned error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, "leftover.png"), []byte("stale bytes"), 0o600); err != nil {
		t.Fatalf("WriteFile fixture returned error: %v", err)
	}

	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          cacheDir,
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	check := doctorCheck(t, report, "legacy asset cache")
	if check.Status != StatusWarn {
		t.Fatalf("legacy asset cache status = %q, want warn; detail=%q", check.Status, check.Detail)
	}
	for _, want := range []string{"1 file(s)", "can be deleted"} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("legacy asset cache detail = %q, want it to contain %q", check.Detail, want)
		}
	}

	// The check reports; it must not delete. `twi doctor` is diagnostic, and
	// removing a user's files as a side effect of asking for a report would be
	// a surprise.
	if _, err := os.Stat(filepath.Join(assetDir, "leftover.png")); err != nil {
		t.Errorf("doctor deleted the leftover cache: %v", err)
	}
}

// TestDoctorReportsNoLeftoverAssetCacheWhenAbsent is the ordinary case for
// anyone who never ran a version with the image renderer.
func TestDoctorReportsNoLeftoverAssetCacheWhenAbsent(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	if check := doctorCheck(t, report, "legacy asset cache"); check.Status != StatusOK {
		t.Fatalf("legacy asset cache status = %q, want ok; detail=%q", check.Status, check.Detail)
	}
}

// TestDoctorLeftoverAssetCachePathDoesNotLeakSecrets keeps the credential
// redaction that the previous pruning check was covered for: the cache path is
// user-supplied and can contain anything.
func TestDoctorLeftoverAssetCachePathDoesNotLeakSecrets(t *testing.T) {
	t.Parallel()
	cacheDir := filepath.Join(t.TempDir(), "access_token=secret-token")
	if err := os.MkdirAll(filepath.Join(cacheDir, "assets"), 0o700); err != nil {
		t.Fatalf("MkdirAll fixture returned error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "assets", "x.bin"), []byte("stale"), 0o600); err != nil {
		t.Fatalf("WriteFile fixture returned error: %v", err)
	}

	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          cacheDir,
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})
	assertDoctorDoesNotLeak(t, report, "access_token=secret-token", "secret-token")
}

func TestDoctorWarnsOnUnknownThemeAndStreamStatusModes(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.UI.ThemeName = "not-a-theme"
	cfg.UI.StreamStatusMode = "sometimes"
	cfg.UI.EmoteAutocompleteMode = "sometimes"

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color", "COLORTERM=truecolor"},
		ThemeNames:        theme.Names(),
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	check := doctorCheck(t, report, "feature modes")
	if check.Status != StatusWarn {
		t.Fatalf("feature modes status = %q, want warn; detail=%q", check.Status, check.Detail)
	}
	for _, want := range []string{"theme=not-a-theme", "stream_status=sometimes", "emote_autocomplete=sometimes"} {
		if !strings.Contains(check.Detail, want) {
			t.Fatalf("feature modes detail = %q, want %q", check.Detail, want)
		}
	}
}

func TestDoctorStreamStatusCheckStates(t *testing.T) {
	t.Parallel()
	cacheDir := filepath.Join(t.TempDir(), "cache")
	opts := Options{
		CacheDir:          cacheDir,
		ReachabilityProbe: func(context.Context, string) error { return nil },
	}

	off := config.Default()
	off.UI.StreamStatusMode = "off"
	report := RunWithOptions(t.Context(), off, opts)
	if check := doctorCheck(t, report, "stream status polling"); check.Status != StatusWarn {
		t.Fatalf("stream status check with mode off = %q, want warn; detail=%q", check.Status, check.Detail)
	}

	missingCreds := config.Default()
	report = RunWithOptions(t.Context(), missingCreds, opts)
	check := doctorCheck(t, report, "stream status polling")
	if check.Status != StatusWarn {
		t.Fatalf("stream status check without credentials = %q, want warn; detail=%q", check.Status, check.Detail)
	}
	if !strings.Contains(check.Detail, "twitch_client_id") || !strings.Contains(check.Detail, "twitch_oauth_token") {
		t.Fatalf("stream status detail = %q, want missing client id and oauth token", check.Detail)
	}

	ready := config.Default()
	ready.Twitch.ClientID = "client-id"
	ready.Twitch.OAuthToken = "oauth:token"
	report = RunWithOptions(t.Context(), ready, opts)
	if check := doctorCheck(t, report, "stream status polling"); check.Status != StatusOK {
		t.Fatalf("stream status check with credentials = %q, want ok; detail=%q", check.Status, check.Detail)
	}
}

func doctorCheck(t *testing.T, report Report, name string) Check {
	t.Helper()
	for _, check := range report.Checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("doctor report missing check %q: %#v", name, report.Checks)
	return Check{}
}

func assertDoctorDoesNotLeak(t *testing.T, report Report, secrets ...string) {
	t.Helper()
	for _, check := range report.Checks {
		for _, secret := range secrets {
			if strings.Contains(check.Detail, secret) {
				t.Fatalf("%s leaked %q in detail %q", check.Name, secret, check.Detail)
			}
		}
	}
}

func TestDoctorWarnsOnUnknownLayoutAndBadgeModes(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.UI.MessageLayout = "sideways"
	cfg.UI.BadgeMode = "sparkles"

	check := featureModesCheck(cfg, theme.Names())
	if check.Status != StatusWarn {
		t.Fatalf("feature modes status = %v, want a warning for unknown modes", check.Status)
	}
	for _, want := range []string{"message_layout=sideways", "badge_mode=sparkles"} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("detail = %q, want it to name %q", check.Detail, want)
		}
	}
}

func TestDoctorAcceptsEveryValidLayoutAndBadgeMode(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{"inline", "grouped", "compact"} {
		for _, badges := range []string{"glyph", "text", "off"} {
			cfg := config.Default()
			cfg.UI.MessageLayout = display.LayoutMode(layout)
			cfg.UI.BadgeMode = display.BadgeMode(badges)
			if check := featureModesCheck(cfg, theme.Names()); check.Status != StatusOK {
				t.Errorf("layout=%s badges=%s reported %v: %s", layout, badges, check.Status, check.Detail)
			}
		}
	}
}

// TestDoctorAcceptsSecretlessPublicClientRefresh covers the setup twi's own
// documented happy path produces: `twi login` saves a refresh token and client
// ID but never a client secret. Twitch lets a public client refresh without a
// secret, so doctor no longer warns that the token cannot be redeemed; it
// names the secret only as what a confidential application also needs.
func TestDoctorAcceptsSecretlessPublicClientRefresh(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = ""

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	check := doctorCheck(t, report, "client secret")
	if check.Status != StatusOK {
		t.Fatalf("client secret = (%q, %q), want ok", check.Status, check.Detail)
	}
	for _, want := range []string{"public client", "confidential", "TWI_TWITCH_CLIENT_SECRET"} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("client secret detail = %q, want it to mention %q", check.Detail, want)
		}
	}
	for _, unwanted := range []string{"cannot be redeemed", "disconnect"} {
		if strings.Contains(check.Detail, unwanted) {
			t.Errorf("client secret detail = %q, want no %q", check.Detail, unwanted)
		}
	}
}

// TestDoctorNamesMissingRefreshCredential keeps the warning actionable: the
// two inputs come from different places, so "unavailable" alone does not tell
// anyone what to go and fix. The client secret is not one of them.
func TestDoctorNamesMissingRefreshCredential(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:secret-token"
	cfg.Twitch.RefreshToken = "refresh-secret"

	validator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:           auth.TokenValidationExpired,
			RefreshAvailable: false,
		},
	})

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
		TokenValidator:    validator,
	})

	check := doctorCheck(t, report, "token validation")
	if !strings.Contains(check.Detail, "missing client id") || strings.Contains(check.Detail, "client secret") {
		t.Fatalf("token validation detail = %q, want it to name only the missing client id", check.Detail)
	}
}

// TestDoctorClientSecretStaysSoftWithoutRefreshToken keeps the warning
// proportionate: with no refresh token there is nothing to redeem, so the
// missing secret only costs the optional client-credentials flow.
func TestDoctorClientSecretStaysSoftWithoutRefreshToken(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")

	report := RunWithOptions(t.Context(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		CacheDir:          filepath.Join(t.TempDir(), "cache"),
		ReachabilityProbe: func(context.Context, string) error { return nil },
	})

	check := doctorCheck(t, report, "client secret")
	if strings.Contains(check.Detail, "disconnect") {
		t.Fatalf("client secret detail = %q, want no disconnection warning without a refresh token", check.Detail)
	}
}
