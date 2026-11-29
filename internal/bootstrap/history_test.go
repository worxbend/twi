package bootstrap

import (
	"context"
	"path/filepath"
	"testing"
)

// A store that fails to open is a nil interface, not a nil *sqlite.Store
// wrapped in one, so a caller's nil check and deferred Close stay safe.
func TestHistoryOpenersReturnANilStoreOnFailure(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing", "history.sqlite3")
	if store, err := openSQLiteHistoryReader(missing); err == nil || store != nil {
		t.Fatalf("reader = %v, %v; want a nil store and an error", store, err)
	}
	if store, err := openExistingSQLiteHistoryWriter(context.Background(), missing); err == nil || store != nil {
		t.Fatalf("existing writer = %v, %v; want a nil store and an error", store, err)
	}
	if store, err := openSQLiteHistoryWriter(t.TempDir()); err == nil || store != nil {
		t.Fatalf("writer on a directory = %v, %v; want a nil store and an error", store, err)
	}
}
