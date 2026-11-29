package history

import (
	"context"
	"errors"
	"testing"
)

// zeroUUID is a store identity no real store has; the golden cursors below
// were produced by the cursor codec before it left Store (ADR 0008).
const zeroUUID = "00000000000000000000000000000000"

func TestCursorEncodingIsStable(t *testing.T) {
	t.Parallel()
	s := &Store{uuid: zeroUUID}
	if got, want := s.Cursor(42), "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA6NDI"; got != want {
		t.Fatalf("Cursor(42) = %q, want %q", got, want)
	}
}

func TestParseCursorRejectsMalformedAndForeignCursors(t *testing.T) {
	t.Parallel()
	s := &Store{uuid: zeroUUID}
	for name, cursor := range map[string]string{
		"bad base64":   "not*base64",
		"foreign uuid": "MTExMTExMTExMTExMTExMTExMTExMTExMTExMTExMTE6NDI",
		"no separator": "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA",
		"negative seq": "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA6LTE",
		"bad seq":      "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA6eA",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := s.ParseCursor(context.Background(), cursor); !errors.Is(err, ErrCursorExpired) {
				t.Fatalf("ParseCursor(%q) error = %v, want ErrCursorExpired", cursor, err)
			}
		})
	}
}
