package sqlite

import (
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/history"
	"modernc.org/sqlite"
)

// sqliteCodeFull is SQLite's primary result code SQLITE_FULL (database or disk is full).
const sqliteCodeFull = 13

func storageError(err error) error {
	if databaseError, ok := errors.AsType[*sqlite.Error](err); ok && databaseError.Code()&255 == sqliteCodeFull {
		return fmt.Errorf("%w: SQLite write exhausted capacity", history.ErrStorageFull)
	}
	return err
}
