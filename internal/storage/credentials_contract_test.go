package storage_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

func TestCredentialFileStoreMeetsContract(t *testing.T) {
	storagetest.RunCredentialStoreContract(t, func(t *testing.T) storage.CredentialStore {
		plan, err := storage.NewCredentialFilePlan(filepath.Join(t.TempDir(), "twi", "credentials.json"))
		if err != nil {
			t.Fatalf("NewCredentialFilePlan returned error: %v", err)
		}
		store, err := storage.NewCredentialFileStore(plan)
		if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
			t.Skipf("credential-file fallback unsupported on this platform: %v", err)
		}
		if err != nil {
			t.Fatalf("NewCredentialFileStore returned error: %v", err)
		}
		return store
	})
}
