package doctor

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/worxbend/twi/internal/config"
)

// cacheCheck reports whether twi can write to its cache directory without
// writing anything there itself.
//
// A missing directory is not a problem: twi creates it the first time it needs
// it (today, for the default debug log). Doctor used to create it here, through
// a write probe, which broke the package's read-only promise and left a
// directory behind on machines that would never use it.
func cacheCheck(cacheDir string) Check {
	const name = "cache directory"
	if strings.TrimSpace(cacheDir) == "" {
		defaultDir, err := config.DefaultCacheDir()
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
