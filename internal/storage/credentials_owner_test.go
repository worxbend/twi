//go:build unix

package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/secret"
)

// T-207 (ADR 0013, target rule for a leaf): a credential file or directory
// that another user owns, root included, is refused before a byte is read.
// Saving replaces such a file with one the user owns, and deleting removes
// it (SEC-006), so neither blocks the fix.

// foreignUID is the nobody user, which owns no test fixture by default.
const foreignUID = 65534

func TestCredentialFileStoreLoadRefusesForeignOwnedFile(t *testing.T) {
	store, path := saveCredentialFileWithMode(t, CredentialFileMode)
	chownToForeignUser(t, path)

	_, ok, err := store.LoadCredentials(context.Background())

	if ok || !errors.Is(err, ErrInsecureCredentialPermissions) || !strings.Contains(err.Error(), chownHint("file", path)) {
		t.Fatalf("LoadCredentials foreign-owned file = ok %v err %v, want ErrInsecureCredentialPermissions containing %q", ok, err, chownHint("file", path))
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:access-secret", "refresh-secret")
}

func TestCredentialFileStoreSaveRefusesForeignOwnedDirectory(t *testing.T) {
	store, path := saveCredentialFileWithMode(t, CredentialFileMode)
	dir := filepath.Dir(path)
	chownToForeignUser(t, dir)
	record := credentialFixture()
	record.AccessToken = secret.NewSecret("oauth:new-access-secret")

	err := store.SaveCredentials(context.Background(), record)

	if !errors.Is(err, ErrInsecureCredentialPermissions) || !strings.Contains(err.Error(), chownHint("directory", dir)) {
		t.Fatalf("SaveCredentials foreign-owned dir = %v, want ErrInsecureCredentialPermissions containing %q", err, chownHint("directory", dir))
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:new-access-secret")
}

// The rename installs a new file the user owns, mode 0600, so the other
// owner loses access to the new tokens: replacing is the safe outcome.
func TestCredentialFileStoreSaveReplacesForeignOwnedFile(t *testing.T) {
	store, path := saveCredentialFileWithMode(t, CredentialFileMode)
	chownToForeignUser(t, path)

	if err := store.SaveCredentials(context.Background(), credentialFixture()); err != nil {
		t.Fatalf("SaveCredentials over a foreign-owned file returned error: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil || !privatefs.Owned(info) || info.Mode().Perm() != CredentialFileMode {
		t.Fatalf("replaced credential file = %v (err %v), want owned by the current user with mode 0600", info, err)
	}
	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || !ok {
		t.Fatalf("LoadCredentials after replace = ok %v err %v, want loaded", ok, err)
	}
}

func TestCredentialFileStoreDeleteRemovesForeignOwnedFile(t *testing.T) {
	store, path := saveCredentialFileWithMode(t, CredentialFileMode)
	chownToForeignUser(t, path)

	if err := store.DeleteCredentials(context.Background()); err != nil {
		t.Fatalf("DeleteCredentials on a foreign-owned file returned error: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential file after delete stat error = %v, want not exist", err)
	}
}

// The listing's decision for one entry, judged without root: the entry's
// info reports another owner.
func TestCheckAccountEntryReportsForeignOwner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := privatefs.OpenDir(credentialPolicy(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	entry := fs.FileInfoToDirEntry(accountInfoOwnedBy{name: "work.json", uid: uint32(os.Geteuid()) + 1})

	err = checkAccountEntry(held, dir, "work", entry)

	path := filepath.Join(dir, "work.json")
	if !errors.Is(err, ErrInsecureCredentialPermissions) || !strings.Contains(err.Error(), chownHint("file", path)) {
		t.Fatalf("checkAccountEntry foreign owner = %v, want ErrInsecureCredentialPermissions containing %q", err, chownHint("file", path))
	}
}

// chownHint is the owner error, with its fix, for a credential file or
// directory at path.
func chownHint(kind, path string) string {
	return fmt.Sprintf("credential %s must belong to the current user; run: sudo chown %d %q", kind, os.Geteuid(), path)
}

// chownToForeignUser gives path to foreignUID. It skips the test unless it
// runs as root, the only user that can chown a fixture away.
func chownToForeignUser(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("only root can create a file owned by another user")
	}
	if err := os.Lchown(path, foreignUID, foreignUID); err != nil {
		t.Fatalf("chown fixture: %v", err)
	}
}

// accountInfoOwnedBy describes a private 0600 account record owned by uid.
type accountInfoOwnedBy struct {
	name string
	uid  uint32
}

func (i accountInfoOwnedBy) Name() string       { return i.name }
func (i accountInfoOwnedBy) Size() int64        { return 0 }
func (i accountInfoOwnedBy) Mode() fs.FileMode  { return CredentialFileMode }
func (i accountInfoOwnedBy) ModTime() time.Time { return time.Time{} }
func (i accountInfoOwnedBy) IsDir() bool        { return false }
func (i accountInfoOwnedBy) Sys() any           { return &syscall.Stat_t{Uid: i.uid} }
