//go:build !unix

package debuglog

import (
	"os"
	"path/filepath"
	"testing"
)

// TestOpenDebugLogFileOtherRejectsExistingSymlinkBeforeReopen asserts the
// limited non-Unix guarantee: without O_NOFOLLOW, an existing symlink is
// refused by inspecting the path before the reopen, and its target is left
// untouched.
func TestOpenDebugLogFileOtherRejectsExistingSymlinkBeforeReopen(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.log")
	if err := os.WriteFile(targetPath, []byte("target\n"), fileMode); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "debug.log")
	if err := os.Symlink(targetPath, logPath); err != nil {
		t.Skipf("cannot create a symlink on this platform: %v", err)
	}

	file, err := OpenFile(logPath, redactPathForTest)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenFile succeeded, want symlink failure")
	}
	if want := "debug log path must not be a symlink: " + logPath; err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	data, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "target\n" {
		t.Fatalf("symlink target changed after rejected open: %q", string(data))
	}
}
