package config

import (
	"os"
	"path/filepath"
	"slices"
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
