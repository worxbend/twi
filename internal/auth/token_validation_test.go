package auth

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTokenValidationResultRepresentsCredentialStates(t *testing.T) {
	expiresAt := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		result TokenValidationResult
		valid  bool
	}{
		{
			name: "valid",
			result: TokenValidationResult{
				Status:           TokenValidationValid,
				Identity:         TokenIdentity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
				Scopes:           RequiredChatScopes(),
				ExpiresAt:        expiresAt,
				RefreshAvailable: true,
			},
			valid: true,
		},
		{
			name: "malformed",
			result: TokenValidationResult{
				Status: TokenValidationMalformed,
				Detail: "token response could not be parsed",
			},
		},
		{
			name: "expired",
			result: TokenValidationResult{
				Status:           TokenValidationExpired,
				ExpiresAt:        expiresAt.Add(-time.Hour),
				RefreshAvailable: true,
			},
		},
		{
			name: "wrong user",
			result: TokenValidationResult{
				Status:   TokenValidationWrongUser,
				Identity: TokenIdentity{Login: "other"},
			},
		},
		{
			name: "missing scope",
			result: TokenValidationResult{
				Status:        TokenValidationMissingScope,
				Scopes:        []Scope{ScopeChatRead},
				MissingScopes: []Scope{ScopeChatEdit},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.result.Valid(); got != tt.valid {
				t.Fatalf("Valid() = %t, want %t", got, tt.valid)
			}
			if tt.result.Status == "" {
				t.Fatal("status is empty")
			}
		})
	}
}

func TestRequiredIRCScopesAndMissingScopes(t *testing.T) {
	required := RequiredChatScopes()
	if !reflect.DeepEqual(required, []Scope{ScopeChatRead, ScopeChatEdit}) {
		t.Fatalf("required IRC scopes = %#v, want chat read/edit", required)
	}

	required[0] = "mutated"
	if got := RequiredChatScopes()[0]; got != ScopeChatRead {
		t.Fatalf("RequiredChatScopes allowed mutation, first scope = %q", got)
	}

	missing := MissingRequiredChatScopes([]Scope{ScopeChatEdit})
	if !reflect.DeepEqual(missing, []Scope{ScopeChatRead}) {
		t.Fatalf("missing = %#v, want chat:read", missing)
	}
}

func TestTokenCredentialsRefreshAvailable(t *testing.T) {
	if (TokenCredentials{RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}).RefreshAvailable() != true {
		t.Fatal("RefreshAvailable() = false, want true")
	}
	// A public client refreshes without a secret.
	if !(TokenCredentials{RefreshToken: "refresh", ClientID: "client"}).RefreshAvailable() {
		t.Fatal("RefreshAvailable() = false without client secret, want true")
	}
	if (TokenCredentials{RefreshToken: "refresh", ClientSecret: "secret"}).RefreshAvailable() {
		t.Fatal("RefreshAvailable() = true without client ID")
	}
	if (TokenCredentials{RefreshToken: " ", ClientID: "client", ClientSecret: "secret"}).RefreshAvailable() {
		t.Fatal("RefreshAvailable() = true with a blank refresh token")
	}
	if (TokenCredentials{RefreshToken: "refresh", ClientID: " ", ClientSecret: "secret"}).RefreshAvailable() {
		t.Fatal("RefreshAvailable() = true with a blank client ID")
	}
}

func TestTokenCredentialsAuthRoundTrip(t *testing.T) {
	credentials := TokenCredentials{Username: "viewer", OAuthToken: "oauth:access", RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}

	credential := credentials.Credential()

	if credential.Login != "viewer" || credential.Client.ID != "client" ||
		credential.Access.Reveal() != "oauth:access" || credential.Refresh.Reveal() != "refresh" || credential.Client.Secret.Reveal() != "secret" {
		t.Fatalf("Credential() = %#v, want every field carried", credential)
	}
	if got := TokenCredentialsFor(credential); got != credentials {
		t.Fatalf("TokenCredentialsFor(Credential()) = %+v, want %+v", got, credentials)
	}
}

func TestTokenCredentialsOutputNeverContainsSecrets(t *testing.T) {
	const access, refresh, clientSecret = "oauth:tokenaccessfixture", "tokenrefreshfixture", "tokenclientsecretfixture"
	credentials := TokenCredentials{Username: "viewer", OAuthToken: access, RefreshToken: refresh, ClientID: "client", ClientSecret: clientSecret}
	encoded, err := json.Marshal(credentials)
	if err != nil {
		t.Fatalf("json.Marshal credentials returned error: %v", err)
	}
	outputs := map[string]string{
		"%v":   fmt.Sprintf("%v", credentials),
		"%+v":  fmt.Sprintf("%+v", credentials),
		"%#v":  fmt.Sprintf("%#v", credentials),
		"json": string(encoded),
	}
	for name, output := range outputs {
		for _, raw := range []string{access, "tokenaccessfixture", refresh, clientSecret} {
			if strings.Contains(output, raw) {
				t.Errorf("%s output leaked %q: %s", name, raw, output)
			}
		}
		if !strings.Contains(output, "viewer") || !strings.Contains(output, "client") {
			t.Errorf("%s output lost a non-secret field: %s", name, output)
		}
	}
}

func TestTokenValidationResultDetailOrPrefersTrimmedDetail(t *testing.T) {
	tests := []struct {
		detail string
		want   string
	}{
		{"", "fallback"},
		{" \t\n", "fallback"},
		{"  token expired  ", "token expired"},
	}
	for _, tt := range tests {
		if got := (TokenValidationResult{Detail: tt.detail}).DetailOr("fallback"); got != tt.want {
			t.Errorf("DetailOr with Detail %q = %q, want %q", tt.detail, got, tt.want)
		}
	}
}
