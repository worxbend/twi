package credentials

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/auth"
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

	err := PersistRotation(context.Background(), store, auth.TokenCredentials{Username: "other", ClientID: "other-client", OAuthToken: "oauth:rotated-access", RefreshToken: "rotated-refresh"})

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

// A record that vanished mid-session is an error for both directions; a
// rotation never recreates a deleted login.
func TestRotationRefusesAMissingRecord(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()

	_, reloadErr := ReloadSaved(context.Background(), store, "")
	persistErr := PersistRotation(context.Background(), store, auth.TokenCredentials{OAuthToken: "oauth:rotated"})

	if !errors.Is(reloadErr, errSavedCredentialsGone) || !errors.Is(persistErr, errSavedCredentialsGone) {
		t.Fatalf("ReloadSaved = %v, PersistRotation = %v; want both %v", reloadErr, persistErr, errSavedCredentialsGone)
	}
	if saves := store.SavedRecords(); len(saves) != 0 {
		t.Fatalf("PersistRotation saved %d records into an empty store", len(saves))
	}
}
