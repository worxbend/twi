package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The tests in this file pin the config file format, the environment
// variable names and the `twi config show` output byte for byte, so a change
// to how Config is laid out in Go cannot change what a user writes, sets or
// reads. They spell every key and variable out instead of reading the
// settings table, so they do not move when the table does.

func TestPinnedConfigFileLoadsShowsAndWritesUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(pinnedConfigFile), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertPinnedSecrets(t, cfg, "oauth:pin-file-token", "pin-file-refresh", "pin-file-client-secret")

	cfg.Path = "/pinned/config.toml"
	if got := cfg.RedactedString(); got != pinnedFileShow {
		t.Errorf("RedactedString() =\n%s\nwant\n%s", got, pinnedFileShow)
	}

	written := filepath.Join(t.TempDir(), "written.toml")
	if err := WriteNonSecretFile(written, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile: %v", err)
	}
	data, err := os.ReadFile(written)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != pinnedWrittenFile {
		t.Errorf("written file =\n%s\nwant\n%s", got, pinnedWrittenFile)
	}
}

func TestPinnedEnvironmentLoadsAndShowsUnchanged(t *testing.T) {
	cfg, err := Load(pinnedEnviron, Overrides{ConfigPath: filepath.Join(t.TempDir(), "missing.toml")})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	assertPinnedSecrets(t, cfg, "oauth:env-bare-token", "env-refresh", "env-client-secret")

	cfg.Path = "/pinned/config.toml"
	if got := cfg.RedactedString(); got != pinnedEnvShow {
		t.Errorf("RedactedString() =\n%s\nwant\n%s", got, pinnedEnvShow)
	}
}

// assertPinnedSecrets checks the three credentials, which RedactedString
// hides, reached their fields.
func assertPinnedSecrets(t *testing.T, cfg Config, access, refresh, clientSecret string) {
	t.Helper()
	got := [3]string{cfg.Twitch.OAuthToken.Reveal(), cfg.Twitch.RefreshToken.Reveal(), cfg.Twitch.ClientSecret.Reveal()}
	if want := [3]string{access, refresh, clientSecret}; got != want {
		t.Errorf("access, refresh, client secret = %q, want %q", got, want)
	}
}

const pinnedFileShow = `path = "/pinned/config.toml"
twitch_username = "pin_user"
twitch_oauth_token = "[redacted]"
twitch_refresh_token = "[redacted]"
twitch_client_id = "pin-client-id"
twitch_client_secret = "[redacted]"
twitch_redirect_url = "http://127.0.0.1:7777/pin"
default_channels = "Alpha,beta"
enable_mouse = false
avatar_mode = "off"
animation_mode = "reduced"
theme_name = "custom"
theme_background = "#000001"
theme_foreground = "#000002"
theme_accent = "#000003"
theme_muted = "#000004"
theme_border = "#000005"
theme_surface = "#000006"
theme_warning = "#000007"
theme_error = "#000008"
theme_success = "#000009"
stream_status_mode = "off"
emote_autocomplete_mode = "off"
message_layout = "compact"
badge_mode = "text"
highlight_emotes = false
full_username = true
hyperlinks = false
notification_backend = "terminal"
sidebar_width = 21
activity_width = 31
scrollback_limit = 41
record_history = true
history_path = "/pin/history.db"
debug_logging = true
debug_log_path = "/pin/debug.log"
`

const pinnedWrittenFile = `twitch_username = "pin_user"
twitch_client_id = "pin-client-id"
twitch_redirect_url = "http://127.0.0.1:7777/pin"
default_channels = "Alpha,beta"
enable_mouse = false
avatar_mode = "off"
animation_mode = "reduced"
theme_name = "custom"
theme_background = "#000001"
theme_foreground = "#000002"
theme_accent = "#000003"
theme_muted = "#000004"
theme_border = "#000005"
theme_surface = "#000006"
theme_warning = "#000007"
theme_error = "#000008"
theme_success = "#000009"
stream_status_mode = "off"
emote_autocomplete_mode = "off"
message_layout = "compact"
badge_mode = "text"
highlight_emotes = false
full_username = true
hyperlinks = false
notification_backend = "terminal"
`

const pinnedEnvShow = `path = "/pinned/config.toml"
twitch_username = "env_user"
twitch_oauth_token = "[redacted]"
twitch_refresh_token = "[redacted]"
twitch_client_id = "env-client-id"
twitch_client_secret = "[redacted]"
twitch_redirect_url = "http://127.0.0.1:8888/env"
default_channels = "Gamma,delta"
enable_mouse = false
avatar_mode = "off"
animation_mode = "off"
theme_name = "nord"
theme_background = "#100001"
theme_foreground = "#100002"
theme_accent = "#100003"
theme_muted = "#100004"
theme_border = "#100005"
theme_surface = "#100006"
theme_warning = "#100007"
theme_error = "#100008"
theme_success = "#100009"
stream_status_mode = "off"
emote_autocomplete_mode = "off"
message_layout = "grouped"
badge_mode = "off"
highlight_emotes = false
full_username = true
hyperlinks = false
notification_backend = "auto"
sidebar_width = 22
activity_width = 32
scrollback_limit = 42
record_history = true
history_path = "/env/history.db"
debug_logging = true
debug_log_path = "/env/debug.log"
`

// pinnedConfigFile sets every setting a config file accepts to a value that
// differs from its default and from every other setting's value, so a
// setting read into, or written from, the wrong field shows up in the pinned
// output below.
const pinnedConfigFile = `twitch_username = "pin_user"
twitch_oauth_token = "oauth:pin-file-token"
twitch_refresh_token = "pin-file-refresh"
twitch_client_id = "pin-client-id"
twitch_client_secret = "pin-file-client-secret"
twitch_redirect_url = "http://127.0.0.1:7777/pin"
default_channels = "Alpha, #beta"
enable_mouse = false
avatar_mode = "off"
animation_mode = "reduced"
theme_name = "custom"
theme_background = "#000001"
theme_foreground = "#000002"
theme_accent = "#000003"
theme_muted = "#000004"
theme_border = "#000005"
theme_surface = "#000006"
theme_warning = "#000007"
theme_error = "#000008"
theme_success = "#000009"
stream_status_mode = "off"
emote_autocomplete_mode = "off"
message_layout = "compact"
badge_mode = "text"
highlight_emotes = false
full_username = true
hyperlinks = false
notification_backend = "terminal"
sidebar_width = 21
activity_width = 31
scrollback_limit = 41
record_history = true
history_path = "/pin/history.db"
debug_logging = true
debug_log_path = "/pin/debug.log"
`

// pinnedEnviron is pinnedConfigFile spelled as environment variables, with
// the legacy TWITCH_ aliases for the account and different values, so the
// pinned output also shows which variable reaches which field.
var pinnedEnviron = []string{
	"TWITCH_USERNAME=env_user",
	"TWITCH_ACCESS_TOKEN=env-bare-token",
	"TWITCH_REFRESH_TOKEN=env-refresh",
	"TWITCH_CLIENT_ID=env-client-id",
	"TWITCH_CLIENT_SECRET=env-client-secret",
	"TWITCH_REDIRECT_URL=http://127.0.0.1:8888/env",
	"TWI_DEFAULT_CHANNELS=Gamma, #delta",
	"TWI_ENABLE_MOUSE=false",
	"TWI_AVATAR_MODE=off",
	"TWI_ANIMATION_MODE=off",
	"TWI_THEME_NAME=nord",
	"TWI_THEME_BACKGROUND=#100001",
	"TWI_THEME_FOREGROUND=#100002",
	"TWI_THEME_ACCENT=#100003",
	"TWI_THEME_MUTED=#100004",
	"TWI_THEME_BORDER=#100005",
	"TWI_THEME_SURFACE=#100006",
	"TWI_THEME_WARNING=#100007",
	"TWI_THEME_ERROR=#100008",
	"TWI_THEME_SUCCESS=#100009",
	"TWI_STREAM_STATUS_MODE=off",
	"TWI_EMOTE_AUTOCOMPLETE_MODE=off",
	"TWI_MESSAGE_LAYOUT=grouped",
	"TWI_BADGE_MODE=off",
	"TWI_HIGHLIGHT_EMOTES=false",
	"TWI_FULL_USERNAME=true",
	"TWI_HYPERLINKS=false",
	"TWI_NOTIFICATION_BACKEND=auto",
	"TWI_SIDEBAR_WIDTH=22",
	"TWI_ACTIVITY_WIDTH=32",
	"TWI_SCROLLBACK_LIMIT=42",
	"TWI_RECORD_HISTORY=true",
	"TWI_HISTORY_PATH=/env/history.db",
	"TWI_DEBUG_LOG=true",
	"TWI_DEBUG_LOG_PATH=/env/debug.log",
}
