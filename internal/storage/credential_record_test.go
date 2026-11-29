package storage

import (
	"reflect"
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

func TestCredentialRecordAuthRoundTrip(t *testing.T) {
	record := credentialFixture()

	got := FromAuth(record.ToAuth(), record.DisplayName, record.UpdatedAt)

	if !reflect.DeepEqual(got, record) {
		t.Fatalf("FromAuth(ToAuth(record)) = %#v, want %#v", got, record)
	}
	if got.AccessToken.Reveal() != record.AccessToken.Reveal() || got.RefreshToken.Reveal() != record.RefreshToken.Reveal() {
		t.Fatal("tokens did not round-trip")
	}
}

func TestCredentialRecordToAuthLeavesClientSecretToCaller(t *testing.T) {
	credential := credentialFixture().ToAuth()

	if credential.Login != "viewer" || credential.UserID != "42" || credential.Client.ID != "client-id" {
		t.Fatalf("ToAuth identity = %#v, want record fields", credential)
	}
	if credential.Access.Reveal() != "oauth:access-secret" || credential.Refresh.Reveal() != "refresh-secret" {
		t.Fatal("ToAuth did not carry the tokens")
	}
	if credential.Client.Secret.Present() {
		t.Fatal("ToAuth invented a client secret the record does not hold")
	}
}

func TestFromAuthNeverPersistsClientSecret(t *testing.T) {
	credential := credentialFixture().ToAuth()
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

// A refresh that reports only a new access token keeps every other saved
// value but the expiry, which belonged to the replaced token: zero (unknown)
// beats a stale time.
func TestWithRefreshedTokensKeepsWhatTwitchDidNotReport(t *testing.T) {
	t.Parallel()
	saved := credentialFixture()
	refreshedAt := saved.UpdatedAt.Add(3 * time.Hour)

	got := saved.WithRefreshedTokens(auth.RefreshResult{AccessToken: secret.NewSecret("oauth:rotated"), RefreshedAt: refreshedAt})

	want := saved
	want.AccessToken = secret.NewSecret("oauth:rotated")
	want.ExpiresAt = time.Time{}
	want.UpdatedAt = refreshedAt
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithRefreshedTokens = %+v, want %+v", got, want)
	}
	got.Scopes[0] = auth.ScopeChatEdit
	if saved.Scopes[0] != auth.ScopeChatRead {
		t.Fatal("WithRefreshedTokens shares its scopes with the saved record")
	}
}
