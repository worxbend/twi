package doctor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/paths"
)

// Build identifies the running binary on the build line.
type Build struct {
	// Version and Revision are what `twi version` prints.
	Version, Revision string
	// GoVersion and Platform are the Go release and GOOS/GOARCH it was
	// built with.
	GoVersion, Platform string
}

// RuntimeBuild is this binary's Build for version and revision.
func RuntimeBuild(version, revision string) Build {
	return Build{Version: version, Revision: revision, GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
}

func buildCheck(b Build) Check {
	const name = "build"
	if b == (Build{}) {
		return okCheck(name, "unknown")
	}
	return okCheck(name, fmt.Sprintf("twi %s (%s), %s %s", b.Version, b.Revision, b.GoVersion, b.Platform))
}

// debugLogCheck reports whether the debug log is on and where it writes.
// The path is chosen as the commands choose it: the configured path, else
// debug.log in the cache directory.
func debugLogCheck(debug config.DebugConfig, cacheDir string, environ []string) Check {
	const name = "debug log"
	path := strings.TrimSpace(debug.LogPath)
	if path == "" {
		dir, err := cacheDirectory(cacheDir, environ)
		if err != nil {
			return warnCheck(name, fmt.Sprintf("path unavailable: %v", err))
		}
		path = filepath.Join(dir, "debug.log")
	}
	if !debug.Enabled {
		return okCheck(name, "disabled (enable with --debug-log or TWI_DEBUG_LOG=true; writes "+path+")")
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return okCheck(name, "enabled; "+path+" (not created yet)")
	case err != nil:
		return warnCheck(name, fmt.Sprintf("enabled; %s could not be read: %v", path, err))
	}
	return okCheck(name, fmt.Sprintf("enabled; %s (%d bytes)", path, info.Size()))
}

// historyStoreCheck points at the default history store and its size from
// a stat alone: it never opens the database, so doctor stays read-only and
// fast. Coverage is `twi history status`'s job.
func historyStoreCheck(path string, environ []string) Check {
	const name = "history store"
	if strings.TrimSpace(path) == "" {
		var err error
		if path, err = paths.FromEnviron(environ).HistoryDB(); err != nil {
			return warnCheck(name, fmt.Sprintf("path unavailable: %v", err))
		}
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return okCheck(name, path+" not created yet; twi record and twi chat --record-history create it")
	case err != nil:
		return warnCheck(name, fmt.Sprintf("%s could not be read: %v", path, err))
	case !info.Mode().IsRegular():
		return warnCheck(name, path+" is not a regular file")
	}
	bytes := info.Size()
	for _, suffix := range []string{"-wal", "-shm"} {
		if sidecar, err := os.Lstat(path + suffix); err == nil && sidecar.Mode().IsRegular() {
			bytes += sidecar.Size()
		}
	}
	return okCheck(name, fmt.Sprintf("%s (%.1f MB); run twi history status for coverage", path, float64(bytes)/1e6))
}
