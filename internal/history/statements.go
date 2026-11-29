package history

import (
	"context"
	"database/sql"
	"errors"
)

// appendStatements are the statements every appended record runs. A writer
// prepares them once at open: re-parsing them per record cost about a third
// of AppendBatch CPU (PERF-016).
type appendStatements struct {
	tombstoned, behindBoundary, insertEvent *sql.Stmt
}

// prepareAppendStatements prepares the append statements on db. On an error
// it closes the ones it prepared.
func prepareAppendStatements(ctx context.Context, db *sql.DB) (*appendStatements, error) {
	var st appendStatements
	targets := []struct {
		stmt  **sql.Stmt
		query string
	}{
		{&st.tombstoned, tombstonedSQL},
		{&st.behindBoundary, behindBoundarySQL},
		{&st.insertEvent, insertEventSQL},
	}
	for _, target := range targets {
		stmt, err := db.PrepareContext(ctx, target.query)
		if err != nil {
			return nil, errors.Join(err, st.close())
		}
		*target.stmt = stmt
	}
	return &st, nil
}

// bind returns the statements for use inside tx. tx closes them when it ends.
func (st *appendStatements) bind(ctx context.Context, tx *sql.Tx) appendStatements {
	return appendStatements{
		tombstoned:     tx.StmtContext(ctx, st.tombstoned),
		behindBoundary: tx.StmtContext(ctx, st.behindBoundary),
		insertEvent:    tx.StmtContext(ctx, st.insertEvent),
	}
}

// close closes every prepared statement. A reader's nil set has none.
func (st *appendStatements) close() error {
	if st == nil {
		return nil
	}
	var errs []error
	for _, stmt := range []*sql.Stmt{st.tombstoned, st.behindBoundary, st.insertEvent} {
		if stmt != nil {
			errs = append(errs, stmt.Close())
		}
	}
	return errors.Join(errs...)
}
