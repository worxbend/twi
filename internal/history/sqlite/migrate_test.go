package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedSchemaVersion is the schema a writer upgrades every older store to.
// Each version below it has a frozen fixture in testdata/schema_v<N>.sql.
const pinnedSchemaVersion = 8

const schemaFixtureUUID = "0123456789abcdef0123456789abcdef"

// incrementalAutoVacuum is PRAGMA auto_vacuum's value for INCREMENTAL. It is
// fixed when the first table is created, so initialize must set it first.
const incrementalAutoVacuum = 2

// upgradedTombstonesSQL is the tombstones DDL that SQLite's ALTER TABLE ADD
// COLUMN leaves in a store that started before schema 3. It keeps the
// column's DEFAULT 0, which a store created at schema 3 or later never had,
// so those stores do not match a fresh store byte for byte. Pinned as today's
// behaviour (DATA-003): a migration must not rebuild the table to hide it.
const upgradedTombstonesSQL = "CREATE TABLE tombstones(channel TEXT NOT NULL,message_id TEXT NOT NULL, deleted_at INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(channel,message_id))"

func TestMigrationsFromEveryVersion(t *testing.T) {
	fresh := fixture(t)
	if mode := pragmaInt(t, fresh.db, "auto_vacuum"); mode != incrementalAutoVacuum {
		t.Fatalf("fresh store auto_vacuum %d, want incremental", mode)
	}
	freshSchema := schemaObjects(t, fresh.db)
	var firstDump string
	for from := 1; from < pinnedSchemaVersion; from++ {
		t.Run(fmt.Sprintf("v%d", from), func(t *testing.T) {
			s, err := OpenExistingWriterContext(t.Context(), schemaFixture(t, from))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			assertUpgradedIdentity(t, s)
			assertSchemaMatchesFresh(t, s.db, freshSchema, from)
			assertMigratedData(t, s.db)
			dump := tableDump(t, s.db)
			if firstDump == "" {
				firstDump = dump
			} else if dump != firstDump {
				t.Fatalf("migrated rows differ from the v1 fixture:\n%s\nwant:\n%s", dump, firstDump)
			}
		})
	}
}

// TestMigrationListIsOneTimeline keeps the list contiguous, so a new schema
// version is one appended entry plus its testdata fixture for the old one.
func TestMigrationListIsOneTimeline(t *testing.T) {
	for i, m := range migrations {
		if want := i + 2; m.to != want {
			t.Fatalf("migrations[%d] targets schema %d, want %d", i, m.to, want)
		}
	}
	if schemaCurrent() != pinnedSchemaVersion {
		t.Fatalf("schemaCurrent %d, pinned %d", schemaCurrent(), pinnedSchemaVersion)
	}
	if schemaInitialized >= schemaCurrent() || schemaMinReadable > schemaCurrent() || schemaRedactionPersisted > schemaCurrent() {
		t.Fatalf("named schema versions outside the timeline: %d %d %d", schemaInitialized, schemaMinReadable, schemaRedactionPersisted)
	}
}

// TestSchema8BlanksDeletedReplyPreviews pins the one-time sweep that replaces
// the per-moderation one: a reply that schema 7 deleted loses its parent
// preview on upgrade, and a live reply keeps it.
func TestSchema8BlanksDeletedReplyPreviews(t *testing.T) {
	path := schemaFixture(t, 7)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO events(seq,channel,channel_id,kind,message_id,delivery_id,event_at,received_at,deleted,payload) VALUES
 (16,'alpha','1001','message','m5','',600,600,1,'{"type":"message","id":"m5","text":"","deleted":true,"reply":{"parent_id":"m1","text":"hello world"}}'),
 (17,'alpha','1001','message','m6','',700,700,0,'{"type":"message","id":"m6","text":"live","deleted":false,"reply":{"parent_id":"m1","text":"hello world"}}')`)
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenExistingWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := queryLines(t, s.db, "SELECT seq||' '||COALESCE(json_extract(payload,'$.reply.text'),'<none>') FROM events WHERE seq>15 ORDER BY seq")
	assertLines(t, "reply previews", got, []string{"16 ", "17 hello world"})
}

// TestSchema8UpgradeIsIdempotent keeps schema 8 safe to run again on a store
// that already has its columns, as when tests or a user lower user_version.
func TestSchema8UpgradeIsIdempotent(t *testing.T) {
	s := fixture(t)
	fresh := schemaObjects(t, s.db)
	if _, err := s.db.Exec("PRAGMA user_version=7"); err != nil {
		t.Fatal(err)
	}
	path := s.path
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := OpenExistingWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := userVersion(t, again.db); got != pinnedSchemaVersion {
		t.Fatalf("user_version %d, want %d", got, pinnedSchemaVersion)
	}
	assertSchemaMatchesFresh(t, again.db, fresh, pinnedSchemaVersion)
}

func TestOpenVersionGates(t *testing.T) {
	for from := 1; from < pinnedSchemaVersion; from++ {
		t.Run(fmt.Sprintf("reader v%d", from), func(t *testing.T) {
			path := schemaFixture(t, from)
			s, err := OpenContext(t.Context(), path)
			if from < 6 {
				want := fmt.Sprintf("history schema %d requires writer upgrade; run twi history upgrade --history PATH before reading", from)
				if err == nil || err.Error() != want {
					s.Close()
					t.Fatalf("reader on schema %d: got %v, want %q", from, err, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if got := userVersion(t, s.db); got != from || s.schema != from {
				t.Fatalf("reader migrated schema %d to %d (store reports %d)", from, got, s.schema)
			}
		})
	}
	newer := newerSchemaStore(t)
	openers := map[string]func(context.Context, string) (*Store, error){"OpenContext": OpenContext, "OpenWriterContext": OpenWriterContext, "OpenExistingWriterContext": OpenExistingWriterContext}
	for name, opener := range openers {
		t.Run("newer schema "+name, func(t *testing.T) {
			want := fmt.Sprintf("unsupported newer history schema %d", pinnedSchemaVersion+1)
			if s, err := opener(t.Context(), newer); err == nil || err.Error() != want {
				s.Close()
				t.Fatalf("got %v, want %q", err, want)
			}
		})
	}
}

// TestRefusedOpenReleasesWriterLock pins that a writer open which refuses the
// store closes its database and releases the lock, so a retry in the same
// process sees the refusal again instead of ErrWriterBusy.
func TestRefusedOpenReleasesWriterLock(t *testing.T) {
	path := newerSchemaStore(t)
	want := fmt.Sprintf("unsupported newer history schema %d", pinnedSchemaVersion+1)
	for attempt := 1; attempt <= 2; attempt++ {
		if s, err := OpenExistingWriterContext(t.Context(), path); err == nil || err.Error() != want {
			s.Close()
			t.Fatalf("attempt %d: got %v, want %q", attempt, err, want)
		}
	}
	lock, err := lockWriter(path + ".lock")
	if err != nil {
		t.Fatalf("lock still held after refused opens: %v", err)
	}
	if err = lock.Unlock(); err != nil {
		t.Fatal(err)
	}
}

// TestCancelledWriterOpenLeavesSchema pins that the writer opens honour their
// context: under a cancelled one they fail with context.Canceled and leave a
// store that needs an upgrade at its old schema version.
func TestCancelledWriterOpenLeavesSchema(t *testing.T) {
	const from = pinnedSchemaVersion - 1
	openers := map[string]func(context.Context, string) (*Store, error){"OpenWriterContext": OpenWriterContext, "OpenExistingWriterContext": OpenExistingWriterContext}
	for name, opener := range openers {
		t.Run(name, func(t *testing.T) {
			path := schemaFixture(t, from)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if s, err := opener(ctx, path); !errors.Is(err, context.Canceled) {
				s.Close()
				t.Fatalf("got %v, want context.Canceled", err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if got := userVersion(t, db); got != from {
				t.Fatalf("user_version %d after a cancelled open, want %d", got, from)
			}
		})
	}
}

// newerSchemaStore returns the path of a fresh store stamped one version past
// what this binary supports.
func newerSchemaStore(t *testing.T) string {
	t.Helper()
	s, err := OpenWriterContext(t.Context(), filepath.Join(t.TempDir(), "private", "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.db.Exec(fmt.Sprintf("PRAGMA user_version=%d", pinnedSchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	return s.path
}

// schemaFixture builds a private store file from testdata/schema_v<version>.sql.
func schemaFixture(t *testing.T, version int) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("schema_v%d.sql", version)))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "private")
	if err = os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "chat.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(script)); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertUpgradedIdentity(t *testing.T, s *Store) {
	t.Helper()
	if got := userVersion(t, s.db); got != pinnedSchemaVersion || s.schema != pinnedSchemaVersion {
		t.Fatalf("user_version %d, store schema %d, want %d", got, s.schema, pinnedSchemaVersion)
	}
	if s.UUID() != schemaFixtureUUID {
		t.Fatalf("uuid %q, want %q", s.UUID(), schemaFixtureUUID)
	}
	high, err := s.HighWater(context.Background())
	if err != nil || high != 15 {
		t.Fatalf("high water %d (%v), want 15", high, err)
	}
	if seq, err := s.ParseCursor(context.Background(), s.Cursor(13)); err != nil || seq != 13 {
		t.Fatalf("cursor to seq 13: %d, %v", seq, err)
	}
}

func assertSchemaMatchesFresh(t *testing.T, db *sql.DB, fresh map[string]string, from int) {
	t.Helper()
	want := make(map[string]string, len(fresh))
	maps.Copy(want, fresh)
	if from < 3 {
		want["table tombstones"] = normalizeSQL(upgradedTombstonesSQL)
	}
	got := schemaObjects(t, db)
	for key, ddl := range want {
		if got[key] != ddl {
			t.Errorf("%s:\n got %q\nwant %q", key, got[key], ddl)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("unexpected schema object %s", key)
		}
	}
}

func assertMigratedData(t *testing.T, db *sql.DB) {
	t.Helper()
	wantEvents := []string{
		"10 deleted=0 text=hello world reply=",
		"11 deleted=1 text= reply=",
		"12 deleted=0 text=reply text reply=",
		"13 deleted=1 text= reply=",
		"15 deleted=0 text= reply=",
	}
	gotEvents := queryLines(t, db, "SELECT seq||' deleted='||deleted||' text='||COALESCE(json_extract(payload,'$.text'),'')||' reply='||COALESCE(json_extract(payload,'$.reply.text'),'') FROM events ORDER BY seq")
	assertLines(t, "events", gotEvents, wantEvents)
	assertLines(t, "moderation columns", queryLines(t, db, "SELECT seq||' '||author_id||' '||author_login||' '||reply_parent_id FROM events ORDER BY seq"), []string{
		"10 u1 alice ",
		"11 u2 bob ",
		"12 u3 carol m2",
		"13 u4 dave ",
		"15   ",
	})
	assertLines(t, "search", queryLines(t, db, "SELECT rowid||' '||text FROM event_search ORDER BY rowid"), []string{"10 hello world", "12 reply text"})
	assertLines(t, "boundaries", queryLines(t, db, "SELECT channel||' '||user_id||' '||user_login||' '||before_at FROM moderation_boundaries"), []string{"alpha u4  500"})
	assertLines(t, "tombstones", queryLines(t, db, "SELECT channel||' '||message_id||' '||deleted_at FROM tombstones"), []string{"alpha m2 0"})
	assertLines(t, "policy", queryLines(t, db, "SELECT retention_age||' '||max_bytes FROM store_policy"), []string{"604800000000000 1073741824"})
	assertLines(t, "captures", queryLines(t, db, "SELECT id||' '||ended||' '||clean FROM capture_intervals"), []string{"1 450 0"})
}

func assertLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// schemaObjects maps "type name" to whitespace-normalized DDL for every
// sqlite_master entry, so two stores compare independent of creation order.
func schemaObjects(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	objects := map[string]string{}
	rows, err := db.Query("SELECT type,name,COALESCE(sql,'') FROM sqlite_master")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, ddl string
		if err = rows.Scan(&kind, &name, &ddl); err != nil {
			t.Fatal(err)
		}
		objects[kind+" "+name] = normalizeSQL(ddl)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return objects
}

func normalizeSQL(ddl string) string { return strings.Join(strings.Fields(ddl), " ") }

// tableDump renders every row of every table except FTS shadow tables, whose
// segment layout depends on insert history rather than on stored content.
func tableDump(t *testing.T, db *sql.DB) string {
	t.Helper()
	tables := queryLines(t, db, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'event_search%' ORDER BY name")
	var dump strings.Builder
	for _, table := range tables {
		fmt.Fprintf(&dump, "[%s]\n", table)
		for _, row := range queryRows(t, db, "SELECT * FROM "+table+" ORDER BY 1,2") {
			fmt.Fprintln(&dump, row)
		}
	}
	dump.WriteString("[event_search]\n")
	for _, row := range queryRows(t, db, "SELECT rowid,text,channel FROM event_search ORDER BY rowid") {
		fmt.Fprintln(&dump, row)
	}
	return dump.String()
}

func queryLines(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	var lines []string
	for _, row := range queryRows(t, db, query) {
		lines = append(lines, row[0])
	}
	return lines
}

// queryRows returns each row as its columns rendered as text, NULL as "<null>".
func queryRows(t *testing.T, db *sql.DB, query string) [][]string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(query, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for rows.Next() {
		cells := make([]sql.NullString, len(columns))
		targets := make([]any, len(columns))
		for i := range cells {
			targets[i] = &cells[i]
		}
		if err = rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		row := make([]string, len(cells))
		for i, cell := range cells {
			row[i] = "<null>"
			if cell.Valid {
				row[i] = cell.String
			}
		}
		out = append(out, row)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func userVersion(t *testing.T, db *sql.DB) int { return pragmaInt(t, db, "user_version") }

func pragmaInt(t *testing.T, db *sql.DB, name string) int {
	t.Helper()
	var value int
	if err := db.QueryRow("PRAGMA " + name).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}
