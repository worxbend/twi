package render

import (
	"strings"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/twitch"
)

// fragmentsWidth totals the cells a run of fragments reserves.
func fragmentsWidth(fragments []Fragment) int {
	width := 0
	for _, fragment := range fragments {
		width += fragment.Width()
	}
	return width
}

// isMentionPart reports whether a cluster can be part of a Twitch login, which
// is how the renderer finds where an "@name" mention ends.
func isMentionPart(cluster string) bool {
	r, size := utf8.DecodeRuneInString(cluster)
	return size > 0 && size == len(cluster) && twitch.IsMentionRune(r)
}

// compactWhitespace collapses every run of whitespace, newlines included, into
// a single space, so quoted text stays on one line.
func compactWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
