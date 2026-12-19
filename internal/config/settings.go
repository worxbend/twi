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
	// which settings are booleans, integers or lists. A value it cannot
	// parse leaves cfg as it was and returns an error.
	apply func(cfg *Config, value string) error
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
	// uiPreference marks the persisted settings that map into UIPreferences:
	// the only keys a runtime UI change writes back to config.toml.
	uiPreference bool
	// oneOf limits the setting to a fixed vocabulary, which Validate checks.
	// It is nil for free-form settings.
	oneOf *choices
}

// choices is the vocabulary of a setting that accepts only named values.
type choices struct {
	// value returns the setting's value exactly as loaded. modeSetting fills
	// it in from the setting's field.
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
	stringSetting("twitch_username", func(c *Config) *string { return &c.Twitch.Username }, persisted()),
	secretSetting("twitch_oauth_token", func(c *Config) *secret.Secret { return &c.Twitch.OAuthToken }),
	secretSetting("twitch_refresh_token", func(c *Config) *secret.Secret { return &c.Twitch.RefreshToken }),
	stringSetting("twitch_client_id", func(c *Config) *string { return &c.Twitch.ClientID }, persisted()),
	secretSetting("twitch_client_secret", func(c *Config) *secret.Secret { return &c.Twitch.ClientSecret }),
	stringSetting("twitch_redirect_url", func(c *Config) *string { return &c.Twitch.RedirectURL }, persisted(),
		displayedAs(func(c Config) string { return quote(redactUnsafe(c.Twitch.RedirectURL)) })),
	newSetting("default_channels",
		func(c *Config, v string) error { c.Chat.DefaultChannels = splitList(v); return nil },
		func(c Config) string { return quote(strings.Join(normalizeChannels(c.Chat.DefaultChannels), ",")) },
		persisted()),
	boolSetting("enable_mouse", func(c *Config) *bool { return &c.UI.EnableMouse }, persisted(), uiPreference()),
	modeSetting("avatar_mode", func(c *Config) *AvatarMode { return &c.UI.AvatarMode },
		choices{allowed: fixedChoices(AvatarModes)}, uiPreference()),
	modeSetting("animation_mode", func(c *Config) *display.MotionMode { return &c.UI.AnimationMode },
		choices{allowed: fixedChoices(display.MotionModes)}, uiPreference()),
	modeSetting("theme_name", func(c *Config) *string { return &c.UI.ThemeName },
		choices{allowed: passedThemeNames, blankOK: true}, uiPreference()),
	stringSetting("theme_background", func(c *Config) *string { return &c.UI.ThemeCustom.Background }, persisted(), uiPreference()),
	stringSetting("theme_foreground", func(c *Config) *string { return &c.UI.ThemeCustom.Foreground }, persisted(), uiPreference()),
	stringSetting("theme_accent", func(c *Config) *string { return &c.UI.ThemeCustom.Accent }, persisted(), uiPreference()),
	stringSetting("theme_muted", func(c *Config) *string { return &c.UI.ThemeCustom.Muted }, persisted(), uiPreference()),
	stringSetting("theme_border", func(c *Config) *string { return &c.UI.ThemeCustom.Border }, persisted(), uiPreference()),
	stringSetting("theme_surface", func(c *Config) *string { return &c.UI.ThemeCustom.Surface }, persisted(), uiPreference()),
	stringSetting("theme_warning", func(c *Config) *string { return &c.UI.ThemeCustom.Warning }, persisted(), uiPreference()),
	stringSetting("theme_error", func(c *Config) *string { return &c.UI.ThemeCustom.Error }, persisted(), uiPreference()),
	stringSetting("theme_success", func(c *Config) *string { return &c.UI.ThemeCustom.Success }, persisted(), uiPreference()),
	modeSetting("stream_status_mode", func(c *Config) *StreamStatusMode { return &c.UI.StreamStatusMode },
		choices{allowed: fixedChoices(StreamStatusModes)}, uiPreference()),
	modeSetting("emote_autocomplete_mode", func(c *Config) *EmoteAutocompleteMode { return &c.UI.EmoteAutocompleteMode },
		choices{allowed: fixedChoices(EmoteAutocompleteModes)}, uiPreference()),
	modeSetting("message_layout", func(c *Config) *display.LayoutMode { return &c.UI.MessageLayout },
		choices{allowed: fixedChoices(display.LayoutModes)}, uiPreference()),
	modeSetting("badge_mode", func(c *Config) *display.BadgeMode { return &c.UI.BadgeMode },
		choices{allowed: fixedChoices(display.BadgeModes)}, uiPreference()),
	boolSetting("highlight_emotes", func(c *Config) *bool { return &c.UI.HighlightEmotes }, persisted(), uiPreference()),
	boolSetting("full_username", func(c *Config) *bool { return &c.UI.FullUsername }, persisted(), uiPreference()),
	boolSetting("hyperlinks", func(c *Config) *bool { return &c.UI.Hyperlinks }, persisted(), uiPreference()),
	modeSetting("notification_backend", func(c *Config) *NotificationBackend { return &c.UI.NotificationBackend },
		choices{allowed: fixedChoices(NotificationBackends)}, uiPreference()),
	intSetting("sidebar_width", func(c *Config) *int { return &c.UI.SidebarWidth }, asWritten),
	intSetting("activity_width", func(c *Config) *int { return &c.UI.ActivityWidth }, asWritten),
	intSetting("scrollback_limit", func(c *Config) *int { return &c.Chat.ScrollbackLimit }, scrollbackOrDefault),
	boolSetting("record_history", func(c *Config) *bool { return &c.Chat.RecordHistory }),
	stringSetting("history_path", func(c *Config) *string { return &c.Chat.HistoryPath },
		displayedAs(func(c Config) string { return quote(RedactDisplayValue(c.Chat.HistoryPath)) })),
	boolSetting("debug_logging", func(c *Config) *bool { return &c.Debug.Enabled }, envName("TWI_DEBUG_LOG")),
	stringSetting("debug_log_path", func(c *Config) *string { return &c.Debug.LogPath },
		displayedAs(func(c Config) string { return quote(RedactDisplayValue(c.Debug.LogPath)) })),
}

// settingOption adjusts a setting a constructor built.
type settingOption func(*setting)

// envName names the environment variable of a setting that does not follow
// the TWI_<KEY> convention.
func envName(name string) settingOption {
	return func(s *setting) { s.env = name }
}

// persisted marks a setting the config writer keeps in config.toml.
func persisted() settingOption {
	return func(s *setting) { s.persisted = true }
}

// uiPreference marks a persisted setting that maps into UIPreferences, so a
// runtime UI change writes it back.
func uiPreference() settingOption {
	return func(s *setting) { s.uiPreference = true }
}

// displayedAs replaces format in `twi config show`, for a value that can
// carry a credential.
func displayedAs(show func(cfg Config) string) settingOption {
	return func(s *setting) { s.display = show }
}

// newSetting builds a setting whose environment variable is its key
// uppercased behind a TWI_ prefix, unless an option names another.
func newSetting(key string, apply func(*Config, string) error, format func(Config) string, opts ...settingOption) setting {
	s := setting{key: key, env: "TWI_" + strings.ToUpper(key), apply: apply, format: format}
	for _, opt := range opts {
		opt(&s)
	}
	return s
}

// stringSetting is a text setting, written back trimmed. T is string for
// free-form text, or a mode type over string for modeSetting.
func stringSetting[T ~string](key string, field func(*Config) *T, opts ...settingOption) setting {
	return newSetting(key,
		func(cfg *Config, v string) error { *field(cfg) = T(v); return nil },
		func(cfg Config) string { return quoteTrimmed(string(*field(&cfg))) },
		opts...)
}

// modeSetting is a persisted text setting limited to vocabulary. Load keeps
// a value outside it, and Validate reports one.
func modeSetting[M ~string](key string, field func(*Config) *M, vocabulary choices, opts ...settingOption) setting {
	s := stringSetting(key, field, append([]settingOption{persisted()}, opts...)...)
	vocabulary.value = func(cfg Config) string { return string(*field(&cfg)) }
	s.oneOf = &vocabulary
	return s
}

// secretSetting is a credential: never written to a file, and redacted in
// `twi config show`.
func secretSetting(key string, field func(*Config) *secret.Secret) setting {
	s := newSetting(key, func(cfg *Config, v string) error { *field(cfg) = secret.NewSecret(v); return nil }, nil)
	s.display = func(cfg Config) string { return quote(redact(*field(&cfg))) }
	return s
}

// boolSetting is a true/false setting. A value that does not parse keeps the
// field as it was.
func boolSetting(key string, field func(*Config) *bool, opts ...settingOption) setting {
	apply := func(cfg *Config, v string) error {
		parsed, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return errNotBool
		}
		*field(cfg) = parsed
		return nil
	}
	return newSetting(key, apply, func(cfg Config) string { return strconv.FormatBool(*field(&cfg)) }, opts...)
}

// intSetting is a whole-number setting. A value that does not parse keeps
// the field as it was; normalize then runs on the result either way.
func intSetting(key string, field func(*Config) *int, normalize func(int) int, opts ...settingOption) setting {
	apply := func(cfg *Config, v string) error {
		value := field(cfg)
		parsed, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			*value = normalize(*value)
			return errNotWholeNumber
		}
		*value = normalize(parsed)
		return nil
	}
	return newSetting(key, apply, func(cfg Config) string { return strconv.Itoa(*field(&cfg)) }, opts...)
}

// asWritten keeps a width as configured; the UI clamps it to what the
// terminal can afford.
func asWritten(n int) int { return n }

// scrollbackOrDefault keeps memory bounded: a nonpositive scrollback_limit
// means DefaultScrollbackLimit.
func scrollbackOrDefault(n int) int {
	if n <= 0 {
		return DefaultScrollbackLimit
	}
	return n
}

// settingsByKey indexes settings for lookup while reading a config file.
var settingsByKey = func() map[string]setting {
	byKey := make(map[string]setting, len(settings))
	for _, s := range settings {
		byKey[s.key] = s
	}
	return byKey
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
