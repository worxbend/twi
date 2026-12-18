package history

import (
	"errors"

	"github.com/worxbend/twi/internal/privatefs"
)

// ErrStorageFull is the error of a write the store refused for lack of
// space: the disk, the history budget or the maintenance reserve. Callers
// report it under the storage_full code.
var ErrStorageFull = errors.New("history storage full")

// ErrIncomplete is the error of a read whose selection the store cannot
// fully cover, such as a capture gap, pruned content or a channel without a
// healthy recorder.
var ErrIncomplete = errors.New("history coverage incomplete")

// ErrCursorExpired is the error of a cursor or cursor file the store no
// longer accepts: malformed, of another store or selection, or of a position
// pruned or beyond the store. Wrappers name the reason, never the cursor.
var ErrCursorExpired = errors.New("history cursor expired")

// ErrWriterBusy is the error of a writer open while another writer holds the
// store's lock.
var ErrWriterBusy = errors.New("history writer already active")

// ErrReadOnly is the error of every write to a store opened without the
// writer lock (sqlite.OpenContext).
var ErrReadOnly = errors.New("history opened read-only")

// InsecureFileError is a history file or directory that fails the private-file
// policy (ADR 0013). Its text is history's own user-facing message; it still
// matches privatefs.ErrInsecure and reports LocalFailure() for callers.
type InsecureFileError string

func (e InsecureFileError) Error() string      { return string(e) }
func (e InsecureFileError) Unwrap() error      { return privatefs.ErrInsecure }
func (e InsecureFileError) LocalFailure() bool { return true }
