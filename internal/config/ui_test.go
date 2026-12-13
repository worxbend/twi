package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Saving through PreferencesFile writes exactly what WriteNonSecretFile
// writes for the whole Config with the new preferences, and the file value
// keeps none of the credentials.
func TestPreferencesFileSavesWhatWriteNonSecretFileWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(pinnedConfigFile), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(pinnedEnviron, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	file := cfg.PreferencesFile()
	if twitch := file.base.Twitch; twitch.OAuthToken.Present() || twitch.RefreshToken.Present() || twitch.ClientSecret.Present() {
		t.Fatal("PreferencesFile kept a credential")
	}

	prefs := cfg.UI
	prefs.ThemeName = "nord"
	prefs.BadgeMode = "glyph"
	if err := file.Save(prefs); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	want := cfg
	want.UI = prefs
	wantPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(wantPath, []byte(pinnedConfigFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteNonSecretFile(wantPath, want); err != nil {
		t.Fatalf("WriteNonSecretFile: %v", err)
	}
	expected, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != string(expected) {
		t.Fatalf("saved file =\n%s\nwant\n%s", saved, expected)
	}
}

func TestPreferencesFileIsolatesDefaultChannelsSlice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Path = path
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}

	file := cfg.PreferencesFile()
	cfg.Chat.DefaultChannels[0] = "mutated"

	if err := file.Save(cfg.UI); err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `default_channels = "alpha,beta"`) {
		t.Fatalf("saved config mutated DefaultChannels:\n%s", saved)
	}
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
}
