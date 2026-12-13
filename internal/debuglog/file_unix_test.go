//go:build unix

package debuglog

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenDebugLoggerUnixCreatesPrivateParentAndFile(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "nested", "debug.log")

	logger, closeLog, err := Open(logPath, nil, redactPathForTest)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	if !logger.Enabled() {
		t.Fatal("debug logger disabled, want enabled")
	}
	logger.Log(context.Background(), "debuglog.test.opened")
	closeLog()

	dirInfo, err := os.Stat(filepath.Dir(logPath))
	if err != nil {
		t.Fatalf("stat debug log parent dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != dirMode {
		t.Fatalf("debug log parent dir mode = %04o, want %04o", got, dirMode)
	}
	fileInfo, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat debug log file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != fileMode {
		t.Fatalf("debug log file mode = %04o, want %04o", got, fileMode)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read debug log file: %v", err)
	}
	if !strings.Contains(string(data), `"event":"debuglog.test.opened"`) {
		t.Fatalf("debug log missing opened event:\n%s", string(data))
	}
}

func TestOpenDebugLogFileUnixRejectsExistingGroupReadableFileWithRedactedPath(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log?client_secret=debug-path-secret")
	if err := os.WriteFile(logPath, []byte("existing\n"), fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0o644); err != nil {
		t.Fatal(err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want private-permission failure")
	}
	if !strings.Contains(err.Error(), "private user-only") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error missing redacted private-permission detail: %v", err)
	}
	if strings.Contains(err.Error(), "debug-path-secret") {
		t.Fatalf("error leaked credential-shaped path: %v", err)
	}
}

func TestOpenDebugLogFileUnixRejectsDirectoryWithRedactedPath(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log?code=debug-dir-secret")
	if err := os.Mkdir(logPath, dirMode); err != nil {
		t.Fatal(err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want directory failure")
	}
	if !strings.Contains(err.Error(), "debug log path is a directory") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error missing redacted directory detail: %v", err)
	}
	if strings.Contains(err.Error(), "debug-dir-secret") {
		t.Fatalf("error leaked credential-shaped path: %v", err)
	}
}

func TestOpenDebugLogFileUnixRejectsSymlinkWithRedactedPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.log")
	if err := os.WriteFile(targetPath, []byte("target\n"), fileMode); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "debug.log?state=debug-link-secret")
	if err := os.Symlink(targetPath, logPath); err != nil {
		t.Fatal(err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want symlink failure")
	}
	if !strings.Contains(err.Error(), "debug log path must not be a symlink") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error missing redacted symlink detail: %v", err)
	}
	if strings.Contains(err.Error(), "debug-link-secret") {
		t.Fatalf("error leaked credential-shaped path: %v", err)
	}
	data, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read symlink target: %v", err)
	}
	if string(data) != "target\n" {
		t.Fatalf("symlink target changed after rejected open: %q", string(data))
	}
}

// The tests below pinned the debug-log open rules in internal/cli before the
// open moved here (T-076); a change to any of them is a policy change.

func TestOpenDebugLogFileUnixPermissionRule(t *testing.T) {
	t.Parallel()
	const permErr = "allow group/other access; require private user-only permissions: "
	tests := []struct {
		name    string
		mode    os.FileMode
		wantErr string
	}{
		{name: "owner read write", mode: 0o600},
		{name: "owner only with execute", mode: 0o700},
		{name: "group readable", mode: 0o640, wantErr: "debug log file permissions 0640 " + permErr},
		{name: "group writable", mode: 0o620, wantErr: "debug log file permissions 0620 " + permErr},
		{name: "other readable", mode: 0o604, wantErr: "debug log file permissions 0604 " + permErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "debug.log")
			if err := os.WriteFile(logPath, []byte("existing\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(logPath, tt.mode); err != nil {
				t.Fatal(err)
			}

			file, err := OpenFile(logPath, redactPathForTest)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("OpenFile returned error: %v", err)
				}
				_ = file.Close()
				return
			}
			if err == nil {
				_ = file.Close()
				t.Fatal("OpenFile succeeded, want permission failure")
			}
			if want := tt.wantErr + logPath; err.Error() != want {
				t.Fatalf("error = %q, want %q", err, want)
			}
		})
	}
}

func TestOpenDebugLogFileUnixAppendsToExistingPrivateFile(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(logPath, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err != nil {
		t.Fatalf("OpenFile returned error: %v", err)
	}
	if _, err := file.WriteString("appended\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "existing\nappended\n" {
		t.Fatalf("debug log = %q, want existing content followed by the append", string(data))
	}
}

// TestOpenDebugLogFileUnixRejectsDanglingSymlinkWithoutCreatingTarget asserts
// the kernel refusal (ELOOP from O_NOFOLLOW): the exclusive create fails on
// the existing link, and the no-follow reopen must refuse it too.
func TestOpenDebugLogFileUnixRejectsDanglingSymlinkWithoutCreatingTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "missing.log")
	logPath := filepath.Join(dir, "debug.log")
	if err := os.Symlink(targetPath, logPath); err != nil {
		t.Fatal(err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want symlink failure")
	}
	if want := "debug log path must not be a symlink: " + logPath; err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if _, err := os.Lstat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("symlink target stat error = %v, want not exist", err)
	}
}

func TestOpenDebugLogFileUnixRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := unix.Mkfifo(logPath, 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		file, err := OpenFile(logPath, redactPathForTest)
		if err == nil {
			_ = file.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("OpenFile succeeded, want non-regular-file failure")
		}
		if want := "debug log path is not a regular file: " + logPath; err.Error() != want {
			t.Fatalf("error = %q, want %q", err, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OpenFile blocked on a FIFO")
	}
}

// TestOpenDebugLoggerUnixFollowsSymlinkedParentDirectory pins that only the
// final path component is refused as a symlink; ancestors are not checked.
func TestOpenDebugLoggerUnixFollowsSymlinkedParentDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	_, closeLog, err := Open(filepath.Join(linkDir, "debug.log"), nil, redactPathForTest)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	closeLog()

	if _, err := os.Lstat(filepath.Join(realDir, "debug.log")); err != nil {
		t.Fatalf("debug log not created through the symlinked parent: %v", err)
	}
}

// TestOpenDebugLoggerUnixLeavesExistingParentModeAlone pins that an existing
// parent directory is neither checked nor chmodded.
func TestOpenDebugLoggerUnixLeavesExistingParentModeAlone(t *testing.T) {
	t.Parallel()
	parent := filepath.Join(t.TempDir(), "logs")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	_, closeLog, err := Open(filepath.Join(parent, "debug.log"), nil, redactPathForTest)
	if err != nil {
		t.Fatalf("Open returned error: %v", err)
	}
	closeLog()

	info, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("existing parent dir mode = %04o, want it left at 0755", got)
	}
}

type fakeOwnedInfo struct {
	mode fs.FileMode
	uid  uint32
}

func (f fakeOwnedInfo) Name() string       { return "debug.log" }
func (f fakeOwnedInfo) Size() int64        { return 0 }
func (f fakeOwnedInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeOwnedInfo) ModTime() time.Time { return time.Time{} }
func (f fakeOwnedInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeOwnedInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func TestValidateInfoRejectsForeignOwner(t *testing.T) {
	t.Parallel()
	target := logFile{path: "/tmp/debug.log", redact: redactPathForTest}
	foreign := fakeOwnedInfo{mode: 0o600, uid: uint32(os.Geteuid()) + 1}
	err := target.validateInfo(foreign)
	if err == nil || !strings.Contains(err.Error(), "must belong to the current user") {
		t.Fatalf("validateInfo(foreign) = %v, want ownership error", err)
	}
	owned := fakeOwnedInfo{mode: 0o600, uid: uint32(os.Geteuid())}
	if err := target.validateInfo(owned); err != nil {
		t.Fatalf("validateInfo(owned) = %v, want nil", err)
	}
}

func TestOpenFileDefaultsNilRedactPath(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log?access_token=top-secret-token")
	if err := os.WriteFile(logPath, []byte("existing\n"), fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := OpenFile(logPath, nil)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want private-permission failure")
	}
	if strings.Contains(err.Error(), "top-secret-token") {
		t.Fatalf("OpenFile(nil redactPath) leaked secret in error: %v", err)
	}
}
