package config

import (
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/secret"
)

// Config is the effective application configuration after merging defaults,
// config file values, environment variables, and CLI overrides.
type Config struct {
	Path   string
	Twitch TwitchConfig
	Chat   ChatSettings
	UI     UIPreferences
	Debug  DebugConfig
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
func (c TwitchConfig) TokenCredentials() auth.TokenCredentials {
	return auth.TokenCredentials{
		Username:     c.Username,
		OAuthToken:   c.OAuthToken,
		RefreshToken: c.RefreshToken,
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
	}
}

// ChatSettings are the chat session settings that are not presentation:
// which channels to open, how much of each to keep, and whether TUI chat
// records observed messages to local history automatically.
type ChatSettings struct {
	DefaultChannels []string
	// ScrollbackLimit caps how many messages each channel retains. Chat is
	// unbounded upstream, and every retained message is re-rendered on each
	// repaint, so an uncapped buffer degrades the frame time of a long
	// session until the UI cannot keep up with the animation tick. Nonpositive
	// values use DefaultScrollbackLimit to keep memory bounded.
	ScrollbackLimit int
	// RecordHistory opts in to automatic local history recording on live
	// `twi chat` runs. Ignored by `--mock`, `--history`, and
	// `--no-record-history`.
	RecordHistory bool
	// HistoryPath overrides the history database path used when RecordHistory
	// is enabled. Empty uses the default history store in the state directory.
	HistoryPath string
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
		Chat: ChatSettings{ScrollbackLimit: DefaultScrollbackLimit},
		UI: UIPreferences{
			EnableMouse:           true,
			AvatarMode:            AvatarModeInitials,
			AnimationMode:         display.DefaultMotionMode,
			ThemeName:             DefaultThemeName,
			StreamStatusMode:      StreamStatusModeAuto,
			EmoteAutocompleteMode: EmoteAutocompleteModeAuto,
			MessageLayout:         display.DefaultLayoutMode,
			BadgeMode:             display.DefaultBadgeMode,
			HighlightEmotes:       true,
			FullUsername:          false,
			Hyperlinks:            true,
			NotificationBackend:   NotificationBackendDesktop,
		},
	}
}
