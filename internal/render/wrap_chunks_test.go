package render

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/twitch"
)

func TestSegmentIntoSplitsOversizedCombiningClusterOnRuneBoundaries(t *testing.T) {
	// Test both odd and even base-rune byte lengths so the MaxUint16 boundary
	// lands both on a rune start and mid-rune for 2-byte combining marks.
	cases := []struct {
		name string
		base string
	}{
		{name: "ascii base", base: "a"},
		{name: "two-byte base", base: "é"},
		{name: "four-byte base", base: "🔥"},
	}
	const combiningMarks = 40_000
	tail := strings.Repeat("\u0301", combiningMarks)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.base + tail + " end"
			cells := segmentInto(text, nil)
			if len(cells) < 2 {
				t.Fatalf("len(cells) = %d, want split chunks for >64 KiB cluster", len(cells))
			}

			var rebuilt strings.Builder
			rebuilt.Grow(len(text))
			for i, cell := range cells {
				chunk := cell.cluster(text)
				if !utf8.ValidString(chunk) {
					t.Fatalf("cell %d produced invalid UTF-8 (offset=%d bytes=%d)", i, cell.offset, cell.bytes)
				}
				rebuilt.WriteString(chunk)
			}
			if rebuilt.String() != text {
				t.Fatalf("rebuilt length = %d, want %d (dropped or corrupted bytes)", rebuilt.Len(), len(text))
			}

			rows := Rows(twitch.ChatMessage{
				DisplayName: "alice",
				Type:        twitch.MessageTypeChat,
				Text:        text,
			}, DefaultOptions(40))
			var rendered strings.Builder
			for _, row := range rows {
				plain := row.Plain()
				if !utf8.ValidString(plain) {
					t.Fatalf("rendered row is invalid UTF-8")
				}
				rendered.WriteString(plain)
			}
			if !strings.Contains(rendered.String(), text) {
				t.Fatalf("rendered rows lost bytes from >64 KiB combining cluster")
			}
		})
	}
}

func TestClampCellWidth(t *testing.T) {
	if got := clampCellWidth(-3); got != 0 {
		t.Fatalf("clampCellWidth(-3) = %d, want 0", got)
	}
	if got := clampCellWidth(2); got != 2 {
		t.Fatalf("clampCellWidth(2) = %d, want 2", got)
	}
	if got := clampCellWidth(300); got != math.MaxUint8 {
		t.Fatalf("clampCellWidth(300) = %d, want %d", got, math.MaxUint8)
	}
}
