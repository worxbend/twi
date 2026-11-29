package storage

import (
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

func TestFromAuthNeverPersistsClientSecret(t *testing.T) {
	credential := credentialFixture().Credential()
	credential.Client.Secret = secret.NewSecret("client-secret-fixture")

	data, err := MarshalCredentialFile(FromAuth(credential, "Viewer", credentialFixture().UpdatedAt))
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	if string(data) != credentialFileGolden {
		t.Fatalf("credential file with a client secret changed:\n%s", data)
	}
}

func TestCredentialRecordFromLoginResultFileBytesArePinned(t *testing.T) {
	updatedAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	record := CredentialRecordFromLoginResult(auth.LoginResult{
		Identity: auth.Identity{UserID: "42", Login: "viewer", DisplayName: "Viewer"},
		Tokens: auth.TokenSet{
			AccessToken:  secret.NewSecret("oauth:access-secret"),
			RefreshToken: secret.NewSecret("refresh-secret"),
			TokenType:    "bearer",
			Scopes:       []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
			ExpiresAt:    updatedAt.Add(time.Hour),
		},
	}, "client-id", updatedAt)

	data, err := MarshalCredentialFile(record)
	if err != nil {
		t.Fatalf("MarshalCredentialFile returned error: %v", err)
	}
	if string(data) != credentialFileGolden {
		t.Fatalf("login credential file bytes changed:\n%s\nwant:\n%s", data, credentialFileGolden)
	}
}
