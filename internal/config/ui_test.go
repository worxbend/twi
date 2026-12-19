package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A preference save used to write every persisted setting of the loaded
// Config, so a one-off `twi chat --channel oneoff` replaced the configured
// channels and an environment client id landed in the file. It writes only
// the UI keys now: the file's own lines stay as they were.
func TestPreferencesFileSaveDoesNotWriteAChannelOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := "default_channels = \"alpha,beta\"\ntwitch_client_id = \"fileid\"\ntwitch_oauth_token = \"oauth:file-token\"\n"
	writeTestConfig(t, path, original)
	cfg, err := Load([]string{"TWITCH_CLIENT_ID=envid"}, Overrides{ConfigPath: path, Channels: []string{"oneoff"}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.Chat.DefaultChannels, []string{"oneoff"}) || cfg.Twitch.ClientID != "envid" {
		t.Fatalf("loaded channels %q, client id %q; want the override and the environment", cfg.Chat.DefaultChannels, cfg.Twitch.ClientID)
	}

	prefs := cfg.UI
	prefs.FullUsername = !prefs.FullUsername
	if err := cfg.PreferencesFile().Save(prefs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved := readTestConfig(t, path)
	assertSavedOnlyUIKeys(t, saved, original)
	if !strings.Contains(saved, "\nfull_username = true\n") {
		t.Fatalf("saved file lacks the toggled preference:\n%s", saved)
	}
}

func TestPreferencesFileSaveDoesNotWriteAnEnvOnlyClientID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := "theme_name = \"claude\"\n"
	writeTestConfig(t, path, original)
	environ := []string{"TWI_TWITCH_CLIENT_ID=envid", "TWI_TWITCH_USERNAME=envuser"}
	cfg, err := Load(environ, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	prefs := cfg.UI
	prefs.ThemeName = "nord"
	if err := cfg.PreferencesFile().Save(prefs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved := readTestConfig(t, path)
	for _, leaked := range []string{"twitch_client_id", "envid", "twitch_username", "envuser"} {
		if strings.Contains(saved, leaked) {
			t.Errorf("saved file holds %q from the environment:\n%s", leaked, saved)
		}
	}
	assertSavedOnlyUIKeys(t, saved, "theme_name = \"nord\"\n")
}

// Another process -- twi setup, or an editor -- may change the file while
// the shell runs. A preference save keeps those changes to every key but
// the UI ones.
func TestPreferencesFileSaveKeepsAConcurrentEditToANonUIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeTestConfig(t, path, "twitch_username = \"first\"\ndefault_channels = \"alpha\"\ntheme_name = \"claude\"\n")
	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	writeTestConfig(t, path, "twitch_username = \"second\"\ndefault_channels = \"beta\"\ntheme_name = \"claude\"\n")

	prefs := cfg.UI
	prefs.ThemeName = "nord"
	if err := cfg.PreferencesFile().Save(prefs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved := readTestConfig(t, path)
	assertSavedOnlyUIKeys(t, saved, "twitch_username = \"second\"\ndefault_channels = \"beta\"\ntheme_name = \"nord\"\n")
}

// A save writes each UI key with the session's value, and that value
// includes a TWI_* override of a UI key: docs/config.md says so.
func TestPreferencesFileSaveWritesTheSessionValueOfAUIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeTestConfig(t, path, "theme_name = \"claude\"\nmessage_layout = \"inline\"\n")
	cfg, err := Load([]string{"TWI_THEME_NAME=nord"}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	prefs := cfg.UI
	prefs.FullUsername = true
	if err := cfg.PreferencesFile().Save(prefs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved := readTestConfig(t, path)
	assertSavedOnlyUIKeys(t, saved, "theme_name = \"nord\"\nmessage_layout = \"inline\"\n")
}

// assertSavedOnlyUIKeys checks that saved starts with kept, byte for byte,
// and that every key line after that is a UI preference.
func assertSavedOnlyUIKeys(t *testing.T, saved, kept string) {
	t.Helper()
	rest, ok := strings.CutPrefix(saved, kept)
	if !ok {
		t.Fatalf("saved file =\n%s\nwant it to start with\n%s", saved, kept)
	}
	for line := range strings.Lines(rest) {
		if key, ok := configLineKey(line); ok && !settingsByKey[key].uiPreference {
			t.Errorf("save wrote %q, which is not a UI preference", strings.TrimSpace(line))
		}
	}
}

func writeTestConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestConfig(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestIdentityIsTheLoginAndAnIndependentChannelList(t *testing.T) {
	cfg := Default()
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:identity-secret"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}

	identity := cfg.Identity()
	if identity.Login != "viewer" || !slices.Equal(identity.Channels, []string{"alpha", "beta"}) {
		t.Fatalf("Identity() = %+v, want viewer on [alpha beta]", identity)
	}
	identity.Channels[0] = "changed"
	if cfg.Chat.DefaultChannels[0] != "alpha" {
		t.Fatal("changing Identity().Channels changed the Config")
	}
}

// Shell carries what the chat shell reads, and neither a credential nor a
// file path.
func TestShellIsTheUIIdentityScrollbackAndDebugFlag(t *testing.T) {
	cfg := Default()
	cfg.Path = "/private/config.toml"
	cfg.Twitch = TwitchConfig{Username: "viewer", OAuthToken: "oauth:shell-secret", RefreshToken: "refresh-secret", ClientID: "client", ClientSecret: "client-secret"}
	cfg.Chat = ChatSettings{DefaultChannels: []string{"alpha", "beta"}, ScrollbackLimit: 42}
	cfg.UI.ThemeName = "nord"
	cfg.Debug = DebugConfig{Enabled: true, LogPath: "/private/debug.log"}

	shell := cfg.Shell()

	want := ShellSettings{UI: cfg.UI, Identity: SessionIdentity{Login: "viewer", Channels: []string{"alpha", "beta"}}, ScrollbackLimit: 42, DebugLog: true}
	if !reflect.DeepEqual(shell, want) {
		t.Fatalf("Shell() = %+v, want %+v", shell, want)
	}
	if printed := fmt.Sprintf("%#v", shell); strings.Contains(printed, "secret") || strings.Contains(printed, "/private") {
		t.Fatalf("Shell() carries a credential or a path: %s", printed)
	}
}

// The mode readers keep the rule each consumer applied before the modes were
// typed: an on/off mode is off for "off" in any case and spacing, while
// avatars hide only for exactly "off".
func TestModeReadersKeepTheirConsumersMatchingRule(t *testing.T) {
	for value, wantOff := range map[string]bool{"off": true, " OFF ": true, "auto": false, "": false, "bogus": false} {
		if got := StreamStatusMode(value).Off(); got != wantOff {
			t.Errorf("StreamStatusMode(%q).Off() = %t, want %t", value, got, wantOff)
		}
		if got := EmoteAutocompleteMode(value).Off(); got != wantOff {
			t.Errorf("EmoteAutocompleteMode(%q).Off() = %t, want %t", value, got, wantOff)
		}
	}
	for value, wantShown := range map[AvatarMode]bool{"off": false, " OFF ": true, "initials": true, "": true, "bogus": true} {
		if got := value.ShowsAvatars(); got != wantShown {
			t.Errorf("AvatarMode(%q).ShowsAvatars() = %t, want %t", value, got, wantShown)
		}
	}
	for raw, want := range map[string]NotificationBackend{
		"desktop":    NotificationBackendDesktop,
		" DESKTOP ":  NotificationBackendDesktop,
		"terminal":   NotificationBackendTerminal,
		" TERMINAL ": NotificationBackendTerminal,
		"auto":       NotificationBackendAuto,
		" Auto ":     NotificationBackendAuto,
		"":           NotificationBackendDesktop,
		"bogus":      NotificationBackendDesktop,
	} {
		if got := NormalizeNotificationBackend(raw); got != want {
			t.Errorf("NormalizeNotificationBackend(%q) = %q, want %q", raw, got, want)
		}
	}
}
