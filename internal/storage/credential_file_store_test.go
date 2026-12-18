package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

func TestCredentialFileStoreRejectsUnsupportedPlatformPolicy(t *testing.T) {
	plan, err := NewCredentialFilePlan(filepath.Join(t.TempDir(), "credentials.json?state=state-secret&code=callback-secret"))
	if err != nil {
		t.Fatalf("NewCredentialFilePlan returned error: %v", err)
	}

	_, err = newCredentialFileStoreForPlatform(plan, credentialFilePlatform{
		Supported: false,
		Reason:    "credential-file fallback is disabled on this platform because ACL no-follow support is unavailable",
		Action:    "use environment variables or a private flat config file",
	})
	if !errors.Is(err, ErrUnsupportedCredentialFilePlatform) {
		t.Fatalf("NewCredentialFileStore unsupported platform error = %v, want ErrUnsupportedCredentialFilePlatform", err)
	}
	for _, want := range []string{"credential-file fallback is disabled", "environment variables", "private flat config file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("unsupported platform error missing %q: %v", want, err)
		}
	}
	assertCredentialErrorDoesNotLeak(t, err, "state-secret", "callback-secret")
}

func TestCredentialFileStoreSaveLoadAndDeleteUseRestrictiveModes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	record := credentialFixture()

	if err := store.SaveCredentials(context.Background(), record); err != nil {
		t.Fatalf("SaveCredentials returned error: %v", err)
	}

	assertMode(t, filepath.Dir(path), credentialPolicy().MaxDirMode)
	assertMode(t, path, CredentialFileMode)
	if mode := fileMode(t, path).Perm(); mode&0o077 != 0 {
		t.Fatalf("credential file mode = %s, want no group/world bits", mode)
	}

	loaded, ok, err := store.LoadCredentials(context.Background())
	if err != nil {
		t.Fatalf("LoadCredentials returned error: %v", err)
	}
	if !ok {
		t.Fatal("LoadCredentials ok = false, want true")
	}
	if loaded.AccessToken.Reveal() != record.AccessToken.Reveal() {
		t.Fatal("loaded access token did not round-trip")
	}
	if loaded.RefreshToken.Reveal() != record.RefreshToken.Reveal() {
		t.Fatal("loaded refresh token did not round-trip")
	}

	if err := store.DeleteCredentials(context.Background()); err != nil {
		t.Fatalf("DeleteCredentials returned error: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential file after delete stat error = %v, want not exist", err)
	}
}

func TestCredentialFileStoreOverwriteReplacesAtomicallyWithoutTempFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "twi")
	path := filepath.Join(dir, "credentials.json")
	store := newCredentialFileStoreForTest(t, path)

	oldRecord := credentialFixture()
	oldRecord.AccessToken = secret.NewSecret("oauth:old-access-secret")
	oldRecord.RefreshToken = secret.NewSecret("old-refresh-secret")
	if err := store.SaveCredentials(context.Background(), oldRecord); err != nil {
		t.Fatalf("initial SaveCredentials returned error: %v", err)
	}
	oldBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read initial credential file: %v", err)
	}
	if !strings.Contains(string(oldBytes), "oauth:old-access-secret") {
		t.Fatal("initial credential file missing old token fixture")
	}

	newRecord := credentialFixture()
	newRecord.AccessToken = secret.NewSecret("oauth:new-access-secret")
	newRecord.RefreshToken = secret.NewSecret("new-refresh-secret")
	newRecord.UpdatedAt = newRecord.UpdatedAt.Add(time.Minute)
	if err := store.SaveCredentials(context.Background(), newRecord); err != nil {
		t.Fatalf("overwrite SaveCredentials returned error: %v", err)
	}

	gotBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read overwritten credential file: %v", err)
	}
	got := string(gotBytes)
	if strings.Contains(got, "oauth:old-access-secret") || strings.Contains(got, "old-refresh-secret") {
		t.Fatalf("overwritten credential file retained old token: %s", got)
	}
	if !strings.Contains(got, "oauth:new-access-secret") || !strings.Contains(got, "new-refresh-secret") {
		t.Fatalf("overwritten credential file missing new tokens: %s", got)
	}
	assertNoCredentialTemps(t, dir)
	assertMode(t, path, CredentialFileMode)
}

func TestCredentialFileStoreFailedSaveKeepsExistingFile(t *testing.T) {
	skipIfNotUnix(t, "directory mode write-denial check is Unix-specific")
	if os.Geteuid() == 0 {
		t.Skip("root ignores the read-only directory mode")
	}

	dir := filepath.Join(t.TempDir(), "twi")
	path := filepath.Join(dir, "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	oldRecord := credentialFixture()
	if err := store.SaveCredentials(context.Background(), oldRecord); err != nil {
		t.Fatalf("initial SaveCredentials returned error: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read initial credential file: %v", err)
	}

	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod credential dir read-only: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, credentialPolicy().MaxDirMode)
	})

	newRecord := credentialFixture()
	newRecord.AccessToken = secret.NewSecret("oauth:new-access-secret")
	err = store.SaveCredentials(context.Background(), newRecord)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("SaveCredentials with read-only dir error = %v, want fs.ErrPermission", err)
	}
	assertCredentialErrorDoesNotLeak(t, err, "oauth:new-access-secret", "new-access-secret", "refresh-secret")

	if chmodErr := os.Chmod(dir, credentialPolicy().MaxDirMode); chmodErr != nil {
		t.Fatalf("restore credential dir mode: %v", chmodErr)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read credential file after failed save: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("credential file changed after failed save\nbefore=%s\nafter=%s", string(before), string(after))
	}
}

func TestCredentialFileStoreLoadMissingFile(t *testing.T) {
	store := newCredentialFileStoreForTest(t, filepath.Join(t.TempDir(), "missing", "credentials.json"))

	record, ok, err := store.LoadCredentials(context.Background())
	if err != nil {
		t.Fatalf("LoadCredentials returned error: %v", err)
	}
	if ok {
		t.Fatalf("LoadCredentials ok = true with record %#v, want missing", record)
	}

	dir := filepath.Join(t.TempDir(), "twi")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir unsafe empty credential dir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod unsafe empty credential dir: %v", err)
	}
	store = newCredentialFileStoreForTest(t, filepath.Join(dir, "credentials.json"))
	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || ok {
		t.Fatalf("LoadCredentials with missing file in unsafe dir = ok %v err %v, want missing without error", ok, err)
	}
}

func TestCredentialFileStoreSaveCancellationPreservesContextSentinels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	record := credentialFixture()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.SaveCredentials(canceledCtx, record); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveCredentials(canceled) = %v, want context.Canceled", err)
	}

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	if err := store.SaveCredentials(deadlineCtx, record); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SaveCredentials(deadline) = %v, want context.DeadlineExceeded", err)
	}

	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded} {
		err := credentialOperationError("save credential file", path, sentinel, record.Redactor())
		if !errors.Is(err, sentinel) {
			t.Fatalf("credentialOperationError(%v) does not match errors.Is: %v", sentinel, err)
		}
		assertCredentialErrorDoesNotLeak(t, err, record.AccessToken.Reveal(), record.RefreshToken.Reveal())
	}
}

func TestCredentialFileStoreHandlesConcurrentDeletionCleanly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "credentials.json")
	store := newCredentialFileStoreForTest(t, path)
	record := credentialFixture()
	ctx := context.Background()

	for range 25 {
		if err := store.SaveCredentials(ctx, record); err != nil {
			t.Fatalf("SaveCredentials: %v", err)
		}
		var wg sync.WaitGroup
		errCh := make(chan error, 3)
		start := make(chan struct{})
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-start
			if _, _, err := store.LoadCredentials(ctx); err != nil {
				errCh <- err
			}
		}()
		for range 2 {
			go func() {
				defer wg.Done()
				<-start
				if err := store.DeleteCredentials(ctx); err != nil {
					errCh <- err
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent load/delete returned unexpected error: %v", err)
		}
	}
}
