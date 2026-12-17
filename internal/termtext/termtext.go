// Package termtext measures and cuts text in terminal cells.
//
// Everything a terminal UI lays out is counted in cells rather than bytes or
// runes, because that is the only unit the screen has: one emoji is four
// bytes, one rune pair, one grapheme cluster -- and two cells wide. Every cut
// here follows one rule: never split a grapheme cluster, and drop a wide
// cluster that would cross the limit rather than half-draw it.
package termtext

import (
	"iter"
	"math"
	"strings"

	"github.com/rivo/uniseg"
)

// ellipsis marks text that Truncate shortened.
const ellipsis = "..."

// Width is how many terminal cells s occupies.
func Width(s string) int {
	return uniseg.StringWidth(s)
}

// Clusters yields the grapheme clusters of s with the cells each occupies:
// the pieces a reader perceives as single characters. A family emoji or a
// letter with a combining accent is one cluster.
func Clusters(s string) iter.Seq2[string, int] {
	return func(yield func(string, int) bool) {
		rest, state := s, -1
		for rest != "" {
			var cluster string
			var width int
			cluster, rest, width, state = uniseg.FirstGraphemeClusterInString(rest, state)
			if !yield(cluster, width) {
				return
			}
		}
	}
}

// Take returns the longest prefix of s that fits in cells.
func Take(s string, cells int) string {
	prefix, _ := takePrefix(s, cells)
	return prefix
}

// TakeWithWidth is Take that also reports the cells the prefix occupies, so
// a caller laying out a line does not walk the prefix again to measure it.
func TakeWithWidth(s string, cells int) (prefix string, used int) {
	return takePrefix(s, cells)
}

// takePrefix is Take that also reports the cells the prefix occupies.
func takePrefix(s string, cells int) (prefix string, used int) {
	if cells <= 0 {
		return "", 0
	}
	end := 0
	for cluster, width := range Clusters(s) {
		if used+width > cells {
			break
		}
		end += len(cluster)
		used += width
	}
	return s[:end], used
}

// TakeTail returns the longest suffix of s that fits in cells. It keeps the
// end of a growing line visible, such as a draft next to its caret.
func TakeTail(s string, cells int) string {
	if cells <= 0 {
		return ""
	}
	remaining := Width(s)
	start := 0
	for cluster, width := range Clusters(s) {
		if remaining <= cells {
			break
		}
		remaining -= width
		start += len(cluster)
	}
	return s[start:]
}

// Fit pads or cuts s so it occupies exactly cells, with no ellipsis.
func Fit(s string, cells int) string {
	if cells <= 0 {
		return ""
	}
	prefix, used := takePrefix(s, cells)
	return padTo(prefix, used, cells)
}

// FitEllipsis pads or truncates s so it occupies exactly cells. It is what
// keeps fixed-width fragments (avatars, badges, emotes) in their column no
// matter how long the text inside them turns out to be.
func FitEllipsis(s string, cells int) string {
	if cells <= 0 {
		return ""
	}
	out := s
	used := Width(out)
	if used > cells {
		out = Truncate(out, cells)
		used = Width(out)
	}
	return padTo(out, used, cells)
}

// padTo appends spaces to s, which occupies used cells, until it fills cells.
func padTo(s string, used, cells int) string {
	if used >= cells {
		return s
	}
	var builder strings.Builder
	builder.Grow(len(s) + cells - used)
	builder.WriteString(s)
	for range cells - used {
		builder.WriteByte(' ')
	}
	return builder.String()
}

// Truncate shortens s to at most limit cells, ending it with "..." when there
// is room for the ellipsis to be worth showing.
func Truncate(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if Width(s) <= limit {
		return s
	}
	if limit <= len(ellipsis) {
		return Take(s, limit)
	}
	return Take(s, limit-len(ellipsis)) + ellipsis
}

// TruncateToFraction returns the leading fraction of s, counted in grapheme
// clusters rather than cells. fraction is clamped to [0, 1].
func TruncateToFraction(s string, fraction float64) string {
	total := 0
	for range Clusters(s) {
		total++
	}
	keep := int(clampUnit(fraction) * float64(total))
	if keep <= 0 {
		return ""
	}
	if keep >= total {
		return s
	}
	end := 0
	for cluster := range Clusters(s) {
		if keep == 0 {
			break
		}
		end += len(cluster)
		keep--
	}
	return s[:end]
}

func clampUnit(value float64) float64 {
	if math.IsNaN(value) || value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

// WrapIndented greedily word-wraps text into lines no wider than width, each
// starting with indent. Runs of whitespace collapse to one space, and a word
// wider than the line is kept whole. Text without words yields one empty
// line, with no indent.
func WrapIndented(text, indent string, width int) []string {
	width = max(width-Width(indent), 1)
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	current := ""
	for _, word := range words {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if current != "" && Width(candidate) > width {
			lines = append(lines, indent+current)
			current = word
			continue
		}
		current = candidate
	}
	return append(lines, indent+current)
}
