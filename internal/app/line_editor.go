package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
)

// lineEditor is the one model of an editable single line of text, so every
// input agrees on what a keystroke does: inserted text is sanitized, a cap
// lands on a grapheme-cluster boundary, and backspace removes one
// user-perceived character rather than one rune. Splitting a cluster would
// leave a dangling skin-tone modifier, regional indicator or ZWJ in text
// that can be sent to Twitch.
type lineEditor struct {
	text     string
	maxRunes int // 0 means no cap
}

// insert appends typed or pasted text. capped reports whether the cap cut
// any of it. Text already in the editor is never removed: a combining mark
// that would merge with the last character and overflow the cap is refused
// instead of taking that character with it.
func (e *lineEditor) insert(text string) (capped bool) {
	combined := e.text + sanitizeTypedText(text)
	if e.maxRunes > 0 {
		combined, capped = truncateRunesAtClusterBoundary(combined, e.maxRunes)
	}
	if len(combined) < len(e.text) {
		combined = e.text
	}
	e.text = combined
	return capped
}

// backspace removes the last grapheme cluster.
func (e *lineEditor) backspace() {
	e.text = deleteLastGrapheme(e.text)
}

// handleKey applies the editing keys every input shares: backspace and
// ctrl+h remove a grapheme cluster, ctrl+u clears the line, and space or any
// other text is inserted. Other keys leave the line alone.
func (e *lineEditor) handleKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "backspace", "ctrl+h":
		e.backspace()
	case "ctrl+u":
		e.text = ""
	case "space":
		e.insert(" ")
	default:
		e.insert(msg.Text)
	}
}

func (e lineEditor) String() string {
	return e.text
}

// deleteLastGrapheme returns text without its last grapheme cluster.
func deleteLastGrapheme(text string) string {
	last := 0
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		last, _ = graphemes.Positions()
	}
	return text[:last]
}

// sanitizeTypedText makes typed or pasted text safe to keep in a single-line
// input. Line breaks and tabs become spaces, because the line is sent or
// saved as one line. Every other control character is dropped: it has no
// meaning in chat, a title or a search, and a terminal would interpret it
// when the text is rendered later.
func sanitizeTypedText(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		default:
			return r
		}
	}, text)
}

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
