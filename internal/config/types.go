package config

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// The legal values for the settings whose meaning lives here rather than in a
// package of their own. The ones that do belong elsewhere are published by
// their owner: display.LayoutModes, display.BadgeModes, display.MotionModes
// and theme.PresetNames. Config.Validate checks every one of them.
func AvatarModes() []string            { return []string{"off", "initials"} }
func StreamStatusModes() []string      { return []string{"auto", "off"} }
func EmoteAutocompleteModes() []string { return []string{"auto", "off"} }

// Config is the effective application configuration after merging defaults,
// config file values, environment variables, and CLI overrides.
type Config struct {
	Path            string
	Twitch          TwitchConfig
	DefaultChannels []string
	Features        FeatureConfig
	Debug           DebugConfig
	// Warnings are problems found while loading that do not stop twi, such
	// as a config file that holds credentials but is readable by other
	// users. Commands print them to stderr and doctor reports them.
	Warnings []string
}

// TwitchConfig is the configured Twitch account and application. The tokens
// and the client secret are secret.Secret values, so printing a Config never
// prints them.
type TwitchConfig struct {
	Username     string
	OAuthToken   secret.Secret
	RefreshToken secret.Secret
	ClientID     string
	ClientSecret secret.Secret
	RedirectURL  string
}

// TokenCredentials is the runtime auth view of the configured credentials.
// It is the one place that copies them, so a new credential field cannot be
// dropped by a caller that forgot it. RedirectURL is a login setting, not a
// credential, and stays behind.
func (c TwitchConfig) TokenCredentials() twitch.TokenCredentials {
	return twitch.TokenCredentials{
		Username:     c.Username,
		OAuthToken:   c.OAuthToken.Reveal(),
		RefreshToken: c.RefreshToken.Reveal(),
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret.Reveal(),
	}
}

type FeatureConfig struct {
	EnableMouse           bool
	AvatarMode            string
	AnimationMode         string
	ThemeName             string
	ThemeCustom           theme.Palette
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
	// ScrollbackLimit caps how many messages each channel retains. Chat is
	// unbounded upstream, and every retained message is re-rendered on each
	// repaint, so an uncapped buffer degrades the frame time of a long
	// session until the UI cannot keep up with the animation tick. Nonpositive
	// values use DefaultScrollbackLimit to keep memory bounded.
	ScrollbackLimit int
}

// ResolveTheme returns the effective palette for cfg: the named preset, or
// the custom palette when theme_name is "custom".
func (c Config) ResolveTheme() theme.Palette {
	palette, _ := theme.ResolvePalette(c.Features.ThemeName, c.Features.ThemeCustom)
	return palette
}

type DebugConfig struct {
	Enabled bool
	LogPath string
}

type Overrides struct {
	ConfigPath      string
	Channels        []string
	DebugLogSet     bool
	DebugLogEnabled bool
	DebugLogPath    string
}

// DefaultScrollbackLimit is the per-channel message cap applied when no
// scrollback_limit is configured. It is high enough that a viewer scrolling
// back through a busy stream keeps well more history than fits on screen, and
// low enough that a full repaint stays inside the animation frame budget.
const DefaultScrollbackLimit = 2000

func Default() Config {
	return Config{
		Features: FeatureConfig{
			EnableMouse:           true,
			AvatarMode:            "initials",
			AnimationMode:         string(display.DefaultMotionMode),
			ThemeName:             theme.DefaultThemeName,
			StreamStatusMode:      "auto",
			EmoteAutocompleteMode: "auto",
			MessageLayout:         string(display.DefaultLayoutMode),
			BadgeMode:             string(display.DefaultBadgeMode),
			HighlightEmotes:       true,
			FullUsername:          false,
			ScrollbackLimit:       DefaultScrollbackLimit,
		},
	}
}
