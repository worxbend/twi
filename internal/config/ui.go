package config

import (
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/display"
)

// The modes whose meaning lives here rather than in a package of their own.
// The ones that belong elsewhere are published by their owner:
// display.LayoutModes, display.BadgeModes, display.MotionModes and
// theme.Names, which callers pass in. Config.Validate checks every one of
// them.

// AvatarMode selects whether chat rows draw an avatar beside the author.
type AvatarMode string

const (
	// AvatarModeOff draws no avatars.
	AvatarModeOff AvatarMode = "off"
	// AvatarModeInitials draws the author's initials as the avatar.
	AvatarModeInitials AvatarMode = "initials"
)

// AvatarModes lists every avatar mode a config file may name.
func AvatarModes() []string { return []string{string(AvatarModeOff), string(AvatarModeInitials)} }

// ShowsAvatars reports whether the shell draws avatars: every value but
// exactly "off" does, so an unknown value keeps the default.
func (m AvatarMode) ShowsAvatars() bool { return m != AvatarModeOff }

// StreamStatusMode selects whether the status line polls Twitch for the
// channel's LIVE state.
type StreamStatusMode string

const (
	// StreamStatusModeAuto polls when Twitch API credentials are set.
	StreamStatusModeAuto StreamStatusMode = "auto"
	// StreamStatusModeOff never polls, so the status bar shows no LIVE or
	// OFFLINE badge.
	StreamStatusModeOff StreamStatusMode = "off"
)

// StreamStatusModes lists every stream status mode a config file may name.
func StreamStatusModes() []string {
	return []string{string(StreamStatusModeAuto), string(StreamStatusModeOff)}
}

// Off reports whether m turns stream status polling off. See isOff.
func (m StreamStatusMode) Off() bool { return isOff(string(m)) }

// EmoteAutocompleteMode selects whether emote search loads Twitch emote data.
type EmoteAutocompleteMode string

const (
	// EmoteAutocompleteModeAuto loads emotes when Twitch API credentials
	// are set.
	EmoteAutocompleteModeAuto EmoteAutocompleteMode = "auto"
	// EmoteAutocompleteModeOff never loads emotes.
	EmoteAutocompleteModeOff EmoteAutocompleteMode = "off"
)

// EmoteAutocompleteModes lists every emote autocomplete mode a config file
// may name.
func EmoteAutocompleteModes() []string {
	return []string{string(EmoteAutocompleteModeAuto), string(EmoteAutocompleteModeOff)}
}

// Off reports whether m turns emote autocomplete off. See isOff.
func (m EmoteAutocompleteMode) Off() bool { return isOff(string(m)) }

// isOff reads an on/off mode the way its consumers do: "off" in any case and
// with surrounding space turns the feature off, and any other value, unknown
// ones included, leaves it on.
func isOff(mode string) bool { return strings.EqualFold(strings.TrimSpace(mode), "off") }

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
//
// Each mode field holds its value exactly as loaded, even one outside its
// vocabulary: Validate reports such a value and its consumer falls back.
type UIPreferences struct {
	EnableMouse           bool
	AvatarMode            AvatarMode
	AnimationMode         display.MotionMode
	ThemeName             string
	ThemeCustom           ThemeColors
	StreamStatusMode      StreamStatusMode
	EmoteAutocompleteMode EmoteAutocompleteMode
	// MessageLayout selects the chat message arrangement: "inline",
	// "grouped", or "compact".
	MessageLayout display.LayoutMode
	// BadgeMode selects how badges render beside a username: "glyph",
	// "text", or "off".
	BadgeMode display.BadgeMode
	// HighlightEmotes draws emotes on a tinted chip background. Emoji never
	// get a chip.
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
	chat := c.Chat
	chat.DefaultChannels = slices.Clone(c.Chat.DefaultChannels)
	return PreferencesFile{base: Config{
		Path: c.Path,
		Twitch: TwitchConfig{
			Username:    c.Twitch.Username,
			ClientID:    c.Twitch.ClientID,
			RedirectURL: c.Twitch.RedirectURL,
		},
		Chat:  chat,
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
