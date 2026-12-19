package sqlite

import (
	"context"
	"database/sql"
	"strings"

	"github.com/worxbend/twi/internal/history"
)

// createSearch adds the schema 6 FTS5 message index. It is not an
// external-content table: FTS5 keeps its own copy of each visible message's
// text, under rowid events.seq. Triggers remove moderated and retained-away
// content in the same transaction.
func createSearch(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, searchSchemaDDL)
	return err
}

// searchSchemaDDL creates the schema 6 search index and its triggers. SQLite
// stores the trigger text, so it must not change.
var searchSchemaDDL = `
 CREATE VIRTUAL TABLE event_search USING fts5(text,channel UNINDEXED,tokenize='unicode61');
 INSERT INTO event_search(rowid,text,channel) SELECT seq,` + jsonExtract("payload", pathText) + `,channel FROM events WHERE kind='message' AND deleted=0;
 CREATE TRIGGER event_search_insert AFTER INSERT ON events WHEN NEW.kind='message' AND NEW.deleted=0 BEGIN INSERT INTO event_search(rowid,text,channel) VALUES(NEW.seq,` + jsonExtract("NEW.payload", pathText) + `,NEW.channel); END;
 CREATE TRIGGER event_search_delete AFTER DELETE ON events BEGIN DELETE FROM event_search WHERE rowid=OLD.seq; END;
 CREATE TRIGGER event_search_update AFTER UPDATE OF payload,deleted ON events BEGIN DELETE FROM event_search WHERE rowid=OLD.seq; INSERT INTO event_search(rowid,text,channel) SELECT NEW.seq,` + jsonExtract("NEW.payload", pathText) + `,NEW.channel WHERE NEW.kind='message' AND NEW.deleted=0; END;`

// Search matches a literal phrase (or quoted prefix when q.Prefix is set) over
// retained, visible messages, filtered by channels, author and received time.
// FTS5 operators and SQL are never evaluated from user input.
func (s *Store) Search(ctx context.Context, q history.SearchQuery) ([]history.StoredRecord, error) {
	db, err := requireOpen(s)
	if err != nil {
		return nil, err
	}
	if err := q.Validate(); err != nil {
		return nil, err
	}
	query, args := searchQuery(s.schema, q)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return decodeEvents(rows, s.uuid, q.Limit)
}

// ftsMatch encodes phrase as one quoted FTS5 phrase so FTS operators and SQL
// syntax are never evaluated from user input. When prefix is true, a single
// trailing * turns the quoted phrase into an FTS5 prefix query.
func ftsMatch(phrase string, prefix bool) string {
	match := `"` + strings.ReplaceAll(phrase, `"`, `""`) + `"`
	if prefix {
		match += `*`
	}
	return match
}

// searchQuery builds Search's statement for q. CROSS JOIN pins the join order
// so SQLite always drives from event_search and reads events by primary key;
// without it, a store with no ANALYZE statistics picks event_channel_received
// on channel+time filters and runs per-row FTS5 probes plus a temp B-tree.
// SearchNewest walks f.rowid DESC with no temp B-tree; SearchRelevance orders
// by BM25 with newest-first tie-breaking.
func searchQuery(schema int, q history.SearchQuery) (string, []any) {
	where := []string{"event_search MATCH ?", visibleMessageSQL(schema)}
	args := []any{ftsMatch(q.Query, q.Prefix)}
	if len(q.Channels) > 0 {
		inChannels, channelArgs := inList("e.channel", q.Channels)
		where = append(where, inChannels)
		args = append(args, channelArgs...)
	}
	if q.Author != "" {
		if schema >= schemaModerationColumns {
			where = append(where, "e.author_login=? AND e.author_login<>''")
		} else {
			where = append(where, jsonExtract("e.payload", pathAuthorLogin)+"=?")
		}
		args = append(args, q.Author)
	}
	if !q.Since.IsZero() {
		where = append(where, "e.received_at>=?")
		args = append(args, q.Since.UnixNano())
	}
	if !q.Until.IsZero() {
		where = append(where, "e.received_at<?")
		args = append(args, q.Until.UnixNano())
	}
	orderBy := "f.rowid DESC"
	if q.Order == history.SearchRelevance {
		orderBy = "bm25(event_search), f.rowid DESC"
	}
	query := `SELECT ` + protectedPayloadColumns(schema) +
		` FROM event_search f CROSS JOIN events e ON e.seq=f.rowid WHERE ` +
		strings.Join(where, " AND ") + ` ORDER BY ` + orderBy + ` LIMIT ?`
	return query, append(args, q.Limit)
}
