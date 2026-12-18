package doctor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/worxbend/twi/internal/paths"
)

// cacheCheck reports whether twi can write to its cache directory without
// writing anything there itself.
//
// A missing directory is not a problem: twi creates it the first time it needs
// it (today, for the default debug log). Doctor used to create it here, through
// a write probe, which broke the package's read-only promise and left a
// directory behind on machines that would never use it.
func cacheCheck(cacheDir string, environ []string) Check {
	const name = "cache directory"
	if strings.TrimSpace(cacheDir) == "" {
		defaultDir, err := paths.FromEnviron(environ).CacheDir()
		if err != nil {
			return warnCheck(name, fmt.Sprintf("path unavailable: %v", err))
		}
		cacheDir = defaultDir
	}
	info, err := os.Stat(cacheDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return okCheck(name, cacheDir+" not created yet; twi creates it when first needed")
	case err != nil:
		return warnCheck(name, fmt.Sprintf("%s could not be read: %v", cacheDir, err))
	case !info.IsDir():
		return warnCheck(name, cacheDir+" is not a directory")
	}
	if err := checkDirWritable(cacheDir); err != nil {
		return warnCheck(name, fmt.Sprintf("%s not writable: %v", cacheDir, err))
	}
	return okCheck(name, cacheDir+" writable")
}

// legacyAssetCacheCheck reports a leftover image cache from a removed feature.
//
// twi used to download avatars, emotes and emoji and render them as inline
// images, caching them on disk under <cache>/assets. That pipeline was removed
// as a product decision (ADR 0003, superseded) and everything now renders as
// text, so nothing writes there any more -- but an installation upgraded from
// an older version can still be holding up to a few hundred megabytes of files
// that will never be read again.
//
// This only reports. `twi doctor` is a diagnostic command, and deleting a
// user's files as a side effect of asking for a report would be a surprise;
// the check says what to remove and leaves the choice to the reader.
func legacyAssetCacheCheck(cacheDir string, environ []string) Check {
	const (
		name        = "legacy asset cache"
		nonePresent = "none present"
	)
	assetDir, err := legacyAssetCacheDir(cacheDir, environ)
	if err != nil {
		return okCheck(name, "no cache directory to check")
	}
	info, err := os.Stat(assetDir)
	if errors.Is(err, os.ErrNotExist) {
		return okCheck(name, nonePresent)
	}
	if err != nil {
		return warnCheck(name, fmt.Sprintf("%s could not be read: %v", assetDir, err))
	}
	if !info.IsDir() {
		return okCheck(name, nonePresent)
	}
	bytes, files := directorySize(assetDir)
	if files == 0 {
		return okCheck(name, nonePresent)
	}
	return warnCheck(name, fmt.Sprintf(
		"%s holds %d file(s), %d bytes left over from the removed image renderer; "+
			"nothing reads them and the directory can be deleted",
		assetDir, files, bytes))
}

// directorySize totals the regular files under root. An unreadable entry is
// skipped rather than failing the whole check: this is advisory, and a partial
// total still tells the reader there is something there.
func directorySize(root string) (bytes int64, files int) {
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil //nolint:nilerr // advisory: skip what cannot be read
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		bytes += info.Size()
		files++
		return nil
	})
	return bytes, files
}

func legacyAssetCacheDir(cacheDir string, environ []string) (string, error) {
	dir, err := cacheDirectory(cacheDir, environ)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "assets"), nil
}

// cacheDirectory is cacheDir, or twi's cache directory under environ when
// cacheDir is blank.
func cacheDirectory(cacheDir string, environ []string) (string, error) {
	if strings.TrimSpace(cacheDir) != "" {
		return cacheDir, nil
	}
	return paths.FromEnviron(environ).CacheDir()
}
