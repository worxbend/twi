package sqlite

import (
	"context"
	"errors"
	"github.com/worxbend/twi/internal/history"
	"testing"
	"time"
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
			if _, err := s.ParseCursor(context.Background(), cursor); !errors.Is(err, history.ErrCursorExpired) {
				t.Fatalf("ParseCursor(%q) error = %v, want ErrCursorExpired", cursor, err)
			}
		})
	}
}

func TestPositionRoundTripsThroughItsCursor(t *testing.T) {
	t.Parallel()
	p := history.Position{Store: zeroUUID, Seq: 42}
	if got := p.String(); got != (&Store{uuid: zeroUUID}).Cursor(42) {
		t.Fatalf("Position.String() = %q, want the Store cursor", got)
	}
	decoded, err := history.DecodeCursor(p.String(), zeroUUID)
	if err != nil || decoded != p {
		t.Fatalf("DecodeCursor = %+v, %v; want %+v", decoded, err, p)
	}
	if _, err = history.DecodeCursor(p.String(), "11111111111111111111111111111111"); !errors.Is(err, history.ErrCursorExpired) {
		t.Fatalf("foreign store error = %v, want ErrCursorExpired", err)
	}
}

func TestValidatePositionAcceptsOnlyRetainedSequences(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	if _, _, err := s.Append(ctx, message("alpha", "1", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	for seq, want := range map[int64]error{-1: history.ErrCursorExpired, 0: nil, 1: nil, 2: history.ErrCursorExpired} {
		if err := s.ValidatePosition(ctx, seq); !errors.Is(err, want) {
			t.Errorf("ValidatePosition(%d) = %v, want %v", seq, err, want)
		}
	}
}
