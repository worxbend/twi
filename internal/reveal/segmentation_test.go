package reveal

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
)

// TestRevealUnitsFollowTermtextClusters holds the typewriter to the
// segmentation the renderer measures and wraps by. An Indic conjunct, a ZWJ
// family, a keycap or a flag is one termtext cluster, so it must appear in
// one reveal step: a frame that ends inside it would draw a partial glyph the
// finished row never shows.
func TestRevealUnitsFollowTermtextClusters(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	cases := map[string]string{
		"devanagari conjuncts": "नमस्ते क्षि",
		"bengali conjunct":     "স্ক",
		"gujarati conjunct":    "ગ્ન",
		"zwj family":           "hi 👨‍👩‍👧 ok",
		"keycap":               "a1\uFE0F\u20E3b",
		"flags":                "🇺🇦🇯🇵",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			var boundaries []int
			end := 0
			for cluster := range termtext.Clusters(text) {
				end += len(cluster)
				boundaries = append(boundaries, end)
			}
			rows := []render.Row{{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: text}}}}
			if got, want := len(splitUnits(rows)), len(boundaries); got != want {
				t.Fatalf("splitUnits(%q) = %d units, want %d termtext clusters", text, got, want)
			}

			// One unit per tick: frame n shows the first n clusters.
			sequence := NewSequence(rows, cfg, now)
			for step, boundary := range boundaries {
				sequence.Advance(now.Add(time.Duration(step+1) * time.Millisecond))
				got := strings.Join(plainFrame(sequence.Frame()), "")
				if want := text[:boundary]; got != want {
					t.Fatalf("frame %d = %q, want %q: the frame must end on a termtext cluster", step+1, got, want)
				}
			}
			if !sequence.Done() {
				t.Fatalf("sequence not done after %d clusters", len(boundaries))
			}
		})
	}
}
