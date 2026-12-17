package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/history"
)

// createSearch adds an external-content FTS index (schema 6).
// Triggers remove moderated and retained-away content in the same transaction.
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

// Search matches a literal phrase. FTS operators and SQL are never evaluated
// from user input. Results contain only retained, unmoderated messages.
func (s *Store) Search(ctx context.Context, phrase string, channels []string, limit int) ([]history.StoredRecord, error) {
	db, err := requireOpen(s)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(phrase) == "" || len(phrase) > 4096 || limit < 1 || limit > 1000 {
		return nil, errors.New("search requires a phrase up to 4096 bytes and limit between 1 and 1000")
	}
	match := `"` + strings.ReplaceAll(phrase, `"`, `""`) + `"`
	query := `SELECT ` + protectedPayloadColumns(s.schema) + ` FROM event_search f JOIN events e ON e.seq=f.rowid WHERE event_search MATCH ? AND ` + visibleMessageSQL(s.schema)
	args := []any{match}
	if len(channels) > 0 {
		inChannels, channelArgs := inList("e.channel", channels)
		query += " AND " + inChannels
		args = append(args, channelArgs...)
	}
	query += " ORDER BY e.seq DESC LIMIT ?"
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return decodeEvents(rows, s.uuid, limit)
}
