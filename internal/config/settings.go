package config

import (
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/secret"
)

// setting describes one configuration setting: what a config file calls it,
// which environment variable sets it, how a text value is applied to a
// Config, and how its current value is written back out.
//
// Every setting is described exactly once, here. This list used to be spelled
// out five separate times -- in applyKey for config files, in applyEnv for
// environment variables, and twice over in WriteNonSecretFile (once as a map
// of values and again as a slice fixing their order) -- so adding a setting
// meant finding all of them and keeping them consistent. They had already
// drifted apart.
type setting struct {
	// key names the setting in a config file, e.g. "theme_accent".
	key string
	// env names the environment variable that sets it.
	env string
	// apply writes a text value, read from a file or the environment, into
	// cfg. Each setting parses its own value, so the table also records
	// which settings are booleans, integers or lists.
	apply func(cfg *Config, value string)
	// format renders the setting's current value the way a config file
	// spells it. It is nil for secrets, which are never written to a file.
	format func(cfg Config) string
	// display renders the value for `twi config show`. It defaults to
	// format; a setting overrides it when showing the real value would leak
	// a credential, either because the value is one or because it is
	// free-form text that can carry one.
	display func(cfg Config) string
	// persisted marks the settings the config writer keeps in config.toml.
	// Credentials are excluded (they live in the credential store), as are
	// the debug and pane-size settings, which are deliberately not written
	// back by the starter config.
	persisted bool
	// oneOf limits the setting to a fixed vocabulary, which Validate checks.
	// It is nil for free-form settings.
	oneOf *choices
}

// choices is the vocabulary of a setting that accepts only named values.
type choices struct {
	// value returns the setting's value exactly as loaded.
	value func(cfg Config) string
	// allowed lists the legal values, from the package that owns them.
	// Validate passes the theme names in, because config does not import
	// the theme package that owns them.
	allowed func(themeNames []string) []string
	// blankOK lets an unset value pass: a blank theme_name falls back to
	// the default theme.
	blankOK bool
}

// settings is every configuration setting, in the order a written config file
// lists them.
//
// The environment variable is the key uppercased behind a TWI_ prefix for all
// but debug_logging, which predates that convention and stayed TWI_DEBUG_LOG
// so existing setups keep working.
var settings = []setting{
	{
		key: "twitch_username", env: "TWI_TWITCH_USERNAME", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.Twitch.Username = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.Twitch.Username) },
	},
	{
		key: "twitch_oauth_token", env: "TWI_TWITCH_OAUTH_TOKEN",
		apply:   func(cfg *Config, v string) { cfg.Twitch.OAuthToken = secret.NewSecret(v) },
		display: func(cfg Config) string { return quote(redact(cfg.Twitch.OAuthToken)) },
	},
	{
		key: "twitch_refresh_token", env: "TWI_TWITCH_REFRESH_TOKEN",
		apply:   func(cfg *Config, v string) { cfg.Twitch.RefreshToken = secret.NewSecret(v) },
		display: func(cfg Config) string { return quote(redact(cfg.Twitch.RefreshToken)) },
	},
	{
		key: "twitch_client_id", env: "TWI_TWITCH_CLIENT_ID", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.Twitch.ClientID = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.Twitch.ClientID) },
	},
	{
		key: "twitch_client_secret", env: "TWI_TWITCH_CLIENT_SECRET",
		apply:   func(cfg *Config, v string) { cfg.Twitch.ClientSecret = secret.NewSecret(v) },
		display: func(cfg Config) string { return quote(redact(cfg.Twitch.ClientSecret)) },
	},
	{
		key: "twitch_redirect_url", env: "TWI_TWITCH_REDIRECT_URL", persisted: true,
		apply:   func(cfg *Config, v string) { cfg.Twitch.RedirectURL = v },
		format:  func(cfg Config) string { return quoteTrimmed(cfg.Twitch.RedirectURL) },
		display: func(cfg Config) string { return quote(redactUnsafe(cfg.Twitch.RedirectURL)) },
	},
	{
		key: "default_channels", env: "TWI_DEFAULT_CHANNELS", persisted: true,
		apply: func(cfg *Config, v string) { cfg.Chat.DefaultChannels = splitList(v) },
		format: func(cfg Config) string {
			return quote(strings.Join(normalizeChannels(cfg.Chat.DefaultChannels), ","))
		},
	},
	{
		key: "enable_mouse", env: "TWI_ENABLE_MOUSE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.EnableMouse = parseBool(v, cfg.UI.EnableMouse) },
		format: func(cfg Config) string { return strconv.FormatBool(cfg.UI.EnableMouse) },
	},
	{
		key: "avatar_mode", env: "TWI_AVATAR_MODE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.AvatarMode = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.AvatarMode) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.AvatarMode }, allowed: fixedChoices(AvatarModes)},
	},
	{
		key: "animation_mode", env: "TWI_ANIMATION_MODE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.AnimationMode = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.AnimationMode) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.AnimationMode }, allowed: fixedChoices(display.MotionModes)},
	},
	{
		key: "theme_name", env: "TWI_THEME_NAME", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeName = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeName) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.ThemeName }, allowed: passedThemeNames, blankOK: true},
	},
	{
		key: "theme_background", env: "TWI_THEME_BACKGROUND", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Background = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Background) },
	},
	{
		key: "theme_foreground", env: "TWI_THEME_FOREGROUND", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Foreground = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Foreground) },
	},
	{
		key: "theme_accent", env: "TWI_THEME_ACCENT", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Accent = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Accent) },
	},
	{
		key: "theme_muted", env: "TWI_THEME_MUTED", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Muted = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Muted) },
	},
	{
		key: "theme_border", env: "TWI_THEME_BORDER", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Border = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Border) },
	},
	{
		key: "theme_surface", env: "TWI_THEME_SURFACE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Surface = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Surface) },
	},
	{
		key: "theme_warning", env: "TWI_THEME_WARNING", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Warning = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Warning) },
	},
	{
		key: "theme_error", env: "TWI_THEME_ERROR", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Error = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Error) },
	},
	{
		key: "theme_success", env: "TWI_THEME_SUCCESS", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.ThemeCustom.Success = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.ThemeCustom.Success) },
	},
	{
		key: "stream_status_mode", env: "TWI_STREAM_STATUS_MODE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.StreamStatusMode = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.StreamStatusMode) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.StreamStatusMode }, allowed: fixedChoices(StreamStatusModes)},
	},
	{
		key: "emote_autocomplete_mode", env: "TWI_EMOTE_AUTOCOMPLETE_MODE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.EmoteAutocompleteMode = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.EmoteAutocompleteMode) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.EmoteAutocompleteMode }, allowed: fixedChoices(EmoteAutocompleteModes)},
	},
	{
		key: "message_layout", env: "TWI_MESSAGE_LAYOUT", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.MessageLayout = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.MessageLayout) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.MessageLayout }, allowed: fixedChoices(display.LayoutModes)},
	},
	{
		key: "badge_mode", env: "TWI_BADGE_MODE", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.BadgeMode = v },
		format: func(cfg Config) string { return quoteTrimmed(cfg.UI.BadgeMode) },
		oneOf:  &choices{value: func(cfg Config) string { return cfg.UI.BadgeMode }, allowed: fixedChoices(display.BadgeModes)},
	},
	{
		key: "highlight_emotes", env: "TWI_HIGHLIGHT_EMOTES", persisted: true,
		apply: func(cfg *Config, v string) {
			cfg.UI.HighlightEmotes = parseBool(v, cfg.UI.HighlightEmotes)
		},
		format: func(cfg Config) string { return strconv.FormatBool(cfg.UI.HighlightEmotes) },
	},
	{
		key: "full_username", env: "TWI_FULL_USERNAME", persisted: true,
		apply:  func(cfg *Config, v string) { cfg.UI.FullUsername = parseBool(v, cfg.UI.FullUsername) },
		format: func(cfg Config) string { return strconv.FormatBool(cfg.UI.FullUsername) },
	},
	{
		key: "sidebar_width", env: "TWI_SIDEBAR_WIDTH",
		apply:  func(cfg *Config, v string) { cfg.UI.SidebarWidth = parseInt(v, cfg.UI.SidebarWidth) },
		format: func(cfg Config) string { return strconv.Itoa(cfg.UI.SidebarWidth) },
	},
	{
		key: "activity_width", env: "TWI_ACTIVITY_WIDTH",
		apply:  func(cfg *Config, v string) { cfg.UI.ActivityWidth = parseInt(v, cfg.UI.ActivityWidth) },
		format: func(cfg Config) string { return strconv.Itoa(cfg.UI.ActivityWidth) },
	},
	{
		key: "scrollback_limit", env: "TWI_SCROLLBACK_LIMIT",
		apply: func(cfg *Config, v string) {
			cfg.Chat.ScrollbackLimit = parseInt(v, cfg.Chat.ScrollbackLimit)
			if cfg.Chat.ScrollbackLimit <= 0 {
				cfg.Chat.ScrollbackLimit = DefaultScrollbackLimit
			}
		},
		format: func(cfg Config) string { return strconv.Itoa(cfg.Chat.ScrollbackLimit) },
	},
	{
		key: "debug_logging", env: "TWI_DEBUG_LOG",
		apply:  func(cfg *Config, v string) { cfg.Debug.Enabled = parseBool(v, cfg.Debug.Enabled) },
		format: func(cfg Config) string { return strconv.FormatBool(cfg.Debug.Enabled) },
	},
	{
		key: "debug_log_path", env: "TWI_DEBUG_LOG_PATH",
		apply:   func(cfg *Config, v string) { cfg.Debug.LogPath = v },
		format:  func(cfg Config) string { return quoteTrimmed(cfg.Debug.LogPath) },
		display: func(cfg Config) string { return quote(RedactDisplayValue(cfg.Debug.LogPath)) },
	},
}

// settingsByKey and settingsByEnv index settings for lookup while reading a
// config file and the environment.
var settingsByKey, settingsByEnv = func() (map[string]setting, map[string]setting) {
	byKey := make(map[string]setting, len(settings))
	byEnv := make(map[string]setting, len(settings))
	for _, s := range settings {
		byKey[s.key] = s
		byEnv[s.env] = s
	}
	return byKey, byEnv
}()

// quoteTrimmed renders a string setting for a config file.
func quoteTrimmed(value string) string {
	return quote(strings.TrimSpace(value))
}

// displayValue renders the setting for `twi config show`, scrubbing anything
// that must not be printed.
func (s setting) displayValue(cfg Config) string {
	if s.display != nil {
		return s.display(cfg)
	}
	return s.format(cfg)
}
