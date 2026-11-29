package render

import (
	"strings"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// graphemeStrings splits text into grapheme clusters: the pieces a reader
// perceives as single characters, which is what the renderer must not break
// apart. A family emoji or a letter with a combining accent is one element.
func graphemeStrings(value string) []string {
	// A cluster holds at least one rune, so the rune count bounds the cluster
	// count; the byte length overshoots it up to four times for non-ASCII.
	out := make([]string, 0, utf8.RuneCountInString(value))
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

// isMentionPart reports whether a cluster can be part of a Twitch login, which
// is how the renderer finds where an "@name" mention ends.
func isMentionPart(cluster string) bool {
	for _, r := range cluster {
		return twitch.IsMentionRune(r)
	}
	return false
}

// mentionEnd returns the offset where the run of login clusters starting at
// from ends, or from itself when the cluster there cannot be part of a login.
func mentionEnd(text string, from int) int {
	end := from
	for cluster := range termtext.Clusters(text[from:]) {
		if !isMentionPart(cluster) {
			break
		}
		end += len(cluster)
	}
	return end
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
