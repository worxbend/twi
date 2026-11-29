//go:build unix

package storage

import (
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/paths"
)

func TestNewDefaultCredentialStoreUsesUnixFileFallback(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	store, err := NewDefaultCredentialStore(paths.FromEnviron([]string{"HOME=" + home}))
	if err != nil {
		t.Fatalf("NewDefaultCredentialStore returned error: %v", err)
	}
	fileStore, ok := store.(*CredentialFileStore)
	if !ok {
		t.Fatalf("default credential store = %T, want *CredentialFileStore", store)
	}
	if dir, err := filepath.Rel(home, fileStore.Path()); err != nil || !filepath.IsLocal(dir) {
		t.Fatalf("default credential file store path = %q, want under HOME %q", fileStore.Path(), home)
	}
}
