package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// highWaterExpr is the newest sequence the store ever assigned, including
// rows retention has since deleted. It is 0 for a store that never held one.
const highWaterExpr = "COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0)"

// waterMarks returns the newest pruned sequence and the high-water mark.
func waterMarks(ctx context.Context, q sqlQuerier) (low, high int64, err error) {
	err = q.QueryRowContext(ctx, "SELECT low_water,"+highWaterExpr+" FROM store_metadata").Scan(&low, &high)
	return low, high, err
}

// storedEvent is one events row as protectedPayloadColumns selects it.
type storedEvent struct {
	seq                   int64
	payload               []byte
	deleted, replyDeleted bool
}

// decode rebuilds the stored record of the store with uuid. The payload omits
// the sequence, so seq restores it; deleted and replyDeleted enforce
// redaction even where the payload predates it (legacy schema 6 reads).
func (e storedEvent) decode(uuid string) (history.StoredRecord, error) {
	stored := history.StoredRecord{Seq: e.seq}
	r := &stored.Record
	if err := json.Unmarshal(e.payload, r); err != nil {
		return stored, err
	}
	r.Source = automation.SourceHistory
	protectDecoded(r, e.deleted, e.replyDeleted)
	cursor := history.Position{Store: uuid, Seq: e.seq}.String()
	r.Cursor = &cursor
	return stored, nil
}

// decodeEvents decodes every row of a protectedPayloadColumns select from the
// store with uuid. A scan or decode error discards the rows read so far; an
// iteration error returns them with it. sizeHint, an upper bound on the rows,
// sizes the result on the first row, so a query with no rows stays nil.
func decodeEvents(rows *sql.Rows, uuid string, sizeHint int) ([]history.StoredRecord, error) {
	var out []history.StoredRecord
	for rows.Next() {
		var e storedEvent
		if err := rows.Scan(&e.seq, &e.payload, &e.deleted, &e.replyDeleted); err != nil {
			return nil, err
		}
		r, err := e.decode(uuid)
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = make([]history.StoredRecord, 0, sizeHint)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// inList is the condition "column IN (?,...)" with one bound value per entry
// of values, and those values as arguments. values must not be empty.
func inList(column string, values []string) (string, []any) {
	marks := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		marks[i] = "?"
		args[i] = value
	}
	return column + " IN (" + strings.Join(marks, ",") + ")", args
}
