package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

func TestExplicitAccountOverridesDefaultCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := storagetest.NewMemoryCredentialStore()
	if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "named", ClientID: "named-client", AccessToken: secret.NewSecret("named-access"), RefreshToken: secret.NewSecret("named-refresh")}); err != nil {
		t.Fatal(err)
	}
	r.newNamedCredentialStore = func(name string) (credentials.Store, error) {
		if name != "work" {
			t.Fatalf("account=%s", name)
		}
		return store, nil
	}
	r.newCredentialStore = func() (credentials.Store, error) {
		t.Fatal("explicit account fell back to default credentials")
		return nil, nil
	}
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "default", ClientID: "default-client", OAuthToken: "default-access", RefreshToken: "default-refresh", ClientSecret: "secret"}
	status, err := r.applyAccountCredentials(context.Background(), &cfg, "work")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != "named" || cfg.Twitch.ClientID != "named-client" || !strings.Contains(cfg.Twitch.OAuthToken.Reveal(), "named-access") || cfg.Twitch.RefreshToken != "named-refresh" || status.Shadowed {
		t.Fatalf("explicit account did not determine credentials: %s", cfg.RedactedString())
	}
}
func TestMissingExplicitAccountCannotUseEnvironmentToken(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	r.newNamedCredentialStore = func(string) (credentials.Store, error) { return storagetest.NewMemoryCredentialStore(), nil }
	cfg := config.Default()
	cfg.Twitch.OAuthToken = "environment-access"
	if _, err := r.applyAccountCredentials(context.Background(), &cfg, "missing"); err == nil {
		t.Fatal("missing account silently fell back")
	}
}

func TestExplicitAccountCannotIgnoreUnavailableStore(t *testing.T) {
	t.Parallel()
	for _, storeErr := range []error{nil, storage.ErrUnsupportedCredentialFilePlatform} {
		r := newTestRunner(t)
		r.newNamedCredentialStore = func(string) (credentials.Store, error) { return nil, storeErr }
		cfg := config.Default()
		cfg.Twitch.OAuthToken = "environment-access"
		if _, err := r.applyAccountCredentials(context.Background(), &cfg, "work"); err == nil {
			t.Fatal("explicit account ignored unavailable store")
		}
	}
}

// CLI-005: the saved token that an earlier resolution applied to cfg does not
// shadow the record it came from; only a different configured token does.
func TestApplyStoredCredentialsShadowsOnlyADifferentConfiguredToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		configured   string
		resolveFirst bool
		wantShadowed bool
	}{
		{name: "saved token resolved twice", resolveFirst: true},
		{name: "configured token equals the saved one", configured: "saved-access"},
		{name: "configured token differs from the saved one", configured: "oauth:environment-access", wantShadowed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			store := installMemoryCredentialStore(r)
			if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "saved", ClientID: "saved-client", AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh")}); err != nil {
				t.Fatal(err)
			}
			cfg := config.Default()
			cfg.Twitch.OAuthToken = secret.NewSecret(tt.configured)
			if tt.resolveFirst {
				if _, err := r.applyAccountCredentials(context.Background(), &cfg, ""); err != nil {
					t.Fatal(err)
				}
			}

			status, err := r.applyAccountCredentials(context.Background(), &cfg, "")

			if err != nil || status.Shadowed != tt.wantShadowed {
				t.Fatalf("applyAccountCredentials = shadowed %t, %v; want shadowed %t", status.Shadowed, err, tt.wantShadowed)
			}
		})
	}
}

// SEC-025 (T-173): account list prints the valid accounts and warns about a
// stray entry on stderr instead of failing; the exit code stays 0.
func TestAccountListWarnsAboutStrayEntries(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store, err := storage.NewNamedCredentialStore(paths.FromEnviron(r.environ), "work")
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "viewer", AccessToken: secret.NewSecret("named-access")}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(store.Path()), "open.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	result := runCLI(t, r, "account", "list")

	if result.code != int(exitOK) || result.stdout != "work\n" {
		t.Fatalf("account list = %d %q, stderr %q; want 0 \"work\\n\"", result.code, result.stdout, result.stderr)
	}
	if !strings.Contains(result.stderr, `warning: skipped account entry "open.json": `) || strings.Contains(result.stderr, "named-access") {
		t.Fatalf("stderr=%q", result.stderr)
	}
}

// account show prints the saved identity and grants under its published
// keys, never a token.
func TestAccountShowPrintsIdentityWithoutSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store, err := storage.NewNamedCredentialStore(paths.FromEnviron(r.environ), "work")
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	const access, refresh = "marker-access-token", "marker-refresh-token"
	saved := auth.SavedCredential{Login: "viewer", UserID: "42", ClientID: "client-1", AccessToken: secret.NewSecret(access),
		RefreshToken: secret.NewSecret(refresh), Scopes: []auth.Scope{auth.ScopeChatRead, auth.ScopeUserWriteChat}}
	if err := store.SaveCredentials(context.Background(), saved); err != nil {
		t.Fatal(err)
	}

	result := runCLI(t, r, "account", "show", "work")

	want := `{"Name":"work","Login":"viewer","UserID":"42","ClientID":"client-1","Scopes":["chat:read","user:write:chat"]}` + "\n"
	if result.code != int(exitOK) || result.stdout != want {
		t.Fatalf("account show = %d %q, stderr %q; want 0 %q", result.code, result.stdout, result.stderr, want)
	}
	for _, marker := range []string{access, refresh} {
		if strings.Contains(result.stdout+result.stderr, marker) {
			t.Fatalf("account show printed a token: stdout %q stderr %q", result.stdout, result.stderr)
		}
	}
}
