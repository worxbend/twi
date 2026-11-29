package cli

import (
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/config"
)

// loadSessionConfigOrReport loads the env-merged config for a command that
// uses the configured credentials (`twi chat`, `twi login`), reporting a load
// failure, or any load warning, to stderr. The read-only subcommands use
// loadConfigOrReport instead and stay quiet; `twi doctor` reports the
// warnings as a check.
func loadSessionConfigOrReport(environ []string, overrides config.Overrides, stderr io.Writer) (config.Config, bool) {
	cfg, err := config.Load(environ, overrides)
	if err != nil {
		reportLoadConfigError(stderr, err)
		return config.Config{}, false
	}
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", warning)
	}
	return cfg, true
}
