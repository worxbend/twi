package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
)

// TestDoctorCacheCheckWithMissingDefaultCacheDir runs doctor against a fresh
// home directory, where the default cache directory does not exist yet.
//
// DATA-030: doctor used to create the directory tree under HOME through a
// write probe, although the package promises a read-only check. It must now
// report the directory as not created yet and leave HOME untouched.
func TestDoctorCacheCheckWithMissingDefaultCacheDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	cfg := config.Default()
	cfg.Path = filepath.Join(t.TempDir(), "missing.toml")

	report := RunWithOptions(context.Background(), cfg, Options{
		Environ:           []string{"TERM=xterm-256color"},
		ReachabilityProbe: func(context.Context) error { return nil },
	})

	check := doctorCheck(t, report, "cache directory")
	if check.Status != StatusOK || !strings.Contains(check.Detail, "not created yet") {
		t.Fatalf("cache check = (%q, %q), want ok and not created yet", check.Status, check.Detail)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("doctor created entries under HOME: %v", entries)
	}
}

func TestCacheCheck(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, path string)
		wantStatus Status
		wantDetail string
		// skipAsRoot marks cases that rely on permission bits root ignores.
		skipAsRoot bool
	}{
		{
			name:       "writable directory",
			setup:      func(t *testing.T, path string) { mkdirFixture(t, path, 0o700) },
			wantStatus: StatusOK,
			wantDetail: "writable",
		},
		{
			name:       "read-only directory",
			setup:      func(t *testing.T, path string) { mkdirFixture(t, path, 0o500) },
			wantStatus: StatusWarn,
			wantDetail: "not writable",
			skipAsRoot: true,
		},
		{
			name: "regular file",
			setup: func(t *testing.T, path string) {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantStatus: StatusWarn,
			wantDetail: "is not a directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.skipAsRoot && os.Geteuid() == 0 {
				t.Skip("root bypasses directory permissions")
			}
			cacheDir := filepath.Join(t.TempDir(), "cache")
			tt.setup(t, cacheDir)
			before := dirSnapshot(t, cacheDir)

			check := cacheCheck(cacheDir)

			if check.Status != tt.wantStatus || !strings.Contains(check.Detail, tt.wantDetail) {
				t.Fatalf("cacheCheck = (%q, %q), want %q containing %q", check.Status, check.Detail, tt.wantStatus, tt.wantDetail)
			}
			if after := dirSnapshot(t, cacheDir); after != before {
				t.Fatalf("cacheCheck changed %s: before %q, after %q", cacheDir, before, after)
			}
		})
	}
}

func mkdirFixture(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Mkdir(path, mode); err != nil {
		t.Fatal(err)
	}
	// Restore write permission so t.TempDir cleanup can remove the tree.
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// dirSnapshot lists the names in path, or describes path when it is not a
// directory, so a test can prove a check wrote nothing there.
func dirSnapshot(t *testing.T, path string) string {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, ",")
}
