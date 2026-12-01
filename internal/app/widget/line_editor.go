package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/termtext"
)

// lineEditor is the one model of an editable single line of text, so every
// input agrees on what a keystroke does: inserted text is sanitized, a cap
// lands on a grapheme-cluster boundary, and backspace removes one
// user-perceived character rather than one rune. Splitting a cluster would
// leave a dangling skin-tone modifier, regional indicator or ZWJ in text
// that can be sent to Twitch.
type LineEditor struct {
	Text     string
	MaxRunes int // 0 means no cap
}

// insert appends typed or pasted text. capped reports whether the cap cut
// any of it. Text already in the editor is never removed: a combining mark
// that would merge with the last character and overflow the cap is refused
// instead of taking that character with it.
func (e *LineEditor) Insert(text string) (capped bool) {
	combined := e.Text + SanitizeTypedText(text)
	if e.MaxRunes > 0 {
		combined, capped = TruncateRunesAtClusterBoundary(combined, e.MaxRunes)
	}
	if len(combined) < len(e.Text) {
		combined = e.Text
	}
	e.Text = combined
	return capped
}

// backspace removes the last grapheme cluster.
func (e *LineEditor) Backspace() {
	e.Text = DeleteLastGrapheme(e.Text)
}

// handleKey applies the editing keys every input shares: backspace and
// ctrl+h remove a grapheme cluster, ctrl+u clears the line, and space or any
// other text is inserted. Other keys leave the line alone.
func (e *LineEditor) HandleKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "backspace", "ctrl+h":
		e.Backspace()
	case "ctrl+u":
		e.Text = ""
	case "space":
		e.Insert(" ")
	default:
		e.Insert(msg.Text)
	}
}

func (e LineEditor) String() string {
	return e.Text
}

// deleteLastGrapheme returns text without its last grapheme cluster.
func DeleteLastGrapheme(text string) string {
	last, offset := 0, 0
	for cluster := range termtext.Clusters(text) {
		last = offset
		offset += len(cluster)
	}
	return text[:last]
}

// sanitizeTypedText makes typed or pasted text safe to keep in a single-line
// input. Line breaks and tabs become spaces, because the line is sent or
// saved as one line. Every other control character is dropped: it has no
// meaning in chat, a title or a search, and a terminal would interpret it
// when the text is rendered later.
func SanitizeTypedText(text string) string {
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
func TruncateRunesAtClusterBoundary(text string, maxRunes int) (truncated string, capped bool) {
	runes, cut := 0, 0
	for cluster := range termtext.Clusters(text) {
		clusterRunes := utf8.RuneCountInString(cluster)
		if runes+clusterRunes > maxRunes {
			return text[:cut], true
		}
		runes += clusterRunes
		cut += len(cluster)
	}
	return text, false
}
