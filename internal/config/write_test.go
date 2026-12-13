package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

func TestWriteNonSecretFileCreatesConfigWithoutSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twi", "config.toml")
	cfg := Default()
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = "oauth:token-private"
	cfg.Twitch.RefreshToken = "refresh-private"
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.ClientSecret = "client-private"
	cfg.Chat.DefaultChannels = []string{"one", "#two"}
	cfg.UI.EnableMouse = false
	cfg.UI.AvatarMode = "off"
	cfg.UI.AnimationMode = "reduced"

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
	cfg.UI.ThemeName = "custom"
	cfg.UI.ThemeCustom = ThemeColors{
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
	cfg.UI.StreamStatusMode = "off"
	cfg.UI.EmoteAutocompleteMode = "off"

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile returned error: %v", err)
	}

	loaded, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if loaded.UI.ThemeName != "custom" {
		t.Fatalf("ThemeName = %q, want %q", loaded.UI.ThemeName, "custom")
	}
	if loaded.UI.ThemeCustom != cfg.UI.ThemeCustom {
		t.Fatalf("ThemeCustom = %+v, want %+v", loaded.UI.ThemeCustom, cfg.UI.ThemeCustom)
	}
	if loaded.UI.StreamStatusMode != "off" {
		t.Fatalf("StreamStatusMode = %q, want %q", loaded.UI.StreamStatusMode, "off")
	}
	if loaded.UI.EmoteAutocompleteMode != "off" {
		t.Fatalf("EmoteAutocompleteMode = %q, want %q", loaded.UI.EmoteAutocompleteMode, "off")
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
	cfg.Chat.DefaultChannels = []string{"newchan"}
	cfg.UI.EnableMouse = false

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

func TestWriteNonSecretFileRejectsSymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink check")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "target.toml")
	original := []byte("twitch_username = \"keep\"\n")
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	err := WriteNonSecretFile(link, Default())
	if !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("WriteNonSecretFile(symlink) = %v, want privatefs.ErrInsecure", err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced or missing: info=%v err=%v", info, err)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("target modified: got=%q err=%v", got, err)
	}
}

func TestWriteNonSecretFileRejectsOversizedExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	oversized := bytes.Repeat([]byte("a"), maxConfigFileBytes+1)
	if err := os.WriteFile(path, oversized, 0o600); err != nil {
		t.Fatal(err)
	}

	err := WriteNonSecretFile(path, Default())
	if !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("WriteNonSecretFile(oversized) = %v, want privatefs.ErrTooLarge", err)
	}
}

func TestWriteNonSecretFileRepeatedSavesAreStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	cfg.Twitch.Username = "viewer"

	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("first WriteNonSecretFile: %v", err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := WriteNonSecretFile(path, cfg); err != nil {
			t.Fatalf("save %d WriteNonSecretFile: %v", i+2, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(first) {
			t.Fatalf("save %d changed file:\nfirst:\n%q\ngot:\n%q", i+2, string(first), string(got))
		}
		if strings.HasSuffix(string(got), "\n\n") {
			t.Fatalf("save %d appended extra blank line:\n%q", i+2, string(got))
		}
	}

	// Partial file that already ends with a blank line should not get a second blank separator.
	partial := filepath.Join(t.TempDir(), "partial.toml")
	if err := os.WriteFile(partial, []byte("# header\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteNonSecretFile(partial, cfg); err != nil {
		t.Fatalf("partial WriteNonSecretFile: %v", err)
	}
	gotPartial, err := os.ReadFile(partial)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gotPartial), "# header\n\n\n") {
		t.Fatalf("partial save doubled blank separator:\n%q", string(gotPartial))
	}
}

func TestWriteNonSecretFilePreservesLongLinesUnderMaxConfigSize(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	longComment := "# " + strings.Repeat("z", 128*1024)
	content := longComment + "\n" + `twitch_username = "old_user"` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	cfg.Twitch.Username = "new_user"
	if err := WriteNonSecretFile(path, cfg); err != nil {
		t.Fatalf("WriteNonSecretFile with 128 KiB line = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	output := string(data)
	if !strings.Contains(output, longComment) || !strings.Contains(output, `twitch_username = "new_user"`) {
		t.Fatalf("rewritten config did not preserve long line and updated username")
	}
}
