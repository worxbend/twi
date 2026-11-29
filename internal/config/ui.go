package config

import "slices"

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

// SessionIdentity is who the chat session signs in as and which channels it
// opens: what the chat shell shows and offers. It holds no credential.
type SessionIdentity struct {
	Login    string
	Channels []string
}

// Identity returns the session identity c configures.
func (c Config) Identity() SessionIdentity {
	return SessionIdentity{Login: c.Twitch.Username, Channels: slices.Clone(c.Chat.DefaultChannels)}
}

// PreferencesFile saves UI preferences to the config file at Config.Path. It
// rewrites the other persisted settings with the values the Config held, as
// WriteNonSecretFile does for a whole Config, but keeps no credential.
type PreferencesFile struct {
	base Config
}

// PreferencesFile returns the file c's UI preferences are saved to.
func (c Config) PreferencesFile() PreferencesFile {
	return PreferencesFile{base: Config{
		Path: c.Path,
		Twitch: TwitchConfig{
			Username:    c.Twitch.Username,
			ClientID:    c.Twitch.ClientID,
			RedirectURL: c.Twitch.RedirectURL,
		},
		Chat:  c.Chat,
		UI:    c.UI,
		Debug: c.Debug,
	}}
}

// Save writes prefs to the file with the other settings unchanged.
func (f PreferencesFile) Save(prefs UIPreferences) error {
	cfg := f.base
	cfg.UI = prefs
	return WriteNonSecretFile(cfg.Path, cfg)
}
