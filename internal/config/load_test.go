package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/paths"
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
	if !slices.Equal(cfg.Chat.DefaultChannels, []string{"cli"}) {
		t.Fatalf("channels = %#v, want cli override", cfg.Chat.DefaultChannels)
	}
	if cfg.UI.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.UI.AnimationMode)
	}
	if cfg.UI.EnableMouse {
		t.Fatal("enable mouse = true, want file value false")
	}
}

func TestLoadMouseFeatureFromEnvAndConfigShow(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{"HOME=/home/tester", "XDG_CONFIG_HOME=/xdg", "TWI_ENABLE_MOUSE=false"}, Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.UI.EnableMouse {
		t.Fatal("EnableMouse = true, want false from env")
	}
	if !strings.Contains(cfg.RedactedString(), "enable_mouse = false") {
		t.Fatalf("redacted config missing mouse flag:\n%s", cfg.RedactedString())
	}
}

// TestLoadFileOnlyIgnoresEnvSettings pins what `twi profile set` relies on:
// environ locates the default file, but its settings are not merged.
func TestLoadFileOnlyIgnoresEnvSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	environ := []string{"XDG_CONFIG_HOME=" + dir, "HOME=" + dir, "TWI_TWITCH_USERNAME=env_user"}
	path, err := paths.FromEnviron(environ).ConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`twitch_username = "file_user"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFileOnly(environ, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != path || cfg.Twitch.Username != "file_user" {
		t.Fatalf("LoadFileOnly = (path %q, username %q), want (%q, file_user)", cfg.Path, cfg.Twitch.Username, path)
	}
}

// TestLoadResolvesDefaultPathFromEnviron pins that the default config path
// comes from the environ argument, not from the process environment.
func TestLoadResolvesDefaultPathFromEnviron(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || runtime.GOOS == "plan9" {
		t.Skip("XDG_CONFIG_HOME and HOME decide the config dir on Unix only")
	}
	dir := t.TempDir()
	cfg, err := Load([]string{"XDG_CONFIG_HOME=" + dir, "HOME=" + dir}, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.Path, dir+string(filepath.Separator)) || filepath.Base(cfg.Path) != "config.toml" {
		t.Fatalf("path = %q, want config.toml under %q", cfg.Path, dir)
	}
	if _, err := LoadEnvOnly(nil, Overrides{}); err == nil {
		t.Fatal("LoadEnvOnly(nil) resolved a default path without HOME or XDG_CONFIG_HOME")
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

// DATA-021: a value its setting cannot parse leaves the value the setting
// had before it, and an unknown mode is kept as written for its consumer to
// fall back from. Load does not fail either way.
func TestLoadKeepsFallbackForMalformedValues(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "enable_mouse = ture\nsidebar_width = abc\navatar_mode = bogus\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sources := []struct {
		name    string
		environ []string
		path    string
	}{
		{name: "file", path: path},
		{
			name:    "env",
			environ: []string{"TWI_ENABLE_MOUSE=ture", "TWI_SIDEBAR_WIDTH=abc", "TWI_AVATAR_MODE=bogus"},
			path:    filepath.Join(t.TempDir(), "missing.toml"),
		},
	}
	for _, source := range sources {
		t.Run(source.name, func(t *testing.T) {
			cfg, err := Load(source.environ, Overrides{ConfigPath: source.path})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !cfg.UI.EnableMouse || cfg.UI.SidebarWidth != 0 || cfg.UI.AvatarMode != "bogus" {
				t.Fatalf("mouse, sidebar width, avatar = %t, %d, %q; want true, 0, %q",
					cfg.UI.EnableMouse, cfg.UI.SidebarWidth, cfg.UI.AvatarMode, "bogus")
			}
		})
	}
}
