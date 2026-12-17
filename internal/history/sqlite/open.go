package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/privatefs"
)

// startupTimeout bounds each startup phase of open: checking the schema, then
// starting a writer. Migrations run between them under the caller's context
// alone (see migrate).
const startupTimeout = 10 * time.Second

// openMode is what an open may do to the store.
type openMode int

const (
	// modeReader reads an existing store at a readable schema.
	modeReader openMode = iota
	// modeWriterCreate writes, creating the directory, file and schema if missing.
	modeWriterCreate
	// modeWriterExisting writes and upgrades an existing store, never creating one.
	modeWriterExisting
)

// writes reports whether the open takes the writer lock and may change the store.
func (m openMode) writes() bool { return m != modeReader }

// mayCreate reports whether the open may create the directory, file and schema.
func (m openMode) mayCreate() bool { return m == modeWriterCreate }

// sqliteMode is the mode parameter of the SQLite URI.
func (m openMode) sqliteMode() string {
	switch m {
	case modeReader:
		return "ro"
	case modeWriterExisting:
		return "rw"
	default:
		return "" // modeWriterCreate keeps SQLite's default, rwc
	}
}

// Open opens an existing store at path read-only; it never creates or
// migrates one. It is OpenContext without cancellation.
func Open(path string) (*Store, error) {
	return OpenContext(context.Background(), path)
}

// OpenContext opens a read-only history store, respecting ctx cancellation.
func OpenContext(ctx context.Context, path string) (*Store, error) {
	return open(ctx, path, modeReader)
}

// OpenWriter opens or creates the store at path and takes its writer lock,
// failing with history.ErrWriterBusy while another writer holds it. The
// caller owns the Store and must Close it to release the lock.
func OpenWriter(path string) (*Store, error) {
	return OpenWriterContext(context.Background(), path)
}

// OpenWriterContext opens or creates a writer history store, respecting ctx
// cancellation.
func OpenWriterContext(ctx context.Context, path string) (*Store, error) {
	return open(ctx, path, modeWriterCreate)
}

// OpenExistingWriter upgrades/maintains an existing private store without creating one.
func OpenExistingWriter(path string) (*Store, error) {
	return OpenExistingWriterContext(context.Background(), path)
}

// OpenExistingWriterContext bounds migrations by command cancellation only.
func OpenExistingWriterContext(ctx context.Context, path string) (*Store, error) {
	return open(ctx, path, modeWriterExisting)
}

// open runs the open steps in order. Each step after the Store exists keeps
// what it acquired on s, so the deferred Close frees it on any error.
func open(parent context.Context, path string, mode openMode) (_ *Store, err error) {
	if parent == nil {
		parent = context.Background()
	}
	if err = parent.Err(); err != nil {
		return nil, err
	}
	if path, err = resolvePath(path); err != nil {
		return nil, err
	}
	if err = prepareFiles(path, mode); err != nil {
		return nil, err
	}
	s := &Store{path: path, now: wallClock} // not the named result, which `return nil, err` nils before the defer
	defer func() {
		if err != nil {
			_ = s.Close() // the open error wins; Close only frees resources
		}
	}()
	if mode.writes() {
		if err = acquireWriter(s, mode); err != nil {
			return nil, err
		}
	}
	if s.db, err = sql.Open("sqlite", sqliteDSN(path, mode)); err != nil {
		return nil, err
	}
	s.db.SetMaxOpenConns(1)
	if err = startStore(parent, s, mode); err != nil {
		return nil, err
	}
	if mode.writes() {
		if err = restrictStoreFiles(path); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// errEmptyPath refuses an empty store path. The caller resolves the default
// store (paths.Env.HistoryDB), so this package never reads the process
// environment.
var errEmptyPath = errors.New("history store path is empty")

// resolvePath makes path absolute.
func resolvePath(path string) (string, error) {
	if path == "" {
		return "", errEmptyPath
	}
	return filepath.Abs(path)
}

// prepareFiles checks the store's directory and files before anything opens
// them. Only modeWriterCreate creates the directory and may lack the store
// file. The -wal, -shm and .lock files are optional, but must be private.
func prepareFiles(path string, mode openMode) error {
	var err error
	if mode.mayCreate() {
		err = privateDirectory(filepath.Dir(path))
	} else {
		err = validateDirectory(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	if err = history.CheckFile(path, !mode.mayCreate()); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", ".lock"} {
		if err = history.CheckFile(path+suffix, false); err != nil {
			return err
		}
	}
	return nil
}

// acquireWriter takes the writer lock, then opens the store file read-write,
// creating it only for modeWriterCreate. The lock is set on s first, so open's
// cleanup releases it when opening the file fails.
func acquireWriter(s *Store, mode openMode) (err error) {
	if s.lock, err = lockWriter(s.path + ".lock"); err != nil {
		return err
	}
	flags := os.O_RDWR
	if mode.mayCreate() {
		flags |= os.O_CREATE
	}
	f, err := privatefs.OpenNoFollow(s.path, flags, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	if err = historyFiles.CheckFileInfo(s.path, info); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// sqliteDSN is the SQLite URI for the store: the open mode, a 3 s busy
// timeout, FULL synchronous commits, and WAL bounds on writer connections.
func sqliteDSN(path string, mode openMode) string {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	if m := mode.sqliteMode(); m != "" {
		q.Set("mode", m)
	}
	q.Add("_pragma", "busy_timeout(3000)")
	q.Add("_pragma", "synchronous(FULL)")
	if mode.writes() {
		q.Add("_pragma", "wal_autocheckpoint(256)")
		q.Add("_pragma", fmt.Sprintf("journal_size_limit(%d)", history.MaintenanceReserveBytes))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// startStore checks the schema, migrates and starts a writer, then loads the
// store identity. The identity load shares the timeout of the phase before it.
func startStore(parent context.Context, s *Store, mode openMode) error {
	checkCtx, cancelCheck := context.WithTimeout(parent, startupTimeout)
	version, err := checkSchema(checkCtx, s.db, mode)
	if err != nil {
		cancelCheck()
		return err
	}
	if !mode.writes() {
		defer cancelCheck()
		return loadIdentity(checkCtx, s)
	}
	cancelCheck()
	if err = migrate(parent, s.db, version); err != nil {
		return err
	}
	writerCtx, cancelWriter := context.WithTimeout(parent, startupTimeout)
	defer cancelWriter()
	if err = startWriter(writerCtx, s.db); err != nil {
		return err
	}
	if s.appendSQL, err = prepareAppendStatements(writerCtx, s.db); err != nil {
		return err
	}
	return loadIdentity(writerCtx, s)
}

// checkSchema pings the store and refuses a schema that mode cannot use. Only
// modeWriterCreate initializes a store without a schema (version 0). It
// returns the store's schema version.
func checkSchema(ctx context.Context, db *sql.DB, mode openMode) (int, error) {
	if err := db.PingContext(ctx); err != nil {
		return 0, err
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, err
	}
	if version > schemaCurrent() {
		return 0, fmt.Errorf("unsupported newer history schema %d", version)
	}
	if !mode.writes() && version > 0 && version < schemaMinReadable {
		return 0, fmt.Errorf("history schema %d requires writer upgrade; run twi history upgrade --history PATH before reading", version)
	}
	if version > 0 {
		return version, nil
	}
	if !mode.mayCreate() {
		return 0, errors.New("history schema missing")
	}
	if err := initialize(ctx, db); err != nil {
		return 0, err
	}
	return schemaInitialized, nil
}

// startWriter switches an upgraded store to WAL and ends the capture
// intervals a crashed writer left open.
func startWriter(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=256; PRAGMA journal_size_limit=%d;", history.MaintenanceReserveBytes)); err != nil {
		return storageError(err)
	}
	return recoverUncleanCaptures(ctx, db)
}

// recoverUncleanCaptures ends every capture interval that is still open when
// a writer starts. The writer lock is exclusive, so no live writer can own
// such an interval: its writer crashed or was killed. The interval ends at
// its last heartbeat, the last time capture was known to run, and is marked
// unclean, because events between that heartbeat and the crash may be
// missing. TestProcessKillRecoveryAndInterruptedMigration pins the rule.
func recoverUncleanCaptures(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "UPDATE capture_intervals SET ended=heartbeat, clean=0 WHERE ended IS NULL")
	return storageError(err)
}

// loadIdentity reads the schema the store ended at and its uuid into s.
func loadIdentity(ctx context.Context, s *Store) error {
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&s.schema); err != nil {
		return err
	}
	return s.db.QueryRowContext(ctx, "SELECT uuid FROM store_metadata WHERE singleton=1").Scan(&s.uuid)
}
