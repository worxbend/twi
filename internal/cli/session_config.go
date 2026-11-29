package cli

import (
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// loadSessionConfigOrReport loads the env-merged config for a command that
// uses the configured credentials (`twi chat`, `twi login`), reporting a load
// failure, or any load warning, to stderr. The warnings include every setting
// value twi cannot use as written: one its setting rejected, and an unknown
// mode. The read-only subcommands use loadConfigOrReport instead and stay
// quiet; `twi doctor` reports the warnings as a check.
func loadSessionConfigOrReport(environ []string, overrides config.Overrides, stderr io.Writer) (config.Config, bool) {
	cfg, diagnostics, err := config.LoadWithDiagnostics(environ, overrides)
	if err != nil {
		reportLoadConfigError(stderr, err)
		return config.Config{}, false
	}
	diagnostics = append(diagnostics, cfg.Validate(theme.Names())...)
	cfg = withThemeColorWarnings(withDiagnosticWarnings(cfg, diagnostics))
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", warning)
	}
	return cfg, true
}

// withDiagnosticWarnings adds a load warning per setting value config could
// not use as written.
func withDiagnosticWarnings(cfg config.Config, diagnostics []config.Diagnostic) config.Config {
	for _, diagnostic := range diagnostics {
		cfg.Warnings = append(cfg.Warnings, diagnostic.String())
	}
	return cfg
}

// withThemeColorWarnings adds a load warning per custom theme color that is
// not a hex color: theme owns that rule, so config cannot add it itself.
func withThemeColorWarnings(cfg config.Config) config.Config {
	cfg.Warnings = append(cfg.Warnings, theme.CustomColorWarnings(theme.Palette(cfg.UI.ThemeCustom))...)
	return cfg
}
