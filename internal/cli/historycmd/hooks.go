package historycmd

import (
	"context"
	"io"

	"github.com/worxbend/twi/internal/history"
)

// Synopsis heads `twi history --help` and the history line of the top-level
// usage.
const Synopsis = "history status|prune|search|upgrade|sessions|backup [--history PATH]"

// historyMaintainer is what status, upgrade and prune use of a store.
type historyMaintainer interface {
	Status(ctx context.Context) (history.StoreStatus, error)
	Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error)
	Close() error
}

// ReadStore is what the history readers use of a store opened read-only:
// replay, search, status and a dry-run prune.
type ReadStore interface {
	history.Reader
	history.CoverageReader
	historyMaintainer
	Search(ctx context.Context, phrase string, channels []string, limit int) ([]history.StoredRecord, error)
}

// WriteStore is what capture and maintenance use of the store's one writer:
// history.CaptureWriter for the recorder, plus status, retention and Close.
type WriteStore interface {
	history.CaptureWriter
	historyMaintainer
}

// SessionStore is what sessions uses of a store opened read-only.
type SessionStore interface {
	history.SessionReader
	Close() error
}

// Hooks are the store openers these commands call. cli fills them when the
// command starts, so a test replacement made before Run is the one that runs.
// None creates a missing store: status, search, sessions and a dry-run prune
// read, and prune and upgrade need the store to exist. Backup copies the
// store at path into the new file to while holding its writer lock. An empty
// path is the default store.
type Hooks struct {
	OpenReader         func(ctx context.Context, path string) (ReadStore, error)
	OpenExistingWriter func(ctx context.Context, path string) (WriteStore, error)
	OpenSessions       func(ctx context.Context, path string) (SessionStore, error)
	Backup             func(ctx context.Context, path, to string) (history.BackupReport, error)
}

// Invocation is the command's arguments after "history", and its streams.
type Invocation struct {
	Args           []string
	Stdout, Stderr io.Writer
}
