package config

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultCacheDirUsesPlatformCacheDir(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("XDG cache-dir checks are Unix-specific")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)

	got, err := DefaultCacheDir()
	if err != nil {
		t.Fatalf("DefaultCacheDir returned error: %v", err)
	}
	want := filepath.Join(dir, "twi")
	if got != want {
		t.Fatalf("DefaultCacheDir = %q, want %q", got, want)
	}
}
