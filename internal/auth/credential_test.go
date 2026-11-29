package auth

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

const (
	credentialAccessFixture  = "oauth:credentialaccessfixture"
	credentialRefreshFixture = "credentialrefreshfixture"
	credentialClientFixture  = "credentialclientsecretfixture"
)

func credentialFixture() Credential {
	return Credential{
		Login:     "viewer",
		UserID:    "42",
		Client:    ClientApp{ID: "client-id", Secret: secret.NewSecret(credentialClientFixture)},
		Access:    secret.NewSecret(credentialAccessFixture),
		Refresh:   secret.NewSecret(credentialRefreshFixture),
		TokenType: "bearer",
		Scopes:    RequiredChatScopes(),
		ExpiresAt: time.Date(2026, 7, 3, 13, 0, 0, 0, time.UTC),
	}
}

func credentialFixtureSecrets() []string {
	return []string{credentialAccessFixture, "credentialaccessfixture", credentialRefreshFixture, credentialClientFixture}
}

func TestCredentialDefaultOutputNeverContainsSecrets(t *testing.T) {
	credential := credentialFixture()
	encoded, err := json.Marshal(credential)
	if err != nil {
		t.Fatalf("json.Marshal credential returned error: %v", err)
	}
	outputs := map[string]string{
		"%v":   fmt.Sprintf("%v", credential),
		"%+v":  fmt.Sprintf("%+v", credential),
		"%#v":  fmt.Sprintf("%#v", credential),
		"json": string(encoded),
	}
	for name, output := range outputs {
		for _, raw := range credentialFixtureSecrets() {
			if strings.Contains(output, raw) {
				t.Errorf("%s output leaked %q: %s", name, raw, output)
			}
		}
		if !strings.Contains(output, "viewer") {
			t.Errorf("%s output lost the non-secret login: %s", name, output)
		}
	}
}

func TestCredentialRedactorHidesEverySecret(t *testing.T) {
	text := "access " + credentialAccessFixture + " refresh " + credentialRefreshFixture + " client " + credentialClientFixture
	got := credentialFixture().Redactor().Redact(text)
	for _, raw := range credentialFixtureSecrets() {
		if strings.Contains(got, raw) {
			t.Errorf("redacted text still contains %q: %s", raw, got)
		}
	}
}

func TestCredentialCanRefresh(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Credential)
		want   bool
	}{
		{name: "complete", mutate: func(*Credential) {}, want: true},
		{name: "no refresh token", mutate: func(c *Credential) { c.Refresh = "" }, want: false},
		{name: "blank refresh token", mutate: func(c *Credential) { c.Refresh = " " }, want: false},
		{name: "no client id", mutate: func(c *Credential) { c.Client.ID = " " }, want: false},
		{name: "no client secret", mutate: func(c *Credential) { c.Client.Secret = "" }, want: false},
		{name: "no access token", mutate: func(c *Credential) { c.Access = "" }, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			credential := credentialFixture()
			tt.mutate(&credential)
			if got := credential.CanRefresh(); got != tt.want {
				t.Fatalf("CanRefresh() = %v, want %v", got, tt.want)
			}
		})
	}
}
