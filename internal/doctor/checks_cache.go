package doctor

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/storage"
)

func cacheCheck(cacheDir string) Check {
	const name = "cache directory"
	if strings.TrimSpace(cacheDir) == "" {
		defaultDir, err := config.DefaultCacheDir()
		if err != nil {
			return warnCheck(name, fmt.Sprintf("path unavailable: %v", err))
		}
		cacheDir = defaultDir
	}
	if err := storage.ProbeWritableDir(cacheDir); err != nil {
		return warnCheck(name, fmt.Sprintf("%s not writable: %v", cacheDir, err))
	}
	return okCheck(name, cacheDir+" writable")
}
