package sqlite

import (
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/history"
	"modernc.org/sqlite"
)

func storageError(err error) error {
	var databaseError *sqlite.Error
	if errors.As(err, &databaseError) && databaseError.Code()&255 == 13 {
		return fmt.Errorf("%w: SQLite write exhausted capacity", history.ErrStorageFull)
	}
	return err
}
