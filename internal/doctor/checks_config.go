package doctor

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/storage"
)

// configPathCheck reports whether the config file loaded. A file that loaded
// with warnings, such as credentials in a file other users can read, is a
// warning carrying those messages; config.Load already redacts their paths.
func configPathCheck(path string, loadWarnings []string, loadErr error) Check {
	const name = "config file"
	if strings.TrimSpace(path) == "" {
		return warnCheck(name, "path unavailable")
	}
	displayPath := config.RedactDisplayValue(path)
	if loadErr != nil {
		return warnCheck(name, fmt.Sprintf("%s (load failed: %s; using env/defaults)", displayPath, config.RedactDisplayValue(loadErr.Error())))
	}
	err := storage.CheckReadableFile(path)
	switch {
	case err == nil && len(loadWarnings) > 0:
		return warnCheck(name, strings.Join(loadWarnings, "; "))
	case err == nil:
		return okCheck(name, fmt.Sprintf("%s (readable)", displayPath))
	case errors.Is(err, storage.ErrPathIsDirectory):
		return warnCheck(name, fmt.Sprintf("%s is a directory", displayPath))
	case errors.Is(err, os.ErrNotExist):
		return warnCheck(name, fmt.Sprintf("%s (not found; using env/defaults)", displayPath))
	default:
		return warnCheck(name, fmt.Sprintf("%s (%s)", displayPath, config.RedactDisplayValue(err.Error())))
	}
}
