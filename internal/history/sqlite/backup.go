package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/privatefs"
)

// Backup copies the existing store at path into a new private file at to,
// for `twi history backup`. It holds the store's writer lock throughout
// without opening the store as a writer, so it fails with
// history.ErrWriterBusy while a recorder runs, and nothing migrates or
// prunes the store meanwhile. The copy keeps the store's UUID, schema and
// sequence numbers. Its search index is merged and the file vacuumed, so it
// holds no index terms of moderated or pruned messages; redaction stays
// logical, as in the store (ADR 0008, ADR 0013).
//
// to must not exist. Its directory must pass the store's private-file
// policy, and is created 0700 when missing. ctx bounds the copy. Any failure
// once the file exists, a cancellation or a failed release of the store
// included, removes it.
func Backup(ctx context.Context, path, to string) (_ history.BackupReport, err error) {
	if path, err = resolvePath(path); err != nil {
		return history.BackupReport{}, err
	}
	if to, err = resolvePath(to); err != nil {
		return history.BackupReport{}, err
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".lock"} {
		if to == path+suffix {
			return history.BackupReport{}, errors.New("backup destination must not be a file of the history store")
		}
	}
	if err = prepareFiles(path, modeReader); err != nil {
		return history.BackupReport{}, err
	}
	lock, err := lockWriter(path + ".lock")
	if err != nil {
		return history.BackupReport{}, err
	}
	source, err := open(ctx, path, modeReader)
	if err != nil {
		return history.BackupReport{}, errors.Join(err, lock.Unlock())
	}
	return copyStore(ctx, source, to, func() error { return errors.Join(source.Close(), lock.Unlock()) })
}

// copyStore creates the private file to, fills it with a VACUUM INTO
// snapshot of source, then compacts and checks it. It calls release, which
// closes source and frees the writer lock, before it returns. Any failure
// once to exists, release's included, removes it, so a failed backup leaves
// no file behind.
func copyStore(ctx context.Context, source *Store, to string, release func() error) (_ history.BackupReport, err error) {
	created := false
	defer func() {
		if err = errors.Join(err, release()); err != nil && created {
			err = errors.Join(err, removeCopy(to))
		}
	}()
	db, err := requireOpen(source)
	if err != nil {
		return history.BackupReport{}, err
	}
	if err = privateDirectory(filepath.Dir(to)); err != nil {
		return history.BackupReport{}, err
	}
	file, err := privatefs.OpenNoFollow(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return history.BackupReport{}, err
	}
	created = true
	if err = file.Close(); err != nil {
		return history.BackupReport{}, err
	}
	// VACUUM INTO writes into an empty existing file and keeps its 0600 mode.
	if _, err = db.ExecContext(ctx, "VACUUM INTO ?", to); err != nil {
		return history.BackupReport{}, storageError(err)
	}
	report, err := compactCopy(ctx, to)
	if err == nil && (report.UUID != source.uuid || report.DatabaseSchema != source.schema) {
		err = errors.New("history backup does not match the store's identity or schema")
	}
	return report, err
}

// compactCopy opens the copy at path read-write and merges its search
// index, which drops the index terms of moderated and pruned messages, then
// vacuums away the pages that freed and checks the result. It reports the
// copy's path, size, identity, schema and high-water mark.
func compactCopy(ctx context.Context, path string) (history.BackupReport, error) {
	db, err := sql.Open("sqlite", sqliteDSN(path, modeWriterExisting))
	if err != nil {
		return history.BackupReport{}, err
	}
	db.SetMaxOpenConns(1)
	report, err := optimizeCopy(ctx, db)
	if err = errors.Join(err, db.Close()); err != nil {
		return history.BackupReport{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return history.BackupReport{}, err
	}
	report.Path, report.Bytes = path, info.Size()
	return report, nil
}

func optimizeCopy(ctx context.Context, db *sql.DB) (history.BackupReport, error) {
	var report history.BackupReport
	for _, statement := range []string{"INSERT INTO event_search(event_search) VALUES('optimize')", "VACUUM"} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return report, storageError(err)
		}
	}
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&check); err != nil {
		return report, err
	}
	if check != "ok" {
		return report, errors.New("history backup failed its integrity check")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&report.DatabaseSchema); err != nil {
		return report, err
	}
	if err := db.QueryRowContext(ctx, "SELECT uuid FROM store_metadata WHERE singleton=1").Scan(&report.UUID); err != nil {
		return report, err
	}
	var err error
	report.HighWater, err = highWater(ctx, db)
	return report, err
}

// removeCopy removes a failed backup copy; one already gone is not an error.
func removeCopy(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
