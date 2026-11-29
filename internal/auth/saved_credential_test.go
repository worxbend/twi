package auth

import (
	"reflect"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

func savedCredentialFixture() SavedCredential {
	updatedAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	return SavedCredential{
		UserID:       "42",
		Login:        "viewer",
		DisplayName:  "Viewer",
		ClientID:     "client-id",
		AccessToken:  secret.NewSecret("oauth:access-secret"),
		RefreshToken: secret.NewSecret("refresh-secret"),
		TokenType:    "bearer",
		Scopes:       []Scope{ScopeChatRead, ScopeChatEdit},
		ExpiresAt:    updatedAt.Add(time.Hour),
		UpdatedAt:    updatedAt,
	}
}

func TestSavedCredentialAuthRoundTrip(t *testing.T) {
	record := savedCredentialFixture()

	got := NewSavedCredential(record.Credential(), record.DisplayName, record.UpdatedAt)

	if !reflect.DeepEqual(got, record) {
		t.Fatalf("NewSavedCredential(record.Credential()) = %#v, want %#v", got, record)
	}
	if got.AccessToken.Reveal() != record.AccessToken.Reveal() || got.RefreshToken.Reveal() != record.RefreshToken.Reveal() {
		t.Fatal("tokens did not round-trip")
	}
}

func TestSavedCredentialLeavesClientSecretToCaller(t *testing.T) {
	credential := savedCredentialFixture().Credential()

	if credential.Login != "viewer" || credential.UserID != "42" || credential.Client.ID != "client-id" {
		t.Fatalf("Credential identity = %#v, want record fields", credential)
	}
	if credential.Access.Reveal() != "oauth:access-secret" || credential.Refresh.Reveal() != "refresh-secret" {
		t.Fatal("Credential did not carry the tokens")
	}
	if credential.Client.Secret.Present() {
		t.Fatal("Credential invented a client secret the record does not hold")
	}
}

// A refresh that reports only a new access token keeps every other saved
// value but the expiry, which belonged to the replaced token: zero (unknown)
// beats a stale time.
func TestWithRefreshedTokensKeepsWhatTwitchDidNotReport(t *testing.T) {
	t.Parallel()
	saved := savedCredentialFixture()
	refreshedAt := saved.UpdatedAt.Add(3 * time.Hour)

	got := saved.WithRefreshedTokens(RefreshResult{AccessToken: secret.NewSecret("oauth:rotated"), RefreshedAt: refreshedAt})

	want := saved
	want.AccessToken = secret.NewSecret("oauth:rotated")
	want.ExpiresAt = time.Time{}
	want.UpdatedAt = refreshedAt
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithRefreshedTokens = %+v, want %+v", got, want)
	}
	got.Scopes[0] = ScopeChatEdit
	if saved.Scopes[0] != ScopeChatRead {
		t.Fatal("WithRefreshedTokens shares its scopes with the saved record")
	}
}

func TestAccountNamesCannotEscapePrivateDirectory(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", ".", "..", "../default", "/tmp/credentials", "a.b", "a/b", "work space", "α", string(make([]byte, 65))} {
		if err := ValidateAccountName(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}
