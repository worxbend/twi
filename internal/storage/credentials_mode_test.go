package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

// SEC-006: the more exposed a credential file is, the more it needs to be
// deleted or replaced, so a too-open regular file must not block either.
func TestCredentialFileStoreDeleteRemovesTooOpenFile(t *testing.T) {
	skipIfNotUnix(t, "credential file modes are Unix-specific")
	store, path := saveCredentialFileWithMode(t, 0o644)

	if err := store.DeleteCredentials(context.Background()); err != nil {
		t.Fatalf("DeleteCredentials on a 0644 file returned error: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential file after delete stat error = %v, want not exist", err)
	}
}

func TestCredentialFileStoreSaveReplacesTooOpenFile(t *testing.T) {
	skipIfNotUnix(t, "credential file modes are Unix-specific")
	store, path := saveCredentialFileWithMode(t, 0o644)
	record := credentialFixture()
	record.AccessToken = secret.NewSecret("oauth:new-access-secret")

	if err := store.SaveCredentials(context.Background(), record); err != nil {
		t.Fatalf("SaveCredentials over a 0644 file returned error: %v", err)
	}
	assertMode(t, path, CredentialFileMode)
	loaded, ok, err := store.LoadCredentials(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadCredentials after replace = ok %v err %v, want the new record", ok, err)
	}
	if loaded.AccessToken.Reveal() != "oauth:new-access-secret" {
		t.Fatal("replaced credential file did not hold the new access token")
	}
}

// Modes stricter than 0600/0700 expose nothing, so they must still load.
func TestCredentialFileStoreLoadsStricterModes(t *testing.T) {
	skipIfNotUnix(t, "credential file modes are Unix-specific")
	store, path := saveCredentialFileWithMode(t, 0o400)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod credential dir 0500: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, credentialPolicy().MaxDirMode) })

	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || !ok {
		t.Fatalf("LoadCredentials with 0400 file in 0500 dir = ok %v err %v, want loaded", ok, err)
	}
}

// SEC-025 step 1: a mode error names the path and the chmod that fixes it.
func TestCredentialModeErrorsNameTheChmodFix(t *testing.T) {
	skipIfNotUnix(t, "credential file modes are Unix-specific")
	store, path := saveCredentialFileWithMode(t, 0o644)

	_, _, err := store.LoadCredentials(context.Background())
	wantFile := fmt.Sprintf("file mode -rw-r--r--; run: chmod 600 %q", path)
	if !errors.Is(err, ErrInsecureCredentialPermissions) || !strings.Contains(err.Error(), wantFile) {
		t.Fatalf("LoadCredentials 0644 file error = %v, want ErrInsecureCredentialPermissions containing %q", err, wantFile)
	}

	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod credential dir 0755: %v", err)
	}
	err = store.SaveCredentials(context.Background(), credentialFixture())
	wantDir := fmt.Sprintf("directory mode -rwxr-xr-x; run: chmod 700 %q", dir)
	if !errors.Is(err, ErrInsecureCredentialPermissions) || !strings.Contains(err.Error(), wantDir) {
		t.Fatalf("SaveCredentials 0755 dir error = %v, want ErrInsecureCredentialPermissions containing %q", err, wantDir)
	}
}

func TestCredentialModeErrorsRedactSecretsInPaths(t *testing.T) {
	skipIfNotUnix(t, "credential file modes are Unix-specific")
	dir := filepath.Join(t.TempDir(), "twi", "access_token=oauth:path-secret")
	path := filepath.Join(dir, "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	if err := store.SaveCredentials(context.Background(), credentialFixture()); err != nil {
		t.Fatalf("SaveCredentials fixture returned error: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod credential file 0644: %v", err)
	}

	_, _, err := store.LoadCredentials(context.Background())
	if !strings.Contains(fmt.Sprint(err), "run: chmod 600") {
		t.Fatalf("LoadCredentials error = %v, want a chmod 600 hint", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:path-secret", "path-secret")
}

// saveCredentialFileWithMode saves a valid record, then sets the file mode,
// so each test starts from a real credential file with the chosen mode.
func saveCredentialFileWithMode(t *testing.T, mode fs.FileMode) (*CredentialFileStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "twi", "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	if err := store.SaveCredentials(context.Background(), credentialFixture()); err != nil {
		t.Fatalf("SaveCredentials fixture returned error: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod credential file %#o: %v", mode, err)
	}
	return store, path
}
