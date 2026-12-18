//go:build unix

package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/privatefs"
)

// TestOpenWriterThroughSymlinkedAncestor pins how a store reached through a
// symlinked ancestor directory is judged (DATA-035, T-075): a symlink that
// only the user or root could have placed is followed, as for /home ->
// var/home or a dotfile-managed ~/.local.
func TestOpenWriterThroughSymlinkedAncestor(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	s, err := OpenWriterContext(t.Context(), filepath.Join(link, "sub", "history.sqlite3"))
	if err != nil {
		t.Fatalf("OpenWriterContext through a trusted symlinked ancestor = %v, want nil", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(real, "sub", "history.sqlite3")); err != nil {
		t.Fatalf("store not created in the symlink's target: %v", err)
	}
}

// TestOpenWriterRejectsSymlinkInWritableDirectory pins the other half of the
// DATA-035 rule: a symlink in a group- or other-writable directory could be
// swapped by another user, so it is never followed.
func TestOpenWriterRejectsSymlinkInWritableDirectory(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	shared := filepath.Join(root, "shared")
	for _, dir := range []string{real, shared} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(shared, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}

	_, err := OpenWriterContext(t.Context(), filepath.Join(link, "sub", "history.sqlite3"))
	assertInsecureLocalFailure(t, err, "history directory must not contain symlinks")
	if _, err := os.Lstat(filepath.Join(real, "sub")); !os.IsNotExist(err) {
		t.Fatalf("refused open created the store directory through the symlink: %v", err)
	}
}

// TestPrivateFileMessages pins the messages a user sees for each private-file
// rule the store, its lock and its cursor files enforce (ADR 0013).
func TestPrivateFileMessages(t *testing.T) {
	t.Run("symlinked store file", func(t *testing.T) {
		s := fixture(t)
		link := filepath.Join(privateTempDir(t), "link")
		if err := os.Symlink(s.path, link); err != nil {
			t.Fatal(err)
		}
		_, err := OpenContext(t.Context(), link)
		assertInsecureLocalFailure(t, err, "history path must be a regular file, not a symlink")
	})
	t.Run("group-readable store file", func(t *testing.T) {
		path := writeFileWithMode(t, privateTempDir(t), "chat.db", 0o640)
		_, err := OpenContext(t.Context(), path)
		assertInsecureLocalFailure(t, err, "history file permissions must be private (0600)")
	})
	t.Run("group-readable lock file", func(t *testing.T) {
		dir := privateTempDir(t)
		writeFileWithMode(t, dir, "chat.db.lock", 0o644)
		_, err := OpenWriterContext(t.Context(), filepath.Join(dir, "chat.db"))
		assertInsecureLocalFailure(t, err, "history file permissions must be private (0600)")
	})
	t.Run("group-readable directory", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "open")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		_, err := OpenWriterContext(t.Context(), filepath.Join(dir, "chat.db"))
		assertInsecureLocalFailure(t, err, "history directory permissions must be private (0700)")
	})
	t.Run("symlinked directory", func(t *testing.T) {
		root := t.TempDir()
		real := filepath.Join(root, "real")
		if err := os.Mkdir(real, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "link")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		_, err := OpenWriterContext(t.Context(), filepath.Join(link, "chat.db"))
		assertInsecureLocalFailure(t, err, "history directory must not contain symlinks")
	})
}

func TestCheckpointFileMessages(t *testing.T) {
	t.Run("oversized cursor file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cursor")
		if err := os.WriteFile(path, []byte(strings.Repeat(" ", 64<<10+1)), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := history.ReadCheckpoint(path)
		assertMessage(t, err, "cursor file exceeds 64 KiB")
	})
	t.Run("symlinked cursor file", func(t *testing.T) {
		dir := t.TempDir()
		target := writeFileWithMode(t, dir, "cursor", 0o600)
		link := filepath.Join(dir, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		_, err := history.ReadCheckpoint(link)
		assertInsecureLocalFailure(t, err, "history path must be a regular file, not a symlink")
	})
	t.Run("group-readable cursor file", func(t *testing.T) {
		path := writeFileWithMode(t, t.TempDir(), "cursor", 0o644)
		err := history.WriteCheckpoint(path, history.Checkpoint{SchemaVersion: 1})
		assertInsecureLocalFailure(t, err, "history file permissions must be private (0600)")
	})
	t.Run("unsupported cursor version", func(t *testing.T) {
		path := writeFileWithMode(t, t.TempDir(), "cursor", 0o600)
		if err := os.WriteFile(path, []byte(`{"schema_version":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := history.ReadCheckpoint(path)
		assertMessage(t, err, "unsupported cursor file version")
	})
}

func TestWriteCheckpointLeavesOnlyAPrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cursor")
	want := history.Checkpoint{SchemaVersion: 1, UUID: "store", Position: 7, Fingerprint: "f"}
	for range 2 {
		if err := history.WriteCheckpoint(path, want); err != nil {
			t.Fatal(err)
		}
	}
	got, err := history.ReadCheckpoint(path)
	if err != nil || got != want {
		t.Fatalf("ReadCheckpoint = %+v, %v; want %+v", got, err, want)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cursor file mode = %v, %v; want 0600", info.Mode(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cursor directory holds %d entries (%v), want only the cursor file", len(entries), err)
	}
}

// privateTempDir returns a 0700 directory: t.TempDir applies the umask.
func privateTempDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFileWithMode(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertMessage(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func assertInsecureLocalFailure(t *testing.T, err error, want string) {
	t.Helper()
	assertMessage(t, err, want)
	if !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("errors.Is(%v, privatefs.ErrInsecure) = false, want true", err)
	}
	var local interface{ LocalFailure() bool }
	if !errors.As(err, &local) || !local.LocalFailure() {
		t.Fatalf("error %v (%T) does not report LocalFailure() == true", err, err)
	}
}

func TestAcquireWriterRejectsSymlinkAndInsecureFile(t *testing.T) {
	dir := privateTempDir(t)
	target := writeFileWithMode(t, dir, "target.db", 0o600)
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	s := &Store{path: link}
	t.Cleanup(func() { s.Close() })
	if err := acquireWriter(s, modeWriterExisting); err == nil {
		t.Fatal("acquireWriter followed symlink")
	}
	s.Close()

	wide := writeFileWithMode(t, dir, "wide.db", 0o644)
	s2 := &Store{path: wide}
	t.Cleanup(func() { s2.Close() })
	if err := acquireWriter(s2, modeWriterExisting); err == nil {
		t.Fatal("acquireWriter accepted group/other-readable file")
	}
}

func TestRestrictStoreFilesRefusesSymlinkAndNonRegular(t *testing.T) {
	t.Parallel()
	dir := privateTempDir(t)
	db := writeFileWithMode(t, dir, "chat.db", 0o644)
	target := writeFileWithMode(t, dir, "target.txt", 0o644)
	if err := os.Symlink(target, db+"-wal"); err != nil {
		t.Fatal(err)
	}
	if err := restrictStoreFiles(db); err == nil {
		t.Fatal("restrictStoreFiles followed symlinked -wal file")
	}
	info, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("symlink target mode changed to %#o, want 0644", got)
	}

	dir2 := privateTempDir(t)
	db2 := writeFileWithMode(t, dir2, "chat.db", 0o644)
	if err := os.Mkdir(db2+"-shm", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := restrictStoreFiles(db2); err == nil {
		t.Fatal("restrictStoreFiles accepted directory at -shm path")
	} else {
		assertInsecureLocalFailure(t, err, "history path must be a regular file, not a symlink")
	}
	shmInfo, err := os.Lstat(db2 + "-shm")
	if err != nil {
		t.Fatal(err)
	}
	if got := shmInfo.Mode().Perm(); got != 0o755 {
		t.Fatalf("non-regular -shm mode changed to %#o, want 0755", got)
	}
}
