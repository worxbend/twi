package history

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Named history schema versions (PRAGMA user_version). The migrations list is
// the one schema timeline: adding a version appends one entry to it.
const (
	// schemaInitialized is the version initialize creates a new store at.
	// The migrations above it then run exactly as for an upgraded store.
	schemaInitialized = 5
	// schemaMinReadable is the oldest schema a read-only open accepts; older
	// stores lack the search index and need `twi history upgrade` first.
	schemaMinReadable = 6
	// schemaRedactionPersisted is the first schema whose events rows already
	// hold redacted payloads and deleted flags, so reads need not derive them.
	schemaRedactionPersisted = 7
)

// Store policy written when a store gains the store_policy table.
const (
	// DefaultRetentionAge is the retained age of a new store policy and the
	// default age a prune keeps.
	DefaultRetentionAge       = 7 * 24 * time.Hour
	defaultMaxBytes     int64 = 1 << 30
)

// migration upgrades a store to schema `to` from the version just below it.
// apply runs inside the transaction that also stamps `to` as user_version.
type migration struct {
	to    int
	apply func(ctx context.Context, tx *sql.Tx) error
}

var migrations = []migration{
	{to: 2, apply: execMigration(moderationBoundariesDDL)},
	{to: 3, apply: execMigration(`ALTER TABLE tombstones ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0`)},
	{to: 4, apply: execMigration(retentionStateDDL)},
	{to: 5, apply: createStorePolicy},
	{to: 6, apply: createSearch},
	{to: 7, apply: reconcileRedaction},
	{to: 8, apply: indexModerationColumns},
}

// schemaCurrent is the schema every writer upgrades its store to.
func schemaCurrent() int { return migrations[len(migrations)-1].to }

const (
	moderationBoundariesDDL = `CREATE TABLE moderation_boundaries(channel TEXT NOT NULL,user_id TEXT NOT NULL,user_login TEXT NOT NULL,before_at INTEGER NOT NULL,PRIMARY KEY(channel,user_id,user_login))`
	retentionStateDDL       = `CREATE TABLE retention_state(channel TEXT PRIMARY KEY,event_at INTEGER NOT NULL,received_at INTEGER NOT NULL)`
	storePolicyDDL          = `CREATE TABLE store_policy(singleton INTEGER PRIMARY KEY CHECK(singleton=1),retention_age INTEGER NOT NULL,max_bytes INTEGER NOT NULL)`
)

// initialTablesDDL is every schemaInitialized table except store_policy,
// which createStorePolicy adds. A new store creates tombstones.deleted_at directly, without the DEFAULT 0 that
// the schema 3 ALTER TABLE leaves in older stores.
const initialTablesDDL = `CREATE TABLE store_metadata(singleton INTEGER PRIMARY KEY CHECK(singleton=1),uuid TEXT NOT NULL,low_water INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE events(seq INTEGER PRIMARY KEY AUTOINCREMENT,channel TEXT NOT NULL,channel_id TEXT NOT NULL,kind TEXT NOT NULL,message_id TEXT NOT NULL,delivery_id TEXT NOT NULL,event_at INTEGER NOT NULL,received_at INTEGER NOT NULL,deleted INTEGER NOT NULL DEFAULT 0,payload BLOB NOT NULL);
 CREATE UNIQUE INDEX event_message_identity ON events(channel,message_id,kind) WHERE message_id<>'';
 CREATE UNIQUE INDEX event_delivery_identity ON events(channel,delivery_id,kind) WHERE delivery_id<>'';
 CREATE INDEX event_channel_seq ON events(channel,seq);
 CREATE INDEX event_channel_time ON events(channel,event_at,seq);
 CREATE INDEX event_channel_received ON events(channel,received_at,seq);
 CREATE TABLE capture_intervals(id INTEGER PRIMARY KEY,channel TEXT NOT NULL,session TEXT NOT NULL,transport TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER,heartbeat INTEGER NOT NULL,clean INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX capture_channel_time ON capture_intervals(channel,started);
 CREATE TABLE capture_gaps(id INTEGER PRIMARY KEY,channel TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER NOT NULL,cause TEXT NOT NULL,lost INTEGER);
 CREATE TABLE tombstones(channel TEXT NOT NULL,message_id TEXT NOT NULL,deleted_at INTEGER NOT NULL,PRIMARY KEY(channel,message_id));
 ` + moderationBoundariesDDL + `;
 ` + retentionStateDDL + `;`

// initialize creates a new store at schemaInitialized with a random identity.
func initialize(ctx context.Context, db *sql.DB) error {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return e
	}
	id := hex.EncodeToString(b)
	// auto_vacuum is fixed by the first CREATE TABLE, so it precedes the transaction.
	if _, err := db.ExecContext(ctx, "PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
		return err
	}
	return commitSchema(ctx, db, schemaInitialized, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, initialTablesDDL); err != nil {
			return err
		}
		if err := createStorePolicy(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO store_metadata(singleton,uuid) VALUES(1,?)", id)
		return err
	})
}

// migrate upgrades a store from schema `from` to schemaCurrent. Each version
// commits on its own, so an interrupted upgrade resumes at the next one.
// open passes the caller's context, not its startup timeout: a large store
// needs longer (schema 8 rewrites every events row), and a timed-out upgrade
// would roll back and fail again on every later open.
func migrate(ctx context.Context, db *sql.DB, from int) error {
	for _, m := range migrations {
		if m.to <= from {
			continue
		}
		if err := commitSchema(ctx, db, m.to, m.apply); err != nil {
			return err
		}
	}
	return nil
}

// startWriter switches an upgraded store to WAL and ends the capture
// intervals a crashed writer left open.
func startWriter(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=256; PRAGMA journal_size_limit=4194304;"); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, "UPDATE capture_intervals SET ended=heartbeat, clean=0 WHERE ended IS NULL")
	return err
}

// commitSchema runs apply and stamps version in one transaction.
func commitSchema(ctx context.Context, db *sql.DB, version int, apply func(context.Context, *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = apply(ctx, tx); err != nil {
		return err
	}
	// PRAGMA takes no bound parameters; version is a compile-time schema number.
	if _, err = tx.ExecContext(ctx, "PRAGMA user_version="+strconv.Itoa(version)); err != nil {
		return err
	}
	return tx.Commit()
}

func execMigration(ddl string) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, ddl)
		return err
	}
}

func createStorePolicy(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, storePolicyDDL); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO store_policy VALUES(1,?,?)", int64(DefaultRetentionAge), defaultMaxBytes)
	return err
}

// moderationColumns are the schema 8 copies of the payload fields that
// moderation and reply redaction match on, with the JSON path each one is
// backfilled from. The writer fills them on INSERT (PERF-001, PERF-002).
var moderationColumns = []struct{ name, path string }{
	{"author_id", "$.author.id"},
	{"author_login", "$.author.login"},
	{"reply_parent_id", "$.reply.parent_id"},
}

// moderationIndexesDDL indexes the schema 8 columns. Each partial index
// skips empty values; queries repeat that non-empty condition so SQLite can
// use it.
// event_deleted_notice serves the deleted user notice lookups on append.
const moderationIndexesDDL = `CREATE INDEX IF NOT EXISTS event_author_id ON events(channel,author_id) WHERE author_id<>'';
 CREATE INDEX IF NOT EXISTS event_author_login ON events(channel,author_login) WHERE author_login<>'';
 CREATE INDEX IF NOT EXISTS event_reply_parent ON events(channel,reply_parent_id) WHERE reply_parent_id<>'';
 CREATE INDEX IF NOT EXISTS event_deleted_notice ON events(channel,event_at) WHERE kind='user_notice' AND deleted=1`

// backfillBatchRows bounds the events seq range one backfill UPDATE covers,
// so no single statement walks the whole table. Measured at T-017 at the
// same speed as one table-wide UPDATE.
const backfillBatchRows = 10_000

// indexModerationColumns adds and backfills the schema 8 columns, then
// indexes them. Indexes come last, so the backfill does not maintain them
// row by row. It is idempotent, so a store whose
// user_version was lowered by hand upgrades again.
func indexModerationColumns(ctx context.Context, tx *sql.Tx) error {
	if err := addModerationColumns(ctx, tx); err != nil {
		return err
	}
	if err := backfillModerationColumns(ctx, tx); err != nil {
		return err
	}
	if err := blankDeletedReplyPreviews(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, moderationIndexesDDL)
	return err
}

func addModerationColumns(ctx context.Context, tx *sql.Tx) error {
	existing, err := eventColumns(ctx, tx)
	if err != nil {
		return err
	}
	for _, column := range moderationColumns {
		if existing[column.name] {
			continue
		}
		// DDL takes no bound parameters; the name is a compile-time constant.
		if _, err = tx.ExecContext(ctx, "ALTER TABLE events ADD COLUMN "+column.name+" TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	return nil
}

func eventColumns(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info('events')")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, rows.Err()
}

func backfillModerationColumns(ctx context.Context, tx *sql.Tx) error {
	assignments := make([]string, len(moderationColumns))
	for i, column := range moderationColumns {
		assignments[i] = column.name + "=COALESCE(json_extract(payload,'" + column.path + "'),'')"
	}
	update := "UPDATE events SET " + strings.Join(assignments, ",") + " WHERE seq>? AND seq<=?"
	var high int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM events").Scan(&high); err != nil {
		return err
	}
	for low := int64(0); low < high; low += backfillBatchRows {
		if _, err := tx.ExecContext(ctx, update, low, low+backfillBatchRows); err != nil {
			return err
		}
	}
	return nil
}

// blankDeletedReplyPreviews redacts the reply preview of rows that schema 7
// marked deleted without blanking it. Until schema 8 every moderation swept
// such rows; targeted moderation no longer does, so the upgrade does it once.
func blankDeletedReplyPreviews(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE events SET payload=json_set(payload,'$.reply.text','') WHERE deleted=1 AND json_type(payload,'$.reply')='object' AND json_extract(payload,'$.reply.text')<>''")
	return err
}
