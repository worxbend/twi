package storagetest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/storage"
)

func TestMemoryCredentialStoreMeetsContract(t *testing.T) {
	RunCredentialStoreContract(t, func(*testing.T) storage.CredentialStore { return NewMemoryCredentialStore() })
}

func TestMemoryCredentialStoreClonesRecordsAndTracksOperations(t *testing.T) {
	store := NewMemoryCredentialStore()
	record := contractRecord()
	if err := store.SaveCredentials(context.Background(), record); err != nil {
		t.Fatalf("SaveCredentials returned error: %v", err)
	}
	record.Scopes[0] = auth.ScopeChatEdit

	got, ok, err := store.LoadCredentials(context.Background())
	if err != nil {
		t.Fatalf("LoadCredentials returned error: %v", err)
	}
	if !ok {
		t.Fatal("LoadCredentials ok = false, want true")
	}
	if !reflect.DeepEqual(got.Scopes, []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit}) {
		t.Fatalf("loaded scopes = %#v, want saved snapshot", got.Scopes)
	}
	got.Scopes[0] = auth.ScopeChatEdit
	again, _, err := store.LoadCredentials(context.Background())
	if err != nil {
		t.Fatalf("LoadCredentials second call returned error: %v", err)
	}
	if again.Scopes[0] != auth.ScopeChatRead {
		t.Fatalf("LoadCredentials returned mutable backing slice: %#v", again.Scopes)
	}

	saves := store.SavedRecords()
	saves[0].Scopes[0] = auth.ScopeChatEdit
	if store.SavedRecords()[0].Scopes[0] != auth.ScopeChatRead {
		t.Fatalf("SavedRecords returned mutable backing slice")
	}

	if err := store.DeleteCredentials(context.Background()); err != nil {
		t.Fatalf("DeleteCredentials returned error: %v", err)
	}
	if store.DeleteCount() != 1 {
		t.Fatalf("DeleteCount = %d, want 1", store.DeleteCount())
	}
	if _, ok, err := store.LoadCredentials(context.Background()); err != nil || ok {
		t.Fatalf("LoadCredentials after delete = ok %v err %v, want miss", ok, err)
	}
}

func TestCredentialStoreFakesHonorCancellationAndConfiguredErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := NewMemoryCredentialStore().LoadCredentials(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("MemoryCredentialStore LoadCredentials canceled error = %v, want context.Canceled", err)
	}
	if err := (FailingCredentialStore{}).SaveCredentials(ctx, storage.CredentialRecord{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("FailingCredentialStore SaveCredentials canceled error = %v, want context.Canceled", err)
	}

	wantErr := errors.New("fixture store failure")
	store := NewMemoryCredentialStore()
	store.SetErrors(wantErr, wantErr, wantErr)
	if _, _, err := store.LoadCredentials(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("LoadCredentials configured error = %v, want %v", err, wantErr)
	}
	if err := store.SaveCredentials(context.Background(), storage.CredentialRecord{}); !errors.Is(err, wantErr) {
		t.Fatalf("SaveCredentials configured error = %v, want %v", err, wantErr)
	}
	if err := store.DeleteCredentials(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("DeleteCredentials configured error = %v, want %v", err, wantErr)
	}

	failing := FailingCredentialStore{Err: wantErr}
	if _, _, err := failing.LoadCredentials(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("FailingCredentialStore LoadCredentials error = %v, want %v", err, wantErr)
	}
}
