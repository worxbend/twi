package storage

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// credentialFileGolden is the exact fallback credential file for
// credentialFixture. Saved logins must keep loading across releases, so the
// bytes are pinned, not just the fields.
const credentialFileGolden = `{
  "version": 1,
  "twitch": {
    "user_id": "42",
    "login": "viewer",
    "display_name": "Viewer",
    "client_id": "client-id",
    "access_token": "oauth:access-secret",
    "refresh_token": "refresh-secret",
    "token_type": "bearer",
    "scopes": [
      "chat:read",
      "chat:edit"
    ],
    "expires_at": "2026-07-03T13:00:00Z",
    "updated_at": "2026-07-03T12:00:00Z"
  }
}
`

func TestCredentialFileBytesArePinned(t *testing.T) {
	data, err := MarshalCredentialFile(credentialFixture())
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	if string(data) != credentialFileGolden {
		t.Fatalf("credential file bytes changed:\n%s\nwant:\n%s", data, credentialFileGolden)
	}
}

func TestNewSavedCredentialNeverPersistsClientSecret(t *testing.T) {
	credential := credentialFixture().Credential()
	credential.Client.Secret = secret.NewSecret("client-secret-fixture")

	data, err := MarshalCredentialFile(auth.NewSavedCredential(credential, "Viewer", credentialFixture().UpdatedAt))
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	if string(data) != credentialFileGolden {
		t.Fatalf("credential file with a client secret changed:\n%s", data)
	}
}

func TestLoginSavedCredentialFileBytesArePinned(t *testing.T) {
	updatedAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	record := auth.LoginResult{
		Identity: auth.Identity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
		Tokens: auth.TokenSet{
			AccessToken:  secret.NewSecret("oauth:access-secret"),
			RefreshToken: secret.NewSecret("refresh-secret"),
			TokenType:    "bearer",
			Scopes:       []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
			ExpiresAt:    updatedAt.Add(time.Hour),
		},
	}.SavedCredential("client-id", updatedAt)

	data, err := MarshalCredentialFile(record)
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	if string(data) != credentialFileGolden {
		t.Fatalf("login credential file bytes changed:\n%s\nwant:\n%s", data, credentialFileGolden)
	}
}

func TestLoginSavedCredentialAndRedaction(t *testing.T) {
	updatedAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	expiresAt := updatedAt.Add(time.Hour)
	record := auth.LoginResult{
		Identity: auth.Identity{
			UserID:      "42",
			Login:       "viewer",
			DisplayName: "Viewer",
		},
		Tokens: auth.TokenSet{
			AccessToken:  secret.NewSecret("oauth:access-secret"),
			RefreshToken: secret.NewSecret("refresh-secret"),
			TokenType:    "bearer",
			Scopes:       auth.RequiredChatScopes(),
			ExpiresAt:    expiresAt,
		},
	}.SavedCredential("client-id", updatedAt)

	if record.UserID != "42" || record.Login != "viewer" || record.ClientID != "client-id" {
		t.Fatalf("record identity = %#v, want login result fields", record)
	}
	if record.AccessToken.Reveal() != "oauth:access-secret" || record.RefreshToken.Reveal() != "refresh-secret" {
		t.Fatalf("record token fields were not preserved")
	}
	if !reflect.DeepEqual(record.Scopes, auth.RequiredChatScopes()) {
		t.Fatalf("scopes = %#v, want required chat scopes", record.Scopes)
	}

	formatted := fmt.Sprintf("%+v %#v", record, record)
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("json.Marshal record returned error: %v", err)
	}
	for _, output := range []string{formatted, string(encoded)} {
		for _, raw := range []string{"oauth:access-secret", "access-secret", "refresh-secret"} {
			if strings.Contains(output, raw) {
				t.Fatalf("default credential output leaked %q: %s", raw, output)
			}
		}
		if !strings.Contains(output, "redacted") {
			t.Fatalf("default credential output missing redaction marker: %s", output)
		}
	}
}
