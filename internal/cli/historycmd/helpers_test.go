package historycmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// sqliteHistory opens real SQLite history stores, as bootstrap does. Each
// opener returns a nil interface on failure, never a nil *sqlite.Store.
var sqliteHistory = Hooks{
	OpenReader: func(ctx context.Context, path string) (ReadStore, error) {
		store, err := sqlite.OpenContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
	OpenExistingWriter: func(ctx context.Context, path string) (WriteStore, error) {
		store, err := sqlite.OpenExistingWriterContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
	OpenSessions: func(ctx context.Context, path string) (SessionStore, error) {
		store, err := sqlite.OpenContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return sqlite.SessionReader{Store: store}, nil
	},
	Backup: sqlite.Backup,
}

// historyFixture is a store of n alpha messages under one open capture,
// still held by its writer.
func historyFixture(t *testing.T, n int) (string, *sqlite.Store, time.Time) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	s, e := sqlite.OpenWriterContext(t.Context(), path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	at := time.Now().UTC()
	if e = s.BeginCapture(context.Background(), "alpha", "session", "irc", at.Add(-time.Minute)); e != nil {
		t.Fatal(e)
	}
	for i := range n {
		_, _, e = s.Append(context.Background(), automation.Record{Type: "message", ID: fmt.Sprint(i), Channel: automation.Channel{ID: "1", Login: "alpha"}, Text: "hello", EventAt: at, ReceivedAt: at})
		if e != nil {
			t.Fatal(e)
		}
	}
	if e = s.Heartbeat(context.Background(), "session", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	return path, s, time.Now().UTC()
}

// missingHistory is a history path in a private directory with no database.
func missingHistory(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "missing.db")
}

// noopHistoryWriteStore is a store writer whose Status and Prune succeed
// empty and whose Close returns closeErr. Maintenance never captures, so the
// capture methods stay nil.
type noopHistoryWriteStore struct {
	history.CaptureWriter
	closeErr error
}

func (s *noopHistoryWriteStore) Status(context.Context) (history.StoreStatus, error) {
	return history.StoreStatus{}, nil
}
func (s *noopHistoryWriteStore) Prune(context.Context, history.Retention, bool) (history.PruneReport, error) {
	return history.PruneReport{}, nil
}
func (s *noopHistoryWriteStore) Close() error { return s.closeErr }

// shortWriter fails every write as a closed pipe.
type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return 0, io.ErrClosedPipe }
