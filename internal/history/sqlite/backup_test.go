//go:build unix

// The backup tests check Unix file modes and the private-directory policy,
// as private_files_test.go does.

package sqlite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// backupFixture is a closed store whose search index once held the terms
// "prunedterm", of a message retention removed, and "deletedterm", of a
// message a moderator deleted. Two messages stay visible.
func backupFixture(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(privateTempDir(t), "chat.db")
	w, err := OpenWriterContext(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	pruned, kept, deleted, last := message("alpha", "m1", at), message("alpha", "m2", at.Add(time.Hour)), message("alpha", "m3", at.Add(time.Hour)), message("alpha", "m4", at.Add(time.Hour))
	pruned.Text, deleted.Text = "prunedterm", "deletedterm"
	deletion := automation.Record{Type: "message_deleted", ID: "d3", TargetMessageID: "m3", Channel: deleted.Channel, EventAt: at.Add(2 * time.Hour), ReceivedAt: at.Add(2 * time.Hour)}
	if _, err = w.AppendBatch(ctx, []automation.Record{pruned, kept, deleted, last, deletion}); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: history.DefaultMaxBytes, Now: at.Add(time.Hour + time.Minute)}, false); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func fileContains(t *testing.T, path, term string) bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Contains(raw, []byte(term))
}

func TestBackupCopiesTheStoreWithoutRemovedIndexTerms(t *testing.T) {
	t.Parallel()
	path := backupFixture(t)
	for _, term := range []string{"prunedterm", "deletedterm"} {
		if !fileContains(t, path, term) {
			t.Fatalf("the store holds no %q; the fixture proves nothing", term)
		}
	}
	to := filepath.Join(t.TempDir(), "new", "backup.db")
	report, err := Backup(t.Context(), path, to)
	if err != nil {
		t.Fatal(err)
	}
	source, err := OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	copied, err := OpenContext(t.Context(), to)
	if err != nil {
		t.Fatalf("the copy does not open as a store: %v", err)
	}
	defer copied.Close()
	high, err := source.HighWater(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	want := history.BackupReport{Path: to, Bytes: info.Size(), UUID: source.UUID(), DatabaseSchema: schemaCurrent(), HighWater: high}
	if report != want || copied.UUID() != source.UUID() {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
	if dir, err := os.Stat(filepath.Dir(to)); err != nil || info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Fatalf("copy mode %v, directory %v (%v); want 0600 in a new 0700 directory", info.Mode(), dir, err)
	}
	for _, term := range []string{"prunedterm", "deletedterm"} {
		if fileContains(t, to, term) {
			t.Errorf("the copy still holds %q", term)
		}
	}
	assertSameRecords(t, source, copied)
	if err := reopenAsWriter(path); err != nil {
		t.Fatalf("backup kept the writer lock: %v", err)
	}
}

// assertSameRecords requires both stores to serve the same visible records.
func assertSameRecords(t *testing.T, a, b *Store) {
	t.Helper()
	q := history.Query{AllowPartial: true}
	fromA, _, err := readHistory(t.Context(), a, q)
	if err != nil {
		t.Fatal(err)
	}
	fromB, _, err := readHistory(t.Context(), b, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromA) != 2 || len(fromA) != len(fromB) {
		t.Fatalf("store serves %d records, copy %d; want the 2 visible messages", len(fromA), len(fromB))
	}
	for i := range fromA {
		if fromA[i].Seq != fromB[i].Seq || !reflect.DeepEqual(fromA[i].Record, fromB[i].Record) {
			t.Fatalf("record %d differs:\nstore %+v\ncopy  %+v", i, fromA[i], fromB[i])
		}
	}
}

// reopenAsWriter opens and closes the store at path as its writer.
func reopenAsWriter(path string) error {
	w, err := OpenExistingWriterContext(context.Background(), path)
	if err != nil {
		return err
	}
	return w.Close()
}

func TestBackupRefusesBeforeWriting(t *testing.T) {
	t.Parallel()
	path := backupFixture(t)
	writer, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "new", "backup.db")
	if _, err := Backup(t.Context(), path, to); !errors.Is(err, history.ErrWriterBusy) {
		t.Fatalf("backup beside a running writer = %v, want ErrWriterBusy", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Backup(t.Context(), filepath.Join(filepath.Dir(path), "missing.db"), to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup of a missing store = %v, want ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Dir(to)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused backup created its directory: %v", err)
	}

	unsafe := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(unsafe, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = Backup(t.Context(), path, filepath.Join(unsafe, "backup.db"))
	assertInsecureLocalFailure(t, err, "history directory permissions must be private (0700)")
	if entries, err := os.ReadDir(unsafe); err != nil || len(entries) != 0 {
		t.Fatalf("an unsafe directory holds %d entries (%v), want none", len(entries), err)
	}

	existing := writeFileWithMode(t, privateTempDir(t), "backup.db", 0o600)
	if _, err := Backup(t.Context(), path, existing); !errors.Is(err, os.ErrExist) {
		t.Fatalf("backup onto an existing file = %v, want ErrExist", err)
	}
	if info, err := os.Stat(existing); err != nil || info.Size() != 0 {
		t.Fatalf("the existing destination changed: %v, %v", info, err)
	}
	for _, own := range []string{path, path + "-wal", path + "-journal"} {
		_, err := Backup(t.Context(), path, own)
		assertMessage(t, err, "backup destination must not be a file of the history store")
	}
}

// TestBackupRemovesACancelledCopy: a copy whose context ends after the file
// exists leaves nothing behind.
func TestBackupRemovesACancelledCopy(t *testing.T) {
	t.Parallel()
	source, err := OpenContext(t.Context(), backupFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	to := filepath.Join(privateTempDir(t), "backup.db")
	if _, err := copyStore(ctx, source, to, source.Close); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled copy = %v, want context.Canceled", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(to)); err != nil || len(entries) != 0 {
		t.Fatalf("a cancelled copy left %d entries (%v), want none", len(entries), err)
	}
}

// TestBackupRemovesACopyWhoseReleaseFails: a complete copy is removed when
// closing the source or freeing the writer lock fails afterwards, so a
// failed backup leaves no file for a retry to trip over.
func TestBackupRemovesACopyWhoseReleaseFails(t *testing.T) {
	t.Parallel()
	source, err := OpenContext(t.Context(), backupFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	unlockFailed := errors.New("unlock failed")
	released := false
	release := func() error {
		released = true
		return errors.Join(source.Close(), unlockFailed)
	}
	to := filepath.Join(privateTempDir(t), "backup.db")
	if _, err := copyStore(t.Context(), source, to, release); !errors.Is(err, unlockFailed) || !released {
		t.Fatalf("copy with a failing release = %v (released %v), want the release error", err, released)
	}
	if entries, err := os.ReadDir(filepath.Dir(to)); err != nil || len(entries) != 0 {
		t.Fatalf("a copy whose release failed left %d entries (%v), want none", len(entries), err)
	}
}
