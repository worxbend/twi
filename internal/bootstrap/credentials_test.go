package bootstrap

import (
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// CLI-005: a saved-token status gives the runtimeauth manager Reload and
// Persist over the store. Persist is the only rule that writes refreshed
// tokens (CLI-006): it rotates both tokens, stamps the expiry and update
// time (SEC-012) and keeps the saved identity. cli's
// TestLiveChatAllowSendKeepsSavedTokenRefreshPersistence pins that live
// chat hands the sender that status.
func TestStoredRuntimeAuthPersistsRotations(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	if err := store.SaveCredentials(context.Background(), storage.CredentialRecord{Login: "saved", ClientID: "saved-client", AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh")}); err != nil {
		t.Fatal(err)
	}
	var senderAuth runtimeauth.Config

	configureStoredRuntimeAuth(&senderAuth, config.Default(), credentials.Resolution{Source: credentials.SourceStore, Store: store})

	if senderAuth.Reload == nil || senderAuth.Persist == nil {
		t.Fatalf("sender runtimeauth Reload set %t, Persist set %t; want both set for the saved token", senderAuth.Reload != nil, senderAuth.Persist != nil)
	}
	refreshedAt := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	rotation := auth.RefreshResult{AccessToken: "oauth:rotated-access", RefreshToken: "rotated-refresh", ExpiresAt: refreshedAt.Add(4 * time.Hour), RefreshedAt: refreshedAt}
	if err := senderAuth.Persist(context.Background(), "oauth:saved-access", rotation); err != nil {
		t.Fatalf("Persist returned error: %v", err)
	}
	saved, ok, err := store.LoadCredentials(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadCredentials = ok %t, err %v; want the persisted record", ok, err)
	}
	if saved.AccessToken.Reveal() != "oauth:rotated-access" || saved.RefreshToken.Reveal() != "rotated-refresh" {
		t.Fatal("saved record does not hold the rotated tokens")
	}
	if !saved.ExpiresAt.Equal(rotation.ExpiresAt) || !saved.UpdatedAt.Equal(refreshedAt) {
		t.Fatalf("saved expiry %v updated %v, want %v and %v", saved.ExpiresAt, saved.UpdatedAt, rotation.ExpiresAt, refreshedAt)
	}
	if saved.Login != "saved" || saved.ClientID != "saved-client" {
		t.Fatalf("saved identity = (%q, %q), want the stored (saved, saved-client)", saved.Login, saved.ClientID)
	}
}

// A session on the saved token refreshes under its store's lock, the one
// login and logout take.
func TestStoredRuntimeAuthLocksTheStore(t *testing.T) {
	t.Parallel()
	described := describedStore{storagetest.NewMemoryCredentialStore(), "/saved/credentials.toml"}
	var authConfig runtimeauth.Config

	configureStoredRuntimeAuth(&authConfig, config.Default(), credentials.Resolution{Source: credentials.SourceStore, Store: described})

	if authConfig.LockKey != "store:/saved/credentials.toml" {
		t.Fatalf("LockKey = %q, want the store's lock", authConfig.LockKey)
	}
}
