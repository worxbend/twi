package storagetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

// RunCredentialStoreContract checks what every storage.CredentialStore
// promises: an empty store loads as a miss, a saved record loads back as a
// snapshot the caller cannot mutate, a delete empties the store and repeats
// safely, and a canceled context fails every operation. newStore must return
// a fresh, empty store on each call.
func RunCredentialStoreContract(t *testing.T, newStore func(*testing.T) storage.CredentialStore) {
	t.Helper()
	t.Run("empty store loads as a miss", func(t *testing.T) {
		if _, ok, err := newStore(t).LoadCredentials(context.Background()); err != nil || ok {
			t.Fatalf("LoadCredentials on empty store = ok %t, err %v; want miss", ok, err)
		}
	})
	t.Run("saved record loads back as a snapshot", func(t *testing.T) {
		assertSaveLoadRoundTrip(t, newStore(t))
	})
	t.Run("delete empties the store and repeats safely", func(t *testing.T) {
		assertDeleteEmpties(t, newStore(t))
	})
	t.Run("canceled context fails every operation", func(t *testing.T) {
		assertCanceledContextFails(t, newStore(t))
	})
}

func assertSaveLoadRoundTrip(t *testing.T, store storage.CredentialStore) {
	t.Helper()
	want := contractRecord()
	saved := contractRecord()
	if err := store.SaveCredentials(context.Background(), saved); err != nil {
		t.Fatalf("SaveCredentials returned error: %v", err)
	}
	saved.Scopes[0] = auth.ScopeChatEdit

	got, ok, err := store.LoadCredentials(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadCredentials after save = ok %t, err %v; want the saved record", ok, err)
	}
	assertSameRecord(t, got, want)
}

func assertDeleteEmpties(t *testing.T, store storage.CredentialStore) {
	t.Helper()
	if err := store.SaveCredentials(context.Background(), contractRecord()); err != nil {
		t.Fatalf("SaveCredentials returned error: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := store.DeleteCredentials(context.Background()); err != nil {
			t.Fatalf("DeleteCredentials attempt %d returned error: %v", attempt, err)
		}
	}
	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || ok {
		t.Fatalf("LoadCredentials after delete = ok %t, err %v; want miss", ok, err)
	}
}

func assertCanceledContextFails(t *testing.T, store storage.CredentialStore) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := store.LoadCredentials(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("LoadCredentials canceled error = %v, want context.Canceled", err)
	}
	if err := store.SaveCredentials(ctx, contractRecord()); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveCredentials canceled error = %v, want context.Canceled", err)
	}
	if err := store.DeleteCredentials(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("DeleteCredentials canceled error = %v, want context.Canceled", err)
	}
	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || ok {
		t.Fatalf("LoadCredentials after canceled save = ok %t, err %v; want miss", ok, err)
	}
}

// assertSameRecord compares tokens through Reveal: secret.Secret formats as
// redacted, so a printed record cannot show a token mismatch.
func assertSameRecord(t *testing.T, got, want storage.CredentialRecord) {
	t.Helper()
	if got.UserID != want.UserID || got.Login != want.Login || got.DisplayName != want.DisplayName ||
		got.ClientID != want.ClientID || got.TokenType != want.TokenType {
		t.Fatalf("loaded identity = %+v, want %+v", got, want)
	}
	if got.AccessToken.Reveal() != want.AccessToken.Reveal() || got.RefreshToken.Reveal() != want.RefreshToken.Reveal() {
		t.Fatal("loaded tokens differ from the saved tokens")
	}
	if !reflect.DeepEqual(got.Scopes, want.Scopes) {
		t.Fatalf("loaded scopes = %#v, want %#v", got.Scopes, want.Scopes)
	}
	if !got.ExpiresAt.Equal(want.ExpiresAt) || !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("loaded times = (%s, %s), want (%s, %s)", got.ExpiresAt, got.UpdatedAt, want.ExpiresAt, want.UpdatedAt)
	}
}

func contractRecord() storage.CredentialRecord {
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	return storage.CredentialRecord{
		UserID:       "42",
		Login:        "viewer",
		DisplayName:  "Viewer",
		ClientID:     "client-id",
		AccessToken:  secret.NewSecret("oauth:access-secret"),
		RefreshToken: secret.NewSecret("refresh-secret"),
		TokenType:    "bearer",
		Scopes:       []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		ExpiresAt:    now.Add(time.Hour),
		UpdatedAt:    now,
	}
}
