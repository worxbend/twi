package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`twitch_username = "file_user"`,
		`twitch_oauth_token = "file_token"`,
		`default_channels = "fileone,filetwo"`,
		`animation_mode = "reduced"`,
		`enable_mouse = "false"`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load([]string{
		"TWI_TWITCH_USERNAME=env_user",
		"TWI_DEFAULT_CHANNELS=envone,envtwo",
	}, Overrides{
		ConfigPath: path,
		Channels:   []string{"cli"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Twitch.Username != "env_user" {
		t.Fatalf("username = %q, want env_user", cfg.Twitch.Username)
	}
	if cfg.Twitch.OAuthToken != "file_token" {
		t.Fatalf("token = %q, want file_token", cfg.Twitch.OAuthToken)
	}
	if !reflect.DeepEqual(cfg.DefaultChannels, []string{"cli"}) {
		t.Fatalf("channels = %#v, want cli override", cfg.DefaultChannels)
	}
	if cfg.Features.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.Features.AnimationMode)
	}
	if cfg.Features.EnableMouse {
		t.Fatal("enable mouse = true, want file value false")
	}
}

func TestLoadMouseFeatureFromEnvAndConfigShow(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{"TWI_ENABLE_MOUSE=false"}, Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Features.EnableMouse {
		t.Fatal("EnableMouse = true, want false from env")
	}
	if !strings.Contains(cfg.RedactedString(), "enable_mouse = false") {
		t.Fatalf("redacted config missing mouse flag:\n%s", cfg.RedactedString())
	}
}

func TestLoadDebugLoggingFromFileEnvAndOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`debug_logging = false`,
		`debug_log_path = "/tmp/file-debug.log"`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load([]string{
		"TWI_DEBUG_LOG=true",
		"TWI_DEBUG_LOG_PATH=/tmp/env-debug.log",
	}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Debug.Enabled {
		t.Fatal("Debug.Enabled = false, want env override true")
	}
	if cfg.Debug.LogPath != "/tmp/env-debug.log" {
		t.Fatalf("Debug.LogPath = %q, want env path", cfg.Debug.LogPath)
	}

	cfg, err = Load([]string{
		"TWI_DEBUG_LOG=true",
		"TWI_DEBUG_LOG_PATH=/tmp/env-debug.log",
	}, Overrides{
		ConfigPath:      path,
		DebugLogSet:     true,
		DebugLogEnabled: false,
		DebugLogPath:    "/tmp/cli-debug.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Debug.Enabled {
		t.Fatal("Debug.Enabled = true, want CLI override false")
	}
	if cfg.Debug.LogPath != "/tmp/cli-debug.log" {
		t.Fatalf("Debug.LogPath = %q, want CLI path", cfg.Debug.LogPath)
	}
}

func TestLoadEnvOnlySkipsConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(path, []byte("not a key value line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadEnvOnly([]string{"TWI_TWITCH_USERNAME=env_user"}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != path {
		t.Fatalf("path = %q, want %q", cfg.Path, path)
	}
	if cfg.Twitch.Username != "env_user" {
		t.Fatalf("username = %q, want env_user", cfg.Twitch.Username)
	}
}

func TestLoadRedirectURLFromFileAndEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := `twitch_redirect_url = "http://127.0.0.1:9999/file/callback"` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Twitch.RedirectURL, "http://127.0.0.1:9999/file/callback"; got != want {
		t.Fatalf("RedirectURL from file = %q, want %q", got, want)
	}

	cfg, err = Load([]string{"TWI_TWITCH_REDIRECT_URL=http://127.0.0.1:8888/env/callback"}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Twitch.RedirectURL, "http://127.0.0.1:8888/env/callback"; got != want {
		t.Fatalf("RedirectURL from env override = %q, want %q", got, want)
	}
}
