package history_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/history"
)

// cursorErrorReasons are the only reasons DecodeCursor gives. It never
// quotes the cursor it rejects.
var cursorErrorReasons = []string{"malformed cursor", "cursor of another store", "malformed cursor position"}

// FuzzDecodeCursor holds the opaque cursor of ADR 0008 to a round trip: the
// cursor of every position of a store decodes to that position. Any other
// string decodes to a position of the store whose own cursor round trips, or
// fails as ErrCursorExpired with a fixed reason. Store identities never hold
// ":", the separator, so the round trip covers only those.
func FuzzDecodeCursor(f *testing.F) {
	const store = "00000000-0000-4000-8000-000000000001"
	f.Add(store, int64(42), "")
	f.Add(store, int64(0), history.Position{Store: store, Seq: 7}.String())
	f.Add("other", int64(-1), "%%%")
	f.Add("", int64(math.MaxInt64), "OjE")
	f.Add("a", int64(1), "YToxOjI")
	f.Add("a", int64(1), "YTorMQ")
	f.Fuzz(func(t *testing.T, store string, seq int64, cursor string) {
		if seq >= 0 && !strings.Contains(store, ":") {
			want := history.Position{Store: store, Seq: seq}
			if got, err := history.DecodeCursor(want.String(), store); err != nil || got != want {
				t.Fatalf("DecodeCursor(%q) = %+v, %v; want %+v", want.String(), got, err, want)
			}
		}
		got, err := history.DecodeCursor(cursor, store)
		if err != nil {
			reason, _ := strings.CutPrefix(err.Error(), history.ErrCursorExpired.Error()+": ")
			if !errors.Is(err, history.ErrCursorExpired) || !slices.Contains(cursorErrorReasons, reason) {
				t.Fatalf("DecodeCursor(%q) error = %q, want ErrCursorExpired with a fixed reason", cursor, err)
			}
			return
		}
		if got.Store != store || got.Seq < 0 {
			t.Fatalf("DecodeCursor(%q, %q) = %+v, a position outside the store", cursor, store, got)
		}
		if again, err := history.DecodeCursor(got.String(), store); err != nil || again != got {
			t.Fatalf("cursor %q of %+v decodes to %+v, %v", got.String(), got, again, err)
		}
	})
}
