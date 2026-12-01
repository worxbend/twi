package parse

import (
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// LoadSession loads the env-merged config for a command that
// uses the configured credentials (`twi chat`, `twi login`), reporting a load
// failure, or any load warning, to stderr. The warnings include every setting
// value twi cannot use as written: one its setting rejected, and an unknown
// mode. The read-only subcommands use LoadConfig instead and stay
// quiet; `twi doctor` reports the warnings as a check.
func LoadSession(environ []string, overrides config.Overrides, stderr io.Writer) (config.Config, bool) {
	cfg, diagnostics, err := config.LoadWithDiagnostics(environ, overrides)
	if err != nil {
		ReportConfigError(stderr, err)
		return config.Config{}, false
	}
	diagnostics = append(diagnostics, cfg.Validate(theme.Names())...)
	cfg = WithThemeColorWarnings(WithDiagnosticWarnings(cfg, diagnostics))
	for _, warning := range cfg.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", warning)
	}
	return cfg, true
}

// WithDiagnosticWarnings adds a load warning per setting value config could
// not use as written.
func WithDiagnosticWarnings(cfg config.Config, diagnostics []config.Diagnostic) config.Config {
	for _, diagnostic := range diagnostics {
		cfg.Warnings = append(cfg.Warnings, diagnostic.String())
	}
	return cfg
}

// WithThemeColorWarnings adds a load warning per custom theme color that is
// not a hex color: theme owns that rule, so config cannot add it itself.
func WithThemeColorWarnings(cfg config.Config) config.Config {
	cfg.Warnings = append(cfg.Warnings, theme.CustomColorWarnings(theme.Palette(cfg.UI.ThemeCustom))...)
	return cfg
}
