package sqlite

import (
	"context"
	"database/sql"
	"errors"
)

// appendStatements are the statements appended records run. A writer
// prepares them once at open: re-parsing them per record cost about a third
// of AppendBatch CPU (PERF-016), and re-parsing the two reply lookups nearly
// a quarter of a reply batch's time.
type appendStatements struct {
	tombstoned, erased, insertEvent, replyParentState, channelHasBoundary *sql.Stmt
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
		{&st.erased, erasedSQL},
		{&st.insertEvent, insertEventSQL},
		{&st.replyParentState, replyParentStateSQL},
		{&st.channelHasBoundary, channelHasBoundarySQL},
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
		tombstoned:         tx.StmtContext(ctx, st.tombstoned),
		erased:             tx.StmtContext(ctx, st.erased),
		insertEvent:        tx.StmtContext(ctx, st.insertEvent),
		replyParentState:   tx.StmtContext(ctx, st.replyParentState),
		channelHasBoundary: tx.StmtContext(ctx, st.channelHasBoundary),
	}
}

// close closes every prepared statement. A reader's nil set has none.
func (st *appendStatements) close() error {
	if st == nil {
		return nil
	}
	var errs []error
	for _, stmt := range []*sql.Stmt{st.tombstoned, st.erased, st.insertEvent, st.replyParentState, st.channelHasBoundary} {
		if stmt != nil {
			errs = append(errs, stmt.Close())
		}
	}
	return errors.Join(errs...)
}
