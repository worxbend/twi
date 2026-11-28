package config

import "github.com/worxbend/twi/internal/theme"

// customThemeColorWarnings returns one load warning per theme_* color that is
// not a hex color. theme.ResolvePalette leaves such a color unstyled, the
// same as an unset one; the warning says so instead of failing the load.
// The value is not echoed: it is hand-edited text bound for a terminal.
//
// It uses the config -> theme edge that T-121 removes; T-121 moves this
// check with ResolveTheme.
func customThemeColorWarnings(custom theme.Palette) []string {
	_, invalid := theme.NormalizePalette(custom)
	warnings := make([]string, 0, len(invalid))
	for _, role := range invalid {
		warnings = append(warnings, "theme_"+role+" is not a hex color (#rgb or #rrggbb); that color is left unstyled")
	}
	return warnings
}
