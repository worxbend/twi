package config

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadAcceptsTwitchDotenvAliases(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{
		"HOME=/home/tester",
		"XDG_CONFIG_HOME=/xdg",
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
		"HOME=/home/tester",
		"XDG_CONFIG_HOME=/xdg",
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
	if !slices.Equal(cfg.Chat.DefaultChannels, []string{"fileone"}) {
		t.Fatalf("channels = %#v, want fileone", cfg.Chat.DefaultChannels)
	}
	if cfg.UI.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.UI.AnimationMode)
	}
}

// DATA-031: EnvNamesFor is what doctor builds its advice from, so it names
// the modern variable first and the legacy alias second, and nothing for a
// key config does not read.
func TestEnvNamesFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		key  string
		want []string
	}{
		{key: "twitch_oauth_token", want: []string{"TWI_TWITCH_OAUTH_TOKEN", "TWITCH_ACCESS_TOKEN"}},
		{key: "twitch_refresh_token", want: []string{"TWI_TWITCH_REFRESH_TOKEN", "TWITCH_REFRESH_TOKEN"}},
		{key: "enable_mouse", want: []string{"TWI_ENABLE_MOUSE"}},
		{key: "debug_logging", want: []string{"TWI_DEBUG_LOG"}},
		{key: "no_such_setting", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			// A key config does not read names nothing: nil, not empty.
			if got := EnvNamesFor(tt.key); !slices.Equal(got, tt.want) || (got == nil) != (tt.want == nil) {
				t.Fatalf("EnvNamesFor(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

// EnvironmentNames is what `twi --help` lists, so it names every variable
// applyEnv reads, each once: a setting added to the table appears in help
// without a second list to update.
func TestEnvironmentNamesListsEverySettingAndAlias(t *testing.T) {
	t.Parallel()
	names := EnvironmentNames()
	want := make([]string, 0, len(settings)+len(legacyEnvAliases))
	for _, s := range settings {
		want = append(want, s.env)
	}
	want = append(want, slices.Collect(maps.Keys(legacyEnvAliases))...)
	if got, want := slices.Sorted(slices.Values(names)), slices.Sorted(slices.Values(want)); !slices.Equal(got, want) {
		t.Fatalf("EnvironmentNames = %q, want each of %q once", got, want)
	}
	// Help groups the TWI_TWITCH_ settings, then their legacy aliases, then
	// the rest, each in table order.
	head := []string{
		"TWI_TWITCH_USERNAME", "TWI_TWITCH_OAUTH_TOKEN", "TWI_TWITCH_REFRESH_TOKEN",
		"TWI_TWITCH_CLIENT_ID", "TWI_TWITCH_CLIENT_SECRET", "TWI_TWITCH_REDIRECT_URL",
		"TWITCH_USERNAME", "TWITCH_ACCESS_TOKEN", "TWITCH_REFRESH_TOKEN",
		"TWITCH_CLIENT_ID", "TWITCH_CLIENT_SECRET", "TWITCH_REDIRECT_URL",
		"TWI_DEFAULT_CHANNELS",
	}
	if got := names[:min(len(names), len(head))]; !slices.Equal(got, head) {
		t.Fatalf("EnvironmentNames starts %q, want %q", got, head)
	}
	if last := names[len(names)-1]; last != "TWI_DEBUG_LOG_PATH" {
		t.Fatalf("EnvironmentNames ends with %q, want TWI_DEBUG_LOG_PATH", last)
	}
}

// Every legacy alias sets a setting the table has; applyEnv looks it up
// without checking.
func TestLegacyEnvAliasesNameKnownSettings(t *testing.T) {
	t.Parallel()
	for name, alias := range legacyEnvAliases {
		if _, ok := settingsByKey[alias.key]; !ok {
			t.Errorf("legacy alias %s sets unknown setting %q", name, alias.key)
		}
	}
}
