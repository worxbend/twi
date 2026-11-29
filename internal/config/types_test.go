package config

import (
	"encoding/json"
	"fmt"
	"strings"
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

func TestConfigDefaultOutputNeverContainsSecrets(t *testing.T) {
	const access, refresh, clientSecret = "oauth:configaccessfixture", "configrefreshfixture", "configclientsecretfixture"
	cfg := Default()
	cfg.Twitch = TwitchConfig{Username: "viewer", OAuthToken: access, RefreshToken: refresh, ClientID: "client", ClientSecret: clientSecret}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal config returned error: %v", err)
	}
	outputs := map[string]string{
		"%v":   fmt.Sprintf("%v", cfg),
		"%+v":  fmt.Sprintf("%+v", cfg),
		"%#v":  fmt.Sprintf("%#v", cfg),
		"json": string(encoded),
	}
	for name, output := range outputs {
		for _, raw := range []string{access, "configaccessfixture", refresh, clientSecret} {
			if strings.Contains(output, raw) {
				t.Errorf("%s output leaked %q: %s", name, raw, output)
			}
		}
		if !strings.Contains(output, "viewer") {
			t.Errorf("%s output lost the non-secret username: %s", name, output)
		}
	}
}
