package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/theme"
)

func TestWriteNonSecretFileCreatesConfigWithoutSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "config.toml")
	cfg := Default()
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:token-private"
	cfg.Twitch.RefreshToken = "refresh-private"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-private"
	cfg.DefaultChannels = []string{"one", "#two"}
	cfg.Features.EnableMouse = false
	cfg.Features.AvatarMode = "off"
	cfg.Features.AnimationMode = "reduced"

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile returned error: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	output := string(data)
	for _, want := range []string{
		`twitch_username = "viewer"`,
		`twitch_client_id = "client-id"`,
		`default_channels = "one,two"`,
		`enable_mouse = false`,
		`avatar_mode = "off"`,
		`animation_mode = "reduced"`,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("written config missing %q:\n%s", want, output)
		}
	}
	for _, forbidden := range []string{"oauth:token-private", "refresh-private", "client-private", "twitch_oauth_token", "twitch_refresh_token", "twitch_client_secret"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("written config leaked %q:\n%s", forbidden, output)
		}
	}
}

func TestWriteNonSecretFileRoundTripsRedirectURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Twitch.RedirectURL = "http://127.0.0.1:9999/custom/callback"

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile error = %v", err)
	}
	loaded, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Twitch.RedirectURL != cfg.Twitch.RedirectURL {
		t.Fatalf("RedirectURL after round-trip = %q, want %q", loaded.Twitch.RedirectURL, cfg.Twitch.RedirectURL)
	}
}

func TestWriteNonSecretFileRoundTripsThemeAndFeatureKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "config.toml")
	cfg := Default()
	cfg.Features.ThemeName = "custom"
	cfg.Features.ThemeCustom = theme.Palette{
		Background: "#010101",
		Foreground: "#fefefe",
		Accent:     "#abcdef",
		Muted:      "#222222",
		Border:     "#333333",
		Surface:    "#444444",
		Warning:    "#555555",
		Error:      "#666666",
		Success:    "#777777",
	}
	cfg.Features.StreamStatusMode = "off"
	cfg.Features.EmoteAutocompleteMode = "off"

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile returned error: %v", err)
	}

	loaded, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if loaded.Features.ThemeName != "custom" {
		t.Fatalf("ThemeName = %q, want %q", loaded.Features.ThemeName, "custom")
	}
	if loaded.Features.ThemeCustom != cfg.Features.ThemeCustom {
		t.Fatalf("ThemeCustom = %+v, want %+v", loaded.Features.ThemeCustom, cfg.Features.ThemeCustom)
	}
	if loaded.Features.StreamStatusMode != "off" {
		t.Fatalf("StreamStatusMode = %q, want %q", loaded.Features.StreamStatusMode, "off")
	}
	if loaded.Features.EmoteAutocompleteMode != "off" {
		t.Fatalf("EmoteAutocompleteMode = %q, want %q", loaded.Features.EmoteAutocompleteMode, "off")
	}
}

func TestWriteNonSecretFileUpdatesAllowedKeysAndPreservesExistingSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := strings.Join([]string{
		"# keep this comment",
		`twitch_username = "old_viewer"`,
		`twitch_oauth_token = "oauth:existing-private"`,
		`twitch_refresh_token = "refresh-existing-private"`,
		`twitch_client_secret = "client-existing-private"`,
		`unknown_key = "kept"`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.Twitch.Username = "new_viewer"
	cfg.Twitch.OAuthToken = "oauth:new-private"
	cfg.Twitch.RefreshToken = "refresh-new-private"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-new-private"
	cfg.DefaultChannels = []string{"newchan"}
	cfg.Features.EnableMouse = false

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile returned error: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	output := string(data)
	for _, want := range []string{
		"# keep this comment",
		`twitch_username = "new_viewer"`,
		`twitch_oauth_token = "oauth:existing-private"`,
		`twitch_refresh_token = "refresh-existing-private"`,
		`twitch_client_secret = "client-existing-private"`,
		`unknown_key = "kept"`,
		`twitch_client_id = "client-id"`,
		`default_channels = "newchan"`,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("updated config missing %q:\n%s", want, output)
		}
	}
	for _, forbidden := range []string{"oauth:new-private", "refresh-new-private", "client-new-private"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("updated config wrote new secret %q:\n%s", forbidden, output)
		}
	}
}

func TestWriteNonSecretFileRoundTripsEscapedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Twitch.Username = `say "hi" \o/`
	cfg.Twitch.ClientID = `C:\app\client`

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile error = %v", err)
	}
	loaded, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Twitch.Username != cfg.Twitch.Username {
		t.Fatalf("Username after round-trip = %q, want %q", loaded.Twitch.Username, cfg.Twitch.Username)
	}
	if loaded.Twitch.ClientID != cfg.Twitch.ClientID {
		t.Fatalf("ClientID after round-trip = %q, want %q", loaded.Twitch.ClientID, cfg.Twitch.ClientID)
	}
}

func TestWriteNonSecretFileLeavesOnlyAPrivateFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "twi")
	path := filepath.Join(dir, "config.toml")
	for range 2 {
		if err := WriteNonSecretFile(path, Default()); err != nil {
			t.Fatalf("WriteNonSecretFile returned error: %v", err)
		}
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode = %v, %v; want 0600", info.Mode(), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("config directory holds %d entries (%v), want only the config file", len(entries), err)
	}
}
