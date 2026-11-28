package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/theme"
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

func TestRedactedStringDoesNotLeakSecrets(t *testing.T) {
	cfg := Default()
	cfg.Path = filepath.Join(t.TempDir(), "config.toml?state=path-state-secret&code=path-code-secret")
	cfg.Twitch.OAuthToken = "oauth:secret"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientSecret = "client-secret"

	output := cfg.RedactedString()

	for _, secret := range []string{"oauth:secret", "refresh-secret", "client-secret", "path-state-secret", "path-code-secret"} {
		if strings.Contains(output, secret) {
			t.Fatalf("redacted output leaked %q: %s", secret, output)
		}
	}
	if strings.Count(output, redacted) != 4 {
		t.Fatalf("redacted output = %q, want four redactions", output)
	}
}

func TestRedactedStringIncludesDebugLoggingWithoutLeakingUnsafePath(t *testing.T) {
	cfg := Default()
	cfg.Debug.Enabled = true
	cfg.Debug.LogPath = filepath.Join(t.TempDir(), "debug.log?code=debug-code-secret&client_secret=debug-client-secret")

	output := cfg.RedactedString()

	for _, want := range []string{`debug_logging = true`, `debug_log_path = "[redacted]"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("redacted output missing %q:\n%s", want, output)
		}
	}
	for _, secret := range []string{"debug-code-secret", "debug-client-secret"} {
		if strings.Contains(output, secret) {
			t.Fatalf("redacted output leaked %q:\n%s", secret, output)
		}
	}
}

func TestLoadAcceptsTwitchDotenvAliases(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{
		"TWITCH_USERNAME=alias_user",
		"TWITCH_ACCESS_TOKEN=plain-access-token",
		"TWITCH_REFRESH_TOKEN=refresh-secret",
		"TWITCH_CLIENT_ID=client-id",
		"TWITCH_CLIENT_SECRET=client-secret",
		"TWITCH_REDIRECT_URL=http://127.0.0.1:9999/alias/callback",
	}, Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Twitch.Username != "alias_user" {
		t.Fatalf("username = %q, want alias_user", cfg.Twitch.Username)
	}
	if cfg.Twitch.OAuthToken != "oauth:plain-access-token" {
		t.Fatalf("oauth token = %q, want oauth-prefixed alias token", cfg.Twitch.OAuthToken)
	}
	if cfg.Twitch.RefreshToken != "refresh-secret" {
		t.Fatalf("refresh token = %q, want refresh-secret", cfg.Twitch.RefreshToken)
	}
	if cfg.Twitch.ClientID != "client-id" {
		t.Fatalf("client id = %q, want client-id", cfg.Twitch.ClientID)
	}
	if cfg.Twitch.ClientSecret != "client-secret" {
		t.Fatalf("client secret = %q, want client-secret", cfg.Twitch.ClientSecret)
	}
	if cfg.Twitch.RedirectURL != "http://127.0.0.1:9999/alias/callback" {
		t.Fatalf("redirect url = %q, want http://127.0.0.1:9999/alias/callback", cfg.Twitch.RedirectURL)
	}
}

func TestCanonicalEnvOverridesTwitchDotenvAliases(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{
		"TWITCH_USERNAME=alias_user",
		"TWITCH_ACCESS_TOKEN=alias-token",
		"TWITCH_REFRESH_TOKEN=alias-refresh",
		"TWITCH_CLIENT_ID=alias-client-id",
		"TWITCH_CLIENT_SECRET=alias-client-secret",
		"TWITCH_REDIRECT_URL=http://127.0.0.1:9999/alias/callback",
		"TWI_TWITCH_USERNAME=canonical_user",
		"TWI_TWITCH_OAUTH_TOKEN=oauth:canonical-token",
		"TWI_TWITCH_REFRESH_TOKEN=canonical-refresh",
		"TWI_TWITCH_CLIENT_ID=canonical-client-id",
		"TWI_TWITCH_CLIENT_SECRET=canonical-client-secret",
		"TWI_TWITCH_REDIRECT_URL=http://127.0.0.1:9999/canonical/callback",
	}, Overrides{})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Twitch.Username != "canonical_user" {
		t.Fatalf("username = %q, want canonical_user", cfg.Twitch.Username)
	}
	if cfg.Twitch.OAuthToken != "oauth:canonical-token" {
		t.Fatalf("oauth token = %q, want canonical token", cfg.Twitch.OAuthToken)
	}
	if cfg.Twitch.RefreshToken != "canonical-refresh" {
		t.Fatalf("refresh token = %q, want canonical-refresh", cfg.Twitch.RefreshToken)
	}
	if cfg.Twitch.ClientID != "canonical-client-id" {
		t.Fatalf("client id = %q, want canonical-client-id", cfg.Twitch.ClientID)
	}
	if cfg.Twitch.ClientSecret != "canonical-client-secret" {
		t.Fatalf("client secret = %q, want canonical-client-secret", cfg.Twitch.ClientSecret)
	}
	if cfg.Twitch.RedirectURL != "http://127.0.0.1:9999/canonical/callback" {
		t.Fatalf("redirect url = %q, want http://127.0.0.1:9999/canonical/callback", cfg.Twitch.RedirectURL)
	}
}

func TestLoadIgnoresEmptyEnvValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`twitch_username = "file_user"`,
		`twitch_client_id = "file-client-id"`,
		`default_channels = "fileone"`,
		`animation_mode = "reduced"`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load([]string{
		"TWI_TWITCH_USERNAME=",
		"TWI_TWITCH_CLIENT_ID=",
		"TWI_DEFAULT_CHANNELS=",
		"TWI_ANIMATION_MODE=",
	}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Twitch.Username != "file_user" {
		t.Fatalf("username = %q, want file_user", cfg.Twitch.Username)
	}
	if cfg.Twitch.ClientID != "file-client-id" {
		t.Fatalf("client ID = %q, want file-client-id", cfg.Twitch.ClientID)
	}
	if !reflect.DeepEqual(cfg.DefaultChannels, []string{"fileone"}) {
		t.Fatalf("channels = %#v, want fileone", cfg.DefaultChannels)
	}
	if cfg.Features.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.Features.AnimationMode)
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

func TestRedactedStringRedirectURLNotTreatedAsSecret(t *testing.T) {
	cfg := Default()
	cfg.Twitch.RedirectURL = "http://127.0.0.1:9999/custom/callback"
	if got := cfg.RedactedString(); !strings.Contains(got, `twitch_redirect_url = "http://127.0.0.1:9999/custom/callback"`) {
		t.Fatalf("RedactedString() = %q, want plain redirect URL", got)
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

func TestDefaultCacheDirUsesPlatformCacheDir(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("XDG cache-dir checks are Unix-specific")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)

	got, err := DefaultCacheDir()
	if err != nil {
		t.Fatalf("DefaultCacheDir returned error: %v", err)
	}
	want := filepath.Join(dir, "twi")
	if got != want {
		t.Fatalf("DefaultCacheDir = %q, want %q", got, want)
	}
}

func TestChannelsListWithSpaceAfterCommaDropsTheHash(t *testing.T) {
	// Regression: `channels = alpha, #beta` is the natural way to write a list,
	// but splitting on commas leaves " #beta" with a leading space. This package
	// used to trim the "#" before the whitespace, so the "#" survived and the
	// channel picker showed "#beta" while every other layer called it "beta".
	got := splitList("alpha, #beta, #Gamma ,, delta")
	want := []string{"alpha", "beta", "Gamma", "delta"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitList = %q, want %q", got, want)
	}
}

func TestLoadStripsInlineCommentsOutsideQuotes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`theme_name = "nord" # dark theme`,
		`twitch_username = "file_user" # the login`,
		`default_channels = "#beta" # hash is data inside quotes`,
		`animation_mode = reduced # unquoted value`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Features.ThemeName != "nord" {
		t.Fatalf("theme name = %q, want nord", cfg.Features.ThemeName)
	}
	if cfg.Twitch.Username != "file_user" {
		t.Fatalf("username = %q, want file_user", cfg.Twitch.Username)
	}
	if !reflect.DeepEqual(cfg.DefaultChannels, []string{"beta"}) {
		t.Fatalf("channels = %#v, want [beta]", cfg.DefaultChannels)
	}
	if cfg.Features.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.Features.AnimationMode)
	}
}

func TestLoadSkipsSectionHeaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`[twitch]`,
		`twitch_username = "file_user"`,
		``,
		`[features] # sections are ignored, keys stay flat`,
		`animation_mode = "reduced"`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != "file_user" {
		t.Fatalf("username = %q, want file_user", cfg.Twitch.Username)
	}
	if cfg.Features.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.Features.AnimationMode)
	}
}

func TestLoadBracketListKeepsQuotedCommasTogether(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := `default_channels = ["a, b", "c"]` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a, b", "c"}; !reflect.DeepEqual(cfg.DefaultChannels, want) {
		t.Fatalf("channels = %#v, want %#v", cfg.DefaultChannels, want)
	}
}

func TestTrimValueRemovesOneQuotePairOnly(t *testing.T) {
	if got := trimValue(`'"value"'`); got != `"value"` {
		t.Fatalf("trimValue = %q, want %q", got, `"value"`)
	}
	if got := trimValue(`["a", "b"]`); got != `"a", "b"` {
		t.Fatalf("trimValue = %q, want list items to keep their quotes", got)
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

// Regression: quote writes values with strconv.Quote, so a value containing an
// escaped quote before a "#" lands in the file as `"a\" # still value"`. The
// inline-comment stripper used to close the quote at the escaped `\"` and cut
// the value at the real "#", corrupting it on every rewrite.
func TestLoadKeepsEscapedQuoteBeforeHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	username := `a" # still value`
	content := "twitch_username = " + strconv.Quote(username) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != username {
		t.Fatalf("Username = %q, want %q", cfg.Twitch.Username, username)
	}
}

func TestSplitListKeepsEscapedQuoteAndCommaInsideQuotes(t *testing.T) {
	got := splitList(`"a\",b", c`)
	want := []string{`a",b`, "c"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitList = %q, want %q", got, want)
	}
}

// writeConfigFileWithMode writes content to dir/config.toml and sets its
// mode explicitly, so the result does not depend on the test's umask.
func writeConfigFileWithMode(t *testing.T, dir, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// SEC-004: a hand-written config.toml is usually created 0644, which exposes
// any credential in it to every local user. Load warns, and never fails, so
// an existing setup keeps working while it is told how to fix the mode.
func TestLoadWarnsWhenConfigWithCredentialsIsGroupOrOtherReadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		environ []string
		warns   bool
	}{
		{name: "world-readable client secret", content: `twitch_client_secret = "file-secret"`, mode: 0o644, warns: true},
		{name: "group-readable oauth token", content: `twitch_oauth_token = "file-token"`, mode: 0o640, warns: true},
		{name: "other-readable refresh token", content: `twitch_refresh_token = "file-refresh"`, mode: 0o604, warns: true},
		{name: "private client secret", content: `twitch_client_secret = "file-secret"`, mode: 0o600},
		{name: "world-readable without credentials", content: `default_channels = "alpha"`, mode: 0o644},
		{name: "world-readable empty secret", content: `twitch_client_secret = ""`, mode: 0o644},
		{
			name: "credential from the environment only", content: `default_channels = "alpha"`, mode: 0o644,
			environ: []string{"TWI_TWITCH_CLIENT_SECRET=env-secret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFileWithMode(t, t.TempDir(), tt.content, tt.mode)

			cfg, err := Load(tt.environ, Overrides{ConfigPath: path})
			if err != nil {
				t.Fatalf("Load returned error: %v", err)
			}

			var want []string
			if tt.warns {
				want = []string{"config file " + path + " holds credentials but is readable by group/other; run: chmod 600 " + path}
			}
			if !slices.Equal(cfg.Warnings, want) {
				t.Fatalf("Warnings = %q, want %q", cfg.Warnings, want)
			}
		})
	}
}

func TestLoadConfigModeWarningRedactsCredentialShapedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	dir := filepath.Join(t.TempDir(), "access_token=leaked")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeConfigFileWithMode(t, dir, `twitch_client_secret = "file-secret"`, 0o644)

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if len(cfg.Warnings) != 1 {
		t.Fatalf("Warnings = %q, want one", cfg.Warnings)
	}
	if strings.Contains(cfg.Warnings[0], "leaked") || !strings.Contains(cfg.Warnings[0], redacted) {
		t.Fatalf("warning = %q, want the path redacted", cfg.Warnings[0])
	}
}
