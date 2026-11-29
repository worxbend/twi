package history

import (
	"encoding/base64"
	"strconv"
	"strings"
)

// Position is a place in one store's sequence: the store's identity and a
// sequence number. Its String form is the opaque cursor of ADR 0008, which
// no other store accepts.
type Position struct {
	Store string
	Seq   int64
}

// String is the opaque cursor of p: unpadded base64url of "store:seq".
func (p Position) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.Store + ":" + strconv.FormatInt(p.Seq, 10)))
}

// DecodeCursor reads a cursor of the store whose identity is store. A
// malformed cursor, a cursor of another store, or a negative sequence is
// ErrCursorExpired. Whether the store still retains the position is the
// store's check (ValidatePosition).
func DecodeCursor(cursor, store string) (Position, error) {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return Position{}, ErrCursorExpired
	}
	parts := strings.Split(string(b), ":")
	if len(parts) != 2 || parts[0] != store {
		return Position{}, ErrCursorExpired
	}
	seq, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || seq < 0 {
		return Position{}, ErrCursorExpired
	}
	return Position{Store: store, Seq: seq}, nil
}
