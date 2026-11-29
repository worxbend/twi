package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadAcceptsTwitchDotenvAliases(t *testing.T) {
	cfg, err := LoadEnvOnly([]string{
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
	if !reflect.DeepEqual(cfg.DefaultChannels, []string{"fileone"}) {
		t.Fatalf("channels = %#v, want fileone", cfg.DefaultChannels)
	}
	if cfg.Features.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.Features.AnimationMode)
	}
}
