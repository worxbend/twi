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

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestDoctorDoesNotPrintSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:access-token-private")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=refresh-secret")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	r.buildDoctorReport = func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report {
		validator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
			Result: auth.TokenValidationResult{
				Status: auth.TokenValidationMalformed,
				Detail: "Twitch rejected oauth:access-token-private with Bearer bearer-secret, client_secret=client-secret, refresh_token=refresh-secret, authorization_code=auth-code-secret",
			},
		})
		return doctor.RunWithOptions(ctx, cfg, doctor.Options{
			Environ:         []string{"TERM=xterm-256color", "COLORTERM=truecolor"},
			CacheDir:        t.TempDir(),
			ConfigLoadError: cfgErr,
			TokenValidator:  validator,
			ReachabilityProbe: func(context.Context, string) error {
				return nil
			},
		})
	}

	run := runCLI(t, r, "doctor", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"[warn] config file:", "[ok] oauth token: present", "[warn] token validation:", "[redacted]"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("doctor output missing %q: %s", want, run.stdout)
		}
	}
	for _, secret := range []string{"oauth:access-token-private", "access-token-private", "bearer-secret", "client-secret", "refresh-secret", "auth-code-secret"} {
		if strings.Contains(run.stdout, secret) {
			t.Fatalf("doctor output leaked %q: %s", secret, run.stdout)
		}
	}
}

func TestDoctorDebugLogWritesRedactedCommandEvents(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:doctor-access-secret")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=doctor-refresh-secret")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=doctor-client-secret")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	r.buildDoctorReport = func(context.Context, config.Config, error) doctor.Report {
		return doctor.Report{Checks: []doctor.Check{{
			Name:   "fixture",
			Status: doctor.StatusOK,
			Detail: "ok",
		}}}
	}

	run := runCLI(t, r,
		"doctor",
		"--config", t.TempDir()+"/missing.toml",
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
	for _, want := range []string{`"event":"cli.doctor.start"`, `"event":"cli.doctor.complete"`, `"check_count":1`} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
	assertOutputDoesNotContain(t, output, "oauth:doctor-access-secret", "doctor-access-secret", "doctor-refresh-secret", "doctor-client-secret")
}

func TestDoctorWarnsWhenCredentialFileFallbackUnsupported(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, fmt.Errorf("%w: credential-file fallback is disabled on non-Unix builds; use environment variables or a private flat config file", storage.ErrUnsupportedCredentialFilePlatform)
	}
	r.buildDoctorReport = func(context.Context, config.Config, error) doctor.Report {
		return doctor.Report{}
	}

	run := runCLI(t, r, "doctor", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"[warn] credential store:", "disabled on non-Unix builds", "environment variables", "private flat config file", "using env/config/defaults"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("doctor output missing %q: %s", want, run.stdout)
		}
	}
}

func TestDoctorLoadsStoredCredentialsWithoutPrintingTokens(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "XDG_CONFIG_HOME="+filepath.Join(t.TempDir(), "state=credential-path-secret"))
	writeStoredCredentialFixture(t, r, auth.SavedCredential{
		UserID:       "42",
		Login:        "viewer",
		DisplayName:  "Viewer",
		ClientID:     "client-id",
		AccessToken:  secret.NewSecret("stored-access-token"),
		RefreshToken: secret.NewSecret("stored-refresh-secret"),
		TokenType:    "bearer",
		Scopes:       auth.RequiredChatScopes(),
		UpdatedAt:    time.Now(),
	})

	fake := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{UserID: "42", Login: "viewer"},
			Scopes:   auth.RequiredChatScopes(),
		},
	})

	r.newDoctorTokenValidator = func() auth.TokenValidator {
		return fake
	}
	r.doctorReachabilityProbe = func(context.Context, string) error {
		return nil
	}

	run := runCLI(t, r, "doctor", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"[ok] credential file:", "[ok] twitch username: set", "[ok] oauth token: present", "[ok] token validation:"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, run.stdout)
		}
	}
	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("validator requests = %d, want 1", len(requests))
	}
	if requests[0].Username != "viewer" || requests[0].OAuthToken != "oauth:stored-access-token" || requests[0].RefreshToken != "stored-refresh-secret" || requests[0].ClientID != "client-id" {
		t.Fatalf("validator request = %#v, want stored credentials", requests[0])
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "stored-access-token", "stored-refresh-secret", "credential-path-secret")
}

func TestDoctorEnvCredentialsTakePrecedenceOverStoredCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=env_viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:env-access-token")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=env-refresh-secret")
	setEnv(r, "TWI_TWITCH_CLIENT_ID=env-client-id")
	writeStoredCredentialFixture(t, r, auth.SavedCredential{
		UserID:       "42",
		Login:        "stored_viewer",
		DisplayName:  "StoredViewer",
		ClientID:     "stored-client-id",
		AccessToken:  secret.NewSecret("stored-access-token"),
		RefreshToken: secret.NewSecret("stored-refresh-secret"),
		TokenType:    "bearer",
		Scopes:       auth.RequiredChatScopes(),
		UpdatedAt:    time.Now(),
	})

	fake := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{UserID: "42", Login: "env_viewer"},
			Scopes:   auth.RequiredChatScopes(),
		},
	})

	r.newDoctorTokenValidator = func() auth.TokenValidator {
		return fake
	}
	r.doctorReachabilityProbe = func(context.Context, string) error {
		return nil
	}

	run := runCLI(t, r, "doctor", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("validator requests = %d, want 1", len(requests))
	}
	if requests[0].Username != "env_viewer" || requests[0].OAuthToken != "oauth:env-access-token" || requests[0].RefreshToken != "env-refresh-secret" || requests[0].ClientID != "env-client-id" {
		t.Fatalf("validator request = %#v, want env credentials to win", requests[0])
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr,
		"env-access-token", "env-refresh-secret", "stored-access-token", "stored-refresh-secret")
}

func TestDefaultDoctorReportWiresTokenValidator(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfg := config.Default()
	cfg.Path = t.TempDir() + "/missing.toml"
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:access-token-private"

	fake := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{UserID: "42", Login: "viewer"},
			Scopes:   auth.RequiredChatScopes(),
		},
	})

	r.newDoctorTokenValidator = func() auth.TokenValidator {
		return fake
	}
	r.doctorReachabilityProbe = func(context.Context, string) error {
		return nil
	}

	report := r.buildDoctorReport(context.Background(), cfg, nil)

	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("validator requests = %d, want 1", len(requests))
	}
	if requests[0].Username != "viewer" || requests[0].OAuthToken != "oauth:access-token-private" {
		t.Fatalf("validator request = %#v, want configured credentials", requests[0])
	}
	validation := doctorCheck(t, report, "token validation")
	if validation.Status != doctor.StatusOK {
		t.Fatalf("token validation status = %q, want ok; detail=%q", validation.Status, validation.Detail)
	}
	if strings.Contains(validation.Detail, "oauth:access-token-private") || strings.Contains(validation.Detail, "access-token-private") {
		t.Fatalf("token validation leaked token: %q", validation.Detail)
	}
}

func TestDoctorReportsConfigLoadErrorAndUsesEnvFallback(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret")

	dir := t.TempDir()
	path := dir + "/bad.toml"
	if err := os.WriteFile(path, []byte("not a key value line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r.buildDoctorReport = func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report {
		if cfgErr == nil {
			t.Fatal("doctor report builder received nil config error, want parse error")
		}
		if cfg.Twitch.Username != "viewer" || cfg.Twitch.OAuthToken != "oauth:secret" {
			t.Fatalf("fallback credentials = (%q, %q), want env values", cfg.Twitch.Username, cfg.Twitch.OAuthToken)
		}
		return doctor.RunWithOptions(ctx, cfg, doctor.Options{
			Environ:         []string{"TERM=xterm-256color"},
			CacheDir:        t.TempDir(),
			ConfigLoadError: cfgErr,
			ReachabilityProbe: func(context.Context, string) error {
				return nil
			},
		})
	}

	run := runCLI(t, r, "doctor", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"[warn] config file:", "load failed", "[ok] oauth token: present"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("doctor output missing %q: %s", want, run.stdout)
		}
	}
	if strings.Contains(run.stdout, "oauth:secret") {
		t.Fatalf("doctor output leaked token: %s", run.stdout)
	}
}

// A credential store error can quote configured secrets that carry no
// credential marker. The doctor line redacts them, and a key/value
// credential, while keeping the text that says what failed.
func TestDoctorCredentialStoreErrorRedactsConfiguredSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=doctorstoreclientsecret")
	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, errors.New("credential file unreadable near doctorstoreclientsecret; refresh_token=doctorstorerefresh")
	}
	r.buildDoctorReport = func(context.Context, config.Config, error) doctor.Report { return doctor.Report{} }

	run := runCLI(t, r, "doctor", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	want := "[warn] credential store: credential store load failed: credential file unreadable near [redacted]; refresh_token=[redacted]; using env/config/defaults\n"
	if run.stdout != want {
		t.Fatalf("doctor output = %q, want %q", run.stdout, want)
	}
}

// A missing credential file names the login that would create it, with the
// --account doctor checked.
func TestDoctorMissingCredentialsNameTheAccountLogin(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"":              "not found; run `twi login` after configuring a Twitch app client",
		"--account alt": "not found; run `twi login --account alt` after configuring a Twitch app client",
	} {
		r := newTestRunner(t)
		r.buildDoctorReport = func(context.Context, config.Config, error) doctor.Report { return doctor.Report{} }

		run := runCLI(t, r, append([]string{"doctor", "--config", t.TempDir() + "/missing.toml"}, strings.Fields(args)...)...)

		if run.code != 0 || !strings.HasPrefix(run.stdout, "[warn] credential file: ") || !strings.HasSuffix(run.stdout, want+"\n") {
			t.Fatalf("doctor %s: exit %d, stdout %q; want a credential file warning ending %q", args, run.code, run.stdout, want)
		}
	}
}
