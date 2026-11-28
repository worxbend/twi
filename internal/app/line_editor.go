package app

import (
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// truncateRunesAtClusterBoundary caps text at maxRunes runes, the unit
// Twitch's message limit counts in, without cutting through a grapheme
// cluster: splitting a ZWJ sequence or a flag's regional indicators would
// leave the composer holding a broken glyph. The cap lands on the last
// cluster that still fits. capped reports whether anything was cut.
func truncateRunesAtClusterBoundary(text string, maxRunes int) (truncated string, capped bool) {
	runes := 0
	cut := len(text)
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		from, to := graphemes.Positions()
		clusterRunes := utf8.RuneCountInString(text[from:to])
		if runes+clusterRunes > maxRunes {
			cut = from
			capped = true
			break
		}
		runes += clusterRunes
	}
	return text[:cut], capped
}
