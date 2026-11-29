package config

// DefaultThemeName is the theme_name a config without one gets. It names
// theme.DefaultThemeName; config does not import theme (a presentation
// package), so a test keeps the two equal.
const DefaultThemeName = "claude"

// ThemeColors is the custom palette the theme_* settings spell, as written.
// Its fields match theme.Palette one for one, so the UI converts it with
// theme.Palette(colors); config neither checks nor normalizes the colors,
// which is the theme package's rule.
type ThemeColors struct {
	Background string
	Foreground string
	Accent     string
	Muted      string
	Border     string
	Surface    string
	Warning    string
	Error      string
	Success    string
}
