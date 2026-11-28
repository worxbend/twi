package doctor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/config"
)

// TestDoctorCacheCheckWithMissingDefaultCacheDir runs doctor against a fresh
// home directory, where the default cache directory does not exist yet.
//
// DATA-030: this pins today's behaviour, in which the cache check creates the
// directory tree under HOME even though the package promises a read-only
// check. T-046 flips the assertion.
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

	if check := doctorCheck(t, report, "cache directory"); check.Status != StatusOK {
		t.Fatalf("cache status = %q, want ok; detail=%q", check.Status, check.Detail)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("DATA-030 pin: doctor no longer creates the cache directory under HOME; flip this assertion")
	}
}
