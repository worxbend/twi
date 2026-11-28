package render

// Terminal cell arithmetic lives in termtext. The wrappers below keep the
// names that author.go and badges.go still call; inline them there and
// delete them once T-078 and T-084 have landed.

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// fitCells pads or truncates value so it occupies exactly width cells.
func fitCells(value string, width int) string {
	return termtext.FitEllipsis(value, width)
}

// takeCells returns the longest prefix of value that fits in limit cells.
func takeCells(value string, limit int) string {
	return termtext.Take(value, limit)
}

// graphemeStrings splits text into grapheme clusters: the pieces a reader
// perceives as single characters, which is what the renderer must not break
// apart. A family emoji or a letter with a combining accent is one element.
func graphemeStrings(value string) []string {
	out := make([]string, 0, len(value))
	for cluster := range termtext.Clusters(value) {
		out = append(out, cluster)
	}
	return out
}

// fragmentsWidth totals the cells a run of fragments reserves.
func fragmentsWidth(fragments []Fragment) int {
	width := 0
	for _, fragment := range fragments {
		width += fragment.Width()
	}
	return width
}

// textWidth is how many terminal cells a string occupies.
func textWidth(value string) int {
	return termtext.Width(value)
}

// isMentionPart reports whether a cluster can be part of a Twitch login, which
// is how the renderer finds where an "@name" mention ends.
func isMentionPart(cluster string) bool {
	for _, r := range cluster {
		return twitch.IsLoginRune(r)
	}
	return false
}

// emptyFallback substitutes fallback for an empty value.
func emptyFallback(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// compactWhitespace collapses every run of whitespace, newlines included, into
// a single space, so quoted text stays on one line.
func compactWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
