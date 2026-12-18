package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// storeOpeners are the three public constructors, one per open mode.
var storeOpeners = []struct {
	name   string
	open   func(context.Context, string) (*Store, error)
	writes bool
}{
	{"OpenContext", OpenContext, false},
	{"OpenWriterContext", OpenWriterContext, true},
	{"OpenExistingWriterContext", OpenExistingWriterContext, true},
}

// TestOpenModesTable pins what each constructor does with each store state:
// the exact refusal text, or a store at the current schema. In want, "" means
// the open succeeds and {path} stands for the store path.
func TestOpenModesTable(t *testing.T) {
	const missingFile = "lstat {path}: no such file or directory"
	const upgradeFirst = "history schema 5 requires writer upgrade; run twi history upgrade --history PATH before reading"
	cases := []struct {
		name  string
		store func(t *testing.T) string
		want  [3]string // indexed like storeOpeners
	}{
		{"missing", missingStore, [3]string{missingFile, "", missingFile}},
		{"schema 0", emptyStore, [3]string{"history schema missing", "", "history schema missing"}},
		{"schema 5", func(t *testing.T) string { return schemaFixture(t, 5) }, [3]string{upgradeFirst, "", ""}},
		{"schema 8", currentStore, [3]string{"", "", ""}},
	}
	for _, c := range cases {
		for i, opener := range storeOpeners {
			t.Run(c.name+" "+opener.name, func(t *testing.T) {
				path := c.store(t)
				s, err := opener.open(t.Context(), path)
				if want := strings.ReplaceAll(c.want[i], "{path}", path); want != "" {
					if err == nil || err.Error() != want {
						s.Close()
						t.Fatalf("got %v, want %q", err, want)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				assertOpenedStore(t, s, opener.writes)
			})
		}
	}
}

func assertOpenedStore(t *testing.T, s *Store, writes bool) {
	t.Helper()
	if got := userVersion(t, s.db); got != pinnedSchemaVersion || s.schema != pinnedSchemaVersion {
		t.Fatalf("user_version %d, store schema %d, want %d", got, s.schema, pinnedSchemaVersion)
	}
	if s.UUID() == "" {
		t.Fatal("store identity not loaded")
	}
	if holdsLock := s.lock != nil; holdsLock != writes {
		t.Fatalf("holds writer lock %v, want %v", holdsLock, writes)
	}
	if !writes {
		return
	}
	info, err := os.Lstat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("writer left store mode %o, want 600", perm)
	}
}

// missingStore returns a store path in a private directory with no file.
func missingStore(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "chat.db")
}

// emptyStore returns a private, empty store file: SQLite reads it as schema 0.
func emptyStore(t *testing.T) string {
	t.Helper()
	path := missingStore(t)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// currentStore returns a closed store at the current schema.
func currentStore(t *testing.T) string {
	t.Helper()
	s, err := OpenWriterContext(t.Context(), missingStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	return s.path
}

func TestSQLiteDSNIncludesWALPragmasForWritersOnly(t *testing.T) {
	wantLimit := "_pragma=journal_size_limit%284194304%29"
	wantCheckpoint := "_pragma=wal_autocheckpoint%28256%29"
	for _, mode := range []openMode{modeWriterCreate, modeWriterExisting} {
		dsn := sqliteDSN("/tmp/chat.db", mode)
		if !strings.Contains(dsn, wantCheckpoint) || !strings.Contains(dsn, wantLimit) {
			t.Fatalf("writer mode %d DSN %q missing WAL pragmas", mode, dsn)
		}
	}
	readerDSN := sqliteDSN("/tmp/chat.db", modeReader)
	if strings.Contains(readerDSN, "wal_autocheckpoint") || strings.Contains(readerDSN, "journal_size_limit") {
		t.Fatalf("reader DSN %q should not set writer WAL pragmas", readerDSN)
	}
}
