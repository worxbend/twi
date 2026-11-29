package credentials

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// The saved record never holds a client secret, so the configured one rides
// along; the saved access token is normalized to the IRC form.
func TestReloadSavedReturnsRuntimeCredentials(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())

	got, err := ReloadSaved(context.Background(), store, "configured-secret")

	want := auth.TokenCredentials{
		Username:     "saved",
		OAuthToken:   "oauth:saved-access",
		RefreshToken: "saved-refresh",
		ClientID:     "saved-client",
		ClientSecret: "configured-secret",
	}
	if err != nil || got != want {
		t.Fatalf("ReloadSaved = %+v, %v; want %+v", got, err, want)
	}
}

// PersistRotation rotates both tokens and keeps the saved identity.
func TestPersistRotationKeepsTheSavedIdentity(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())

	err := PersistRotation(context.Background(), store, "oauth:saved-access", auth.RefreshResult{AccessToken: "oauth:rotated-access", RefreshToken: "rotated-refresh"})

	saved, ok, loadErr := store.LoadCredentials(context.Background())
	if err != nil || loadErr != nil || !ok {
		t.Fatalf("PersistRotation = %v; load ok %t, %v", err, ok, loadErr)
	}
	if saved.AccessToken != "oauth:rotated-access" || saved.RefreshToken != "rotated-refresh" {
		t.Error("saved record does not hold the rotated tokens")
	}
	if saved.Login != "saved" || saved.ClientID != "saved-client" {
		t.Errorf("saved identity = (%q, %q), want the stored (saved, saved-client)", saved.Login, saved.ClientID)
	}
}

// PersistRotation saves only over the token the refresh replaced. A record
// another writer changed meanwhile (a login of another account, another
// session's rotation) is left as it is, and the conflict is reported.
func TestPersistRotationRefusesARecordChangedSinceTheRefresh(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	other := savedRecord()
	other.Login, other.AccessToken, other.RefreshToken = "other", "other-access", "other-refresh"
	store.SetCredentials(other)

	err := PersistRotation(context.Background(), store, "oauth:saved-access", auth.RefreshResult{AccessToken: "oauth:rotated-access", RefreshToken: "rotated-refresh"})

	if !errors.Is(err, auth.ErrSavedCredentialsChanged) {
		t.Fatalf("PersistRotation = %v, want %v", err, auth.ErrSavedCredentialsChanged)
	}
	if saves := store.SavedRecords(); len(saves) != 0 {
		t.Fatalf("PersistRotation saved %d records over another writer's", len(saves))
	}
}

// The replaced token matches the saved one in either spelling: the store
// may hold it bare, the session holds it in IRC form.
func TestPersistRotationMatchesTheReplacedTokenInEitherForm(t *testing.T) {
	t.Parallel()
	for _, replaced := range []secret.Secret{"saved-access", "oauth:saved-access"} {
		store := storagetest.NewMemoryCredentialStore()
		store.SetCredentials(savedRecord())

		if err := PersistRotation(context.Background(), store, replaced, auth.RefreshResult{AccessToken: "oauth:rotated-access"}); err != nil {
			t.Fatalf("PersistRotation(replaced %q) = %v, want saved", replaced.Reveal(), err)
		}
	}
}

// A record that vanished mid-session is an error for both directions; a
// rotation never recreates a deleted login.
func TestRotationRefusesAMissingRecord(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()

	_, reloadErr := ReloadSaved(context.Background(), store, "")
	persistErr := PersistRotation(context.Background(), store, "oauth:saved-access", auth.RefreshResult{AccessToken: "oauth:rotated"})

	if !errors.Is(reloadErr, errSavedCredentialsGone) || !errors.Is(persistErr, errSavedCredentialsGone) {
		t.Fatalf("ReloadSaved = %v, PersistRotation = %v; want both %v", reloadErr, persistErr, errSavedCredentialsGone)
	}
	if saves := store.SavedRecords(); len(saves) != 0 {
		t.Fatalf("PersistRotation saved %d records into an empty store", len(saves))
	}
}

// SEC-012: a persisted refresh stamps the record with the rotation's expiry,
// token type, scopes and time, so `twi account show` and doctor stop
// reporting the replaced token's expiry. Twitch omits a refresh token it did
// not rotate; the saved one stays.
func TestPersistRotationStampsExpiryAndUpdateTime(t *testing.T) {
	t.Parallel()
	saved := savedRecord()
	saved.TokenType = "old-type"
	saved.Scopes = []auth.Scope{auth.ScopeChatRead}
	saved.ExpiresAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	saved.UpdatedAt = saved.ExpiresAt
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(saved)
	refreshedAt := time.Date(2026, 11, 29, 12, 0, 0, 0, time.FixedZone("CET", 3600))
	rotation := auth.RefreshResult{
		AccessToken: "oauth:rotated-access", TokenType: "bearer",
		Scopes:    []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		ExpiresAt: refreshedAt.Add(4 * time.Hour), RefreshedAt: refreshedAt,
	}

	err := PersistRotation(context.Background(), store, "oauth:saved-access", rotation)

	got, _, loadErr := store.LoadCredentials(context.Background())
	if err != nil || loadErr != nil {
		t.Fatalf("PersistRotation = %v, load = %v", err, loadErr)
	}
	if !got.ExpiresAt.Equal(rotation.ExpiresAt) || got.UpdatedAt != refreshedAt.UTC() {
		t.Errorf("saved expiry %v updated %v, want %v and %v", got.ExpiresAt, got.UpdatedAt, rotation.ExpiresAt, refreshedAt.UTC())
	}
	if got.TokenType != "bearer" || !slices.Equal(got.Scopes, rotation.Scopes) {
		t.Errorf("saved token type %q scopes %v, want bearer %v", got.TokenType, got.Scopes, rotation.Scopes)
	}
	if got.AccessToken != "oauth:rotated-access" || got.RefreshToken != saved.RefreshToken {
		t.Error("saved record does not hold the rotated access token and the kept refresh token")
	}
}
