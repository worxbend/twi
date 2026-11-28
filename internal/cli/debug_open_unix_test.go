//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/worxbend/twi/internal/config"
)

func TestDebugLogOpenUnixPlatformDocumentsNoFollowGuarantee(t *testing.T) {
	if !debugLogOpenUsesNoFollow {
		t.Fatal("Unix debug log opener should advertise no-follow opening")
	}
	if !strings.Contains(debugLogOpenPlatformNote, "O_NOFOLLOW") || !strings.Contains(debugLogOpenPlatformNote, "file descriptor") {
		t.Fatalf("Unix platform note does not document no-follow descriptor validation: %q", debugLogOpenPlatformNote)
	}
}

func TestOpenDebugLoggerUnixCreatesPrivateParentAndFile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "nested", "debug.log")
	cfg := config.Default()
	cfg.Debug.Enabled = true
	cfg.Debug.LogPath = logPath

	logger, closeLog, err := openDebugLogger(cfg)
	if err != nil {
		t.Fatalf("openDebugLogger returned error: %v", err)
	}
	if !logger.Enabled() {
		t.Fatal("debug logger disabled, want enabled")
	}
	closeLog()

	dirInfo, err := os.Stat(filepath.Dir(logPath))
	if err != nil {
		t.Fatalf("stat debug log parent dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != debugLogDirMode {
		t.Fatalf("debug log parent dir mode = %04o, want %04o", got, debugLogDirMode)
	}
	fileInfo, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat debug log file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != debugLogFileMode {
		t.Fatalf("debug log file mode = %04o, want %04o", got, debugLogFileMode)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read debug log file: %v", err)
	}
	if !strings.Contains(string(data), `"event":"cli.debug_log.opened"`) {
		t.Fatalf("debug log missing opened event:\n%s", string(data))
	}
}

func TestOpenDebugLogFileUnixRejectsExistingGroupReadableFileWithRedactedPath(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "debug.log?client_secret=debug-path-secret")
	if err := os.WriteFile(logPath, []byte("existing\n"), debugLogFileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0o644); err != nil {
		t.Fatal(err)
	}

	file, err := openDebugLogFile(logPath)
	if err == nil {
		_ = file.Close()
		t.Fatal("openDebugLogFile succeeded, want private-permission failure")
	}
	if !strings.Contains(err.Error(), "private user-only") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error missing redacted private-permission detail: %v", err)
	}
	if strings.Contains(err.Error(), "debug-path-secret") {
		t.Fatalf("error leaked credential-shaped path: %v", err)
	}
}

func TestOpenDebugLogFileUnixRejectsDirectoryWithRedactedPath(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "debug.log?code=debug-dir-secret")
	if err := os.Mkdir(logPath, debugLogDirMode); err != nil {
		t.Fatal(err)
	}

	file, err := openDebugLogFile(logPath)
	if err == nil {
		_ = file.Close()
		t.Fatal("openDebugLogFile succeeded, want directory failure")
	}
	if !strings.Contains(err.Error(), "debug log path is a directory") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error missing redacted directory detail: %v", err)
	}
	if strings.Contains(err.Error(), "debug-dir-secret") {
		t.Fatalf("error leaked credential-shaped path: %v", err)
	}
}

func TestOpenDebugLogFileUnixRejectsSymlinkWithRedactedPath(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.log")
	if err := os.WriteFile(targetPath, []byte("target\n"), debugLogFileMode); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "debug.log?state=debug-link-secret")
	if err := os.Symlink(targetPath, logPath); err != nil {
		t.Fatal(err)
	}

	file, err := openDebugLogFile(logPath)
	if err == nil {
		_ = file.Close()
		t.Fatal("openDebugLogFile succeeded, want symlink failure")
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

// The tests below pin the debug-log open rules before they move to
// internal/debuglog (T-076): the move must not change any of them.

func TestOpenDebugLogFileUnixPermissionRule(t *testing.T) {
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

			file, err := openDebugLogFile(logPath)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("openDebugLogFile returned error: %v", err)
				}
				_ = file.Close()
				return
			}
			if err == nil {
				_ = file.Close()
				t.Fatal("openDebugLogFile succeeded, want permission failure")
			}
			if want := tt.wantErr + logPath; err.Error() != want {
				t.Fatalf("error = %q, want %q", err, want)
			}
		})
	}
}

func TestOpenDebugLogFileUnixAppendsToExistingPrivateFile(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(logPath, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := openDebugLogFile(logPath)
	if err != nil {
		t.Fatalf("openDebugLogFile returned error: %v", err)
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
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "missing.log")
	logPath := filepath.Join(dir, "debug.log")
	if err := os.Symlink(targetPath, logPath); err != nil {
		t.Fatal(err)
	}

	file, err := openDebugLogFile(logPath)
	if err == nil {
		_ = file.Close()
		t.Fatal("openDebugLogFile succeeded, want symlink failure")
	}
	if want := "debug log path must not be a symlink: " + logPath; err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if _, err := os.Lstat(targetPath); !os.IsNotExist(err) {
		t.Fatalf("symlink target stat error = %v, want not exist", err)
	}
}

func TestOpenDebugLogFileUnixRejectsFIFOWithoutBlocking(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := unix.Mkfifo(logPath, 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		file, err := openDebugLogFile(logPath)
		if err == nil {
			_ = file.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("openDebugLogFile succeeded, want non-regular-file failure")
		}
		if want := "debug log path is not a regular file: " + logPath; err.Error() != want {
			t.Fatalf("error = %q, want %q", err, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("openDebugLogFile blocked on a FIFO")
	}
}

// TestOpenDebugLoggerUnixFollowsSymlinkedParentDirectory pins that only the
// final path component is refused as a symlink; ancestors are not checked.
func TestOpenDebugLoggerUnixFollowsSymlinkedParentDirectory(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Debug.Enabled = true
	cfg.Debug.LogPath = filepath.Join(linkDir, "debug.log")

	_, closeLog, err := openDebugLogger(cfg)
	if err != nil {
		t.Fatalf("openDebugLogger returned error: %v", err)
	}
	closeLog()

	if _, err := os.Lstat(filepath.Join(realDir, "debug.log")); err != nil {
		t.Fatalf("debug log not created through the symlinked parent: %v", err)
	}
}

// TestOpenDebugLoggerUnixLeavesExistingParentModeAlone pins that an existing
// parent directory is neither checked nor chmodded.
func TestOpenDebugLoggerUnixLeavesExistingParentModeAlone(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "logs")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Debug.Enabled = true
	cfg.Debug.LogPath = filepath.Join(parent, "debug.log")

	_, closeLog, err := openDebugLogger(cfg)
	if err != nil {
		t.Fatalf("openDebugLogger returned error: %v", err)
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
