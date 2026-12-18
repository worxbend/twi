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
	if store, err := testState(t).openSQLiteHistoryReader(t.Context(), missing); err == nil || store != nil {
		t.Fatalf("reader = %v, %v; want a nil store and an error", store, err)
	}
	if store, err := testState(t).openExistingSQLiteHistoryWriter(context.Background(), missing); err == nil || store != nil {
		t.Fatalf("existing writer = %v, %v; want a nil store and an error", store, err)
	}
	if store, err := testState(t).openSQLiteHistoryWriter(t.Context(), t.TempDir()); err == nil || store != nil {
		t.Fatalf("writer on a directory = %v, %v; want a nil store and an error", store, err)
	}
}

// An empty --history is the default store under the injected environment's
// state directory, never the process's.
func TestHistoryDefaultPathFollowsTheInjectedEnv(t *testing.T) {
	t.Parallel()
	state := testState(t)
	want, err := state.env.HistoryDB()
	if err != nil {
		t.Fatal(err)
	}

	store, err := state.openSQLiteHistoryWriter(t.Context(), "")
	if err != nil {
		t.Fatalf("open default store: %v", err)
	}
	defer store.Close()

	status, err := store.Status(context.Background())
	if err != nil || status.Path != want {
		t.Fatalf("default store at %q (%v), want %q", status.Path, err, want)
	}
}
