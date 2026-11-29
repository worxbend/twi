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

// UIPreferences are the presentation settings: how the chat shell looks
// and behaves. The shell keeps them, and saves them when a toggle or the
// theme picker changes one; they hold no credential.
type UIPreferences struct {
	EnableMouse           bool
	AvatarMode            string
	AnimationMode         string
	ThemeName             string
	ThemeCustom           ThemeColors
	StreamStatusMode      string
	EmoteAutocompleteMode string
	// MessageLayout selects the chat message arrangement: "inline",
	// "grouped", or "compact". See internal/display.LayoutMode.
	MessageLayout string
	// BadgeMode selects how badges render beside a username: "glyph",
	// "text", or "off". See internal/display.BadgeMode.
	BadgeMode string
	// HighlightEmotes draws emotes and emoji on a tinted chip background.
	HighlightEmotes bool
	// FullUsername appends the login when it differs from the display name.
	FullUsername bool
	// SidebarWidth and ActivityWidth override the responsive default width
	// of the channel sidebar and the activity column, in terminal cells.
	// Zero means "size automatically from the terminal width", which is the
	// default and what most terminals want. Values are clamped to a usable
	// range rather than rejected, so a config that asks for something the
	// terminal cannot afford degrades instead of failing.
	SidebarWidth  int
	ActivityWidth int
}
