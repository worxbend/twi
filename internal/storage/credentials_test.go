package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

func skipIfNotUnix(t *testing.T, reason string) {
	t.Helper()

	switch runtime.GOOS {
	case "aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos", "ios", "linux", "netbsd", "openbsd", "solaris":
		return
	default:
		t.Skip(reason)
	}
}

func credentialFixture() auth.SavedCredential {
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	return auth.SavedCredential{
		UserID:       "42",
		Login:        "viewer",
		DisplayName:  "Viewer",
		ClientID:     "client-id",
		AccessToken:  secret.NewSecret("oauth:access-secret"),
		RefreshToken: secret.NewSecret("refresh-secret"),
		TokenType:    "bearer",
		Scopes:       []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		ExpiresAt:    now.Add(time.Hour),
		UpdatedAt:    now,
	}
}

func newCredentialFileStoreForTest(t *testing.T, path string) *CredentialFileStore {
	t.Helper()
	plan, err := NewCredentialFilePlan(path)
	if err != nil {
		t.Fatalf("NewCredentialFilePlan returned error: %v", err)
	}
	store, err := NewCredentialFileStore(plan)
	if errors.Is(err, ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatalf("NewCredentialFileStore returned error: %v", err)
	}
	return store
}

func assertMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	if got := fileMode(t, path).Perm(); got != want {
		t.Fatalf("%s mode = %s, want %s", path, got, want)
	}
}

func fileMode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	return info.Mode()
}

func assertNoCredentialTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read credential dir: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("credential temp file remained after save: %s", entry.Name())
		}
	}
}

func assertCredentialErrorDoesNotLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("error is nil")
	}
	text := fmt.Sprintf("%v", err)
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("credential error leaked %q: %s", secret, text)
		}
	}
}

func TestErrUnsupportedCredentialFilePlatformMatchesAuthSentinel(t *testing.T) {
	t.Parallel()
	if got := ErrUnsupportedCredentialFilePlatform.Error(); got != "unsupported credential file platform" {
		t.Fatalf("ErrUnsupportedCredentialFilePlatform.Error() = %q, want %q", got, "unsupported credential file platform")
	}
	if !errors.Is(ErrUnsupportedCredentialFilePlatform, auth.ErrUnsupportedCredentialPlatform) {
		t.Fatalf("storage sentinel does not match auth.ErrUnsupportedCredentialPlatform")
	}
	// The storage sentinel aliases the auth one, so errors from either layer
	// match both; identity also covers the reverse errors.Is direction.
	if ErrUnsupportedCredentialFilePlatform != auth.ErrUnsupportedCredentialPlatform {
		t.Fatalf("storage.ErrUnsupportedCredentialFilePlatform is not the auth.ErrUnsupportedCredentialPlatform value")
	}
}
