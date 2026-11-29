package history

import "errors"

var ErrStorageFull = errors.New("storage_full")
var ErrIncomplete = errors.New("history_incomplete")
var ErrCursorExpired = errors.New("cursor_expired")
var ErrWriterBusy = errors.New("history writer already active")

// ErrReadOnly is the error of every write to a store opened without the
// writer lock (Open).
var ErrReadOnly = errors.New("history opened read-only")
