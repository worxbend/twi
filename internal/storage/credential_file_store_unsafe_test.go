package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

func TestCredentialFileStoreRejectsMalformedFilesWithRedactedErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "twi")
	path := filepath.Join(dir, "credentials.json")
	if err := os.MkdirAll(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("mkdir credential dir: %v", err)
	}
	if err := os.Chmod(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("chmod credential dir: %v", err)
	}
	malformed := `{"version":1,"twitch":{"access_token":"oauth:access-secret","refresh_token":"refresh-secret","expires_at":"oauth:timestamp-secret"}}`
	if err := os.WriteFile(path, []byte(malformed), CredentialFileMode); err != nil {
		t.Fatalf("write malformed credential file: %v", err)
	}
	if err := os.Chmod(path, CredentialFileMode); err != nil {
		t.Fatalf("chmod credential file: %v", err)
	}

	store := newCredentialFileStoreForTest(t, path)
	_, _, err := store.LoadCredentials(context.Background())
	if !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("LoadCredentials malformed error = %v, want ErrMalformedCredentialFile", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:access-secret", "access-secret", "refresh-secret", "oauth:timestamp-secret", "timestamp-secret")

	if err := os.WriteFile(path, []byte(`{"version":2,"twitch":{"access_token":"oauth:access-secret"}}`), CredentialFileMode); err != nil {
		t.Fatalf("write unsupported credential file: %v", err)
	}
	_, _, err = store.LoadCredentials(context.Background())
	if !errors.Is(err, ErrUnsupportedCredentialFileFormat) || !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("LoadCredentials unsupported error = %v, want unsupported malformed file", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:access-secret", "access-secret")

	valid, err := MarshalCredentialFile(credentialFixture())
	if err != nil {
		t.Fatalf("marshal credential fixture: %v", err)
	}
	trailing := append(valid, []byte(`{"access_token":"oauth:trailing-secret"}`)...)
	if err := os.WriteFile(path, trailing, CredentialFileMode); err != nil {
		t.Fatalf("write trailing credential file: %v", err)
	}
	_, _, err = store.LoadCredentials(context.Background())
	if !errors.Is(err, ErrMalformedCredentialFile) {
		t.Fatalf("LoadCredentials trailing data error = %v, want ErrMalformedCredentialFile", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:trailing-secret", "trailing-secret")
}

func TestCredentialFileStoreRejectsUnsafePermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "twi")
	path := filepath.Join(dir, "credentials.json")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir credential dir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod credential dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("{}"), CredentialFileMode); err != nil {
		t.Fatalf("write credential file: %v", err)
	}

	store := newCredentialFileStoreForTest(t, path)
	if _, _, err := store.LoadCredentials(context.Background()); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials unsafe dir error = %v, want ErrInsecureCredentialPermissions", err)
	}
	if err := store.SaveCredentials(context.Background(), credentialFixture()); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("SaveCredentials unsafe dir error = %v, want ErrInsecureCredentialPermissions", err)
	}

	if err := os.Chmod(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("restore credential dir mode: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod credential file unsafe: %v", err)
	}
	if _, _, err := store.LoadCredentials(context.Background()); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials unsafe file error = %v, want ErrInsecureCredentialPermissions", err)
	}
	// SaveCredentials now replaces a too-open file: TestCredentialFileStoreSaveReplacesTooOpenFile.
}

func TestCredentialFileStoreRejectsSymlinkWithoutFollowing(t *testing.T) {
	skipIfNotUnix(t, "symlink permission checks are Unix-specific")

	dir := filepath.Join(t.TempDir(), "twi")
	if err := os.MkdirAll(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("mkdir credential dir: %v", err)
	}
	if err := os.Chmod(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("chmod credential dir: %v", err)
	}
	target := filepath.Join(t.TempDir(), "target.json")
	targetRecord := credentialFixture()
	targetRecord.AccessToken = secret.NewSecret("oauth:target-secret")
	targetData, err := MarshalCredentialFile(targetRecord)
	if err != nil {
		t.Fatalf("marshal target credential file: %v", err)
	}
	if err := os.WriteFile(target, targetData, CredentialFileMode); err != nil {
		t.Fatalf("write target credential file: %v", err)
	}
	if err := os.Chmod(target, CredentialFileMode); err != nil {
		t.Fatalf("chmod target credential file: %v", err)
	}

	path := filepath.Join(dir, "credentials.json")
	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("symlink credential path: %v", err)
	}
	store := newCredentialFileStoreForTest(t, path)

	_, _, err = store.LoadCredentials(context.Background())
	if !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials symlink error = %v, want ErrInsecureCredentialPermissions", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:target-secret", "target-secret")

	saveRecord := credentialFixture()
	saveRecord.AccessToken = secret.NewSecret("oauth:new-access-secret")
	err = store.SaveCredentials(context.Background(), saveRecord)
	if !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("SaveCredentials symlink error = %v, want ErrInsecureCredentialPermissions", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:new-access-secret", "new-access-secret", "refresh-secret")

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat credential symlink after save: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("credential path mode = %s, want symlink still in place", info.Mode())
	}
	targetAfter, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target after symlink save attempt: %v", err)
	}
	if string(targetAfter) != string(targetData) {
		t.Fatalf("symlink target changed after save attempt\nbefore=%s\nafter=%s", string(targetData), string(targetAfter))
	}
}

func TestCredentialFileStoreRejectsSymlinkDirectoryWithoutFollowing(t *testing.T) {
	skipIfNotUnix(t, "symlink permission checks are Unix-specific")

	realDir := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(realDir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("mkdir real credential dir: %v", err)
	}
	if err := os.Chmod(realDir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("chmod real credential dir: %v", err)
	}
	realPath := filepath.Join(realDir, "credentials.json")
	targetRecord := credentialFixture()
	targetRecord.AccessToken = secret.NewSecret("oauth:target-secret")
	targetData, err := MarshalCredentialFile(targetRecord)
	if err != nil {
		t.Fatalf("marshal target credential file: %v", err)
	}
	if err := os.WriteFile(realPath, targetData, CredentialFileMode); err != nil {
		t.Fatalf("write real credential file: %v", err)
	}
	if err := os.Chmod(realPath, CredentialFileMode); err != nil {
		t.Fatalf("chmod real credential file: %v", err)
	}

	linkDir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink credential dir: %v", err)
	}
	store := newCredentialFileStoreForTest(t, filepath.Join(linkDir, "credentials.json"))

	_, _, err = store.LoadCredentials(context.Background())
	if !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials symlink dir error = %v, want ErrInsecureCredentialPermissions", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:target-secret", "target-secret")

	saveRecord := credentialFixture()
	saveRecord.AccessToken = secret.NewSecret("oauth:new-access-secret")
	err = store.SaveCredentials(context.Background(), saveRecord)
	if !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("SaveCredentials symlink dir error = %v, want ErrInsecureCredentialPermissions", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:new-access-secret", "new-access-secret", "refresh-secret")

	err = store.DeleteCredentials(context.Background())
	if !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("DeleteCredentials symlink dir error = %v, want ErrInsecureCredentialPermissions", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:target-secret", "target-secret")

	targetAfter, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatalf("read target after symlink dir attempts: %v", err)
	}
	if string(targetAfter) != string(targetData) {
		t.Fatalf("symlink dir target changed after attempts\nbefore=%s\nafter=%s", string(targetData), string(targetAfter))
	}
}
