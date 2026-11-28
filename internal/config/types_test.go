package config

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestTwitchConfigTokenCredentialsCopiesEveryCredential(t *testing.T) {
	cfg := TwitchConfig{
		Username:     "viewer",
		OAuthToken:   "oauth:access",
		RefreshToken: "refresh",
		ClientID:     "client",
		ClientSecret: "secret",
		RedirectURL:  "http://localhost:3000/callback",
	}

	got := cfg.TokenCredentials()

	want := twitch.TokenCredentials{
		Username:     "viewer",
		OAuthToken:   "oauth:access",
		RefreshToken: "refresh",
		ClientID:     "client",
		ClientSecret: "secret",
	}
	if got != want {
		t.Fatalf("TokenCredentials() = %+v, want %+v", got, want)
	}
}

func TestTwitchConfigTokenCredentialsOfEmptyConfigIsEmpty(t *testing.T) {
	if got := (TwitchConfig{}).TokenCredentials(); got != (twitch.TokenCredentials{}) {
		t.Fatalf("TokenCredentials() of empty config = %+v, want zero value", got)
	}
}
