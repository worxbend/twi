package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

func TestConfigShowRedactsSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	cfgPath := filepath.Join(t.TempDir(), "missing.toml?state=config-path-secret&code=config-code-secret")
	run := runCLI(t, r, "config", "show", "--config", cfgPath)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, secret := range []string{"oauth:secret", "client-secret"} {
		if strings.Contains(run.stdout, secret) {
			t.Fatalf("config output leaked %q: %s", secret, run.stdout)
		}
	}
}

func TestConfigShowLoadsStoredCredentialsAndRedactsTokens(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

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

	run := runCLI(t, r, "config", "show", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{
		`twitch_username = "viewer"`,
		`twitch_oauth_token = "[redacted]"`,
		`twitch_refresh_token = "[redacted]"`,
		`twitch_client_id = "client-id"`,
	} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("config output missing %q:\n%s", want, run.stdout)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "stored-access-token", "stored-refresh-secret", "config-path-secret", "config-code-secret")
}

func TestConfigShowIgnoresUnsupportedCredentialFileFallback(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")

	for _, tc := range []struct {
		name string
		hook func() (credentials.Store, error)
	}{
		{
			name: "constructor error",
			hook: func() (credentials.Store, error) {
				return nil, fmt.Errorf("%w: credential-file fallback is disabled on non-Unix builds; oauth:stored-secret", storage.ErrUnsupportedCredentialFilePlatform)
			},
		},
		{
			name: "load error",
			hook: func() (credentials.Store, error) {
				return failingCredentialStore(fmt.Errorf("%w: credential-file fallback is disabled on non-Unix builds; oauth:stored-secret", storage.ErrUnsupportedCredentialFilePlatform)), nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.newCredentialStore = tc.hook

			run := runCLI(t, r, "config", "show", "--config", t.TempDir()+"/missing.toml")

			if run.code != 0 {
				t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
			}
			if !strings.Contains(run.stdout, `twitch_username = "viewer"`) || !strings.Contains(run.stdout, `twitch_oauth_token = "[redacted]"`) {
				t.Fatalf("config output missing env credentials:\n%s", run.stdout)
			}
			assertOutputDoesNotContain(t, run.stdout+run.stderr, "secret-token", "stored-secret")
		})
	}
}

func TestConfigShowWarnsAndContinuesWhenCredentialStoreFails(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")

	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, errors.New("keyring unavailable")
	}

	run := runCLI(t, r, "config", "show", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, `twitch_username = "viewer"`) {
		t.Fatalf("config output missing env credentials:\n%s", run.stdout)
	}
	if !strings.Contains(run.stderr, "warning") || !strings.Contains(run.stderr, "keyring unavailable") {
		t.Fatalf("stderr = %q, want credential-store warning", run.stderr)
	}
}
