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

func TestLoginResultCredential(t *testing.T) {
	expiresAt := time.Date(2026, 7, 3, 13, 0, 0, 0, time.UTC)
	result := LoginResult{
		Identity: Identity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
		Tokens: TokenSet{
			AccessToken:  secret.NewSecret(credentialAccessFixture),
			RefreshToken: secret.NewSecret(credentialRefreshFixture),
			TokenType:    "bearer",
			Scopes:       []Scope{ScopeChatRead},
			ExpiresAt:    expiresAt,
		},
	}

	got := result.Credential("client-id")

	if got.Login != "viewer" || got.UserID != "42" || got.Client.ID != "client-id" || got.TokenType != "bearer" || !got.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("Credential() = %#v, want the login result fields", got)
	}
	if got.Access.Reveal() != credentialAccessFixture || got.Refresh.Reveal() != credentialRefreshFixture {
		t.Fatal("Credential() did not carry the tokens")
	}
	if got.Client.Secret.Present() {
		t.Fatal("Credential() invented a client secret")
	}
	if len(got.Scopes) != 1 || got.Scopes[0] != ScopeChatRead {
		t.Fatalf("Credential().Scopes = %v, want the token response scopes when validation reported none", got.Scopes)
	}

	result.Scopes = []Scope{ScopeChatEdit}
	if scopes := result.Credential("client-id").Scopes; len(scopes) != 1 || scopes[0] != ScopeChatEdit {
		t.Fatalf("Credential().Scopes = %v, want the validated scopes", scopes)
	}
}

func TestCredentialWithRotatedTokens(t *testing.T) {
	held := credentialFixture()

	rotated := held.WithRotatedTokens(RefreshResult{AccessToken: "oauth:new", RefreshToken: "refresh-new"})
	if rotated.Access != "oauth:new" || rotated.Refresh != "refresh-new" {
		t.Error("WithRotatedTokens did not take both rotated tokens")
	}
	if rotated.Client != held.Client || rotated.Login != held.Login {
		t.Errorf("WithRotatedTokens changed the identity: %#v", rotated)
	}
	if held.Access.Reveal() != credentialAccessFixture {
		t.Error("WithRotatedTokens mutated the receiver")
	}

	kept := held.WithRotatedTokens(RefreshResult{AccessToken: "oauth:new"})
	if kept.Refresh.Reveal() != credentialRefreshFixture {
		t.Error("an unrotated (empty) refresh token replaced the held one")
	}
	if unchanged := held.WithRotatedTokens(RefreshResult{}); unchanged.Access != held.Access || unchanged.Refresh != held.Refresh {
		t.Error("an empty refresh result replaced held tokens")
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
		// A public client refreshes without a secret (Twitch docs: client_secret
		// "is not required if your application's client type was set to public").
		{name: "no client secret", mutate: func(c *Credential) { c.Client.Secret = "" }, want: true},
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
