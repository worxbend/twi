package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/termtext"
)

// LineEditor is the one model of an editable single line of text, so every
// input agrees on what a keystroke does: inserted text is sanitized, a cap
// lands on a grapheme-cluster boundary, and cursor movement and deletion act
// on user-perceived grapheme clusters rather than raw runes. Splitting a
// cluster would leave a dangling skin-tone modifier, regional indicator or
// ZWJ in text that can be sent to Twitch.
type LineEditor struct {
	Text     string
	MaxRunes int // 0 means no cap
	// cursorFromEnd is the byte distance of the cursor from len(Text). Its
	// zero value places the cursor at the end of Text, so a struct literal
	// LineEditor{Text: "gg"} starts ready to append.
	cursorFromEnd int
}

// Cursor returns the cursor's byte offset in Text, always on a grapheme
// cluster boundary in [0, len(Text)].
func (e LineEditor) Cursor() int {
	if e.cursorFromEnd <= 0 {
		return len(e.Text)
	}
	if e.cursorFromEnd >= len(e.Text) {
		return 0
	}
	return snapClusterBoundary(e.Text, len(e.Text)-e.cursorFromEnd)
}

// BeforeCursor returns the text left of the cursor.
func (e LineEditor) BeforeCursor() string {
	return e.Text[:e.Cursor()]
}

// AfterCursor returns the text at and right of the cursor.
func (e LineEditor) AfterCursor() string {
	return e.Text[e.Cursor():]
}

// SetText replaces the line and places the cursor at its end.
func (e *LineEditor) SetText(text string) {
	e.Text = text
	e.cursorFromEnd = 0
}

// SetCursor moves the cursor to byteOffset, clamped and snapped to a
// grapheme-cluster boundary.
func (e *LineEditor) SetCursor(byteOffset int) {
	pos := snapClusterBoundary(e.Text, byteOffset)
	e.cursorFromEnd = len(e.Text) - pos
}

// CursorFromEnd returns the cursor's byte distance back from len(Text).
func (e LineEditor) CursorFromEnd() int {
	return len(e.Text) - e.Cursor()
}

// SetCursorFromEnd sets the cursor's byte distance back from len(Text),
// clamped and snapped to a grapheme-cluster boundary.
func (e *LineEditor) SetCursorFromEnd(distance int) {
	if distance <= 0 {
		e.cursorFromEnd = 0
		return
	}
	if distance >= len(e.Text) {
		e.cursorFromEnd = len(e.Text)
		return
	}
	e.SetCursor(len(e.Text) - distance)
}

// Clear empties the line and resets the cursor to 0.
func (e *LineEditor) Clear() {
	e.Text = ""
	e.cursorFromEnd = 0
}

// Insert inserts typed or pasted text at the cursor. capped reports whether
// the cap cut any of it. Text already in the editor is never removed: a
// combining mark that would merge with the character before the cursor and
// overflow the cap is refused instead of taking that character with it.
func (e *LineEditor) Insert(text string) (capped bool) {
	clean := SanitizeTypedText(text)
	if clean == "" {
		return false
	}
	pos := e.Cursor()
	before, after := e.Text[:pos], e.Text[pos:]
	combinedBefore := before + clean
	if e.MaxRunes > 0 {
		budget := max(e.MaxRunes-utf8.RuneCountInString(after), 0)
		combinedBefore, capped = truncateRunesAtClusterBoundary(combinedBefore, budget)
		if len(combinedBefore) < len(before) {
			combinedBefore = before
		}
	}
	e.Text = combinedBefore + after
	e.cursorFromEnd = len(after)
	return capped
}

// Backspace removes the grapheme cluster immediately before the cursor.
func (e *LineEditor) Backspace() {
	pos := e.Cursor()
	if pos == 0 {
		return
	}
	prev := prevClusterBoundary(e.Text[:pos])
	after := e.Text[pos:]
	e.Text = e.Text[:prev] + after
	e.cursorFromEnd = len(after)
}

// Delete removes the grapheme cluster immediately at/after the cursor.
func (e *LineEditor) Delete() {
	pos := e.Cursor()
	if pos >= len(e.Text) {
		return
	}
	next := nextClusterBoundary(e.Text, pos)
	e.Text = e.Text[:pos] + e.Text[next:]
	e.cursorFromEnd = len(e.Text) - pos
}

// MoveLeft moves the cursor left by one grapheme cluster.
func (e *LineEditor) MoveLeft() {
	pos := e.Cursor()
	if pos == 0 {
		return
	}
	e.cursorFromEnd = len(e.Text) - prevClusterBoundary(e.Text[:pos])
}

// MoveRight moves the cursor right by one grapheme cluster.
func (e *LineEditor) MoveRight() {
	pos := e.Cursor()
	if pos >= len(e.Text) {
		return
	}
	e.cursorFromEnd = len(e.Text) - nextClusterBoundary(e.Text, pos)
}

// MoveStart moves the cursor to the start of the line.
func (e *LineEditor) MoveStart() {
	e.cursorFromEnd = len(e.Text)
}

// MoveEnd moves the cursor to the end of the line.
func (e *LineEditor) MoveEnd() {
	e.cursorFromEnd = 0
}

// MoveWordLeft moves the cursor to the start of the previous word.
func (e *LineEditor) MoveWordLeft() {
	pos := e.Cursor()
	if pos == 0 {
		return
	}
	e.cursorFromEnd = len(e.Text) - wordLeftBoundary(e.Text[:pos])
}

// MoveWordRight moves the cursor past the end of the next word.
func (e *LineEditor) MoveWordRight() {
	pos := e.Cursor()
	if pos >= len(e.Text) {
		return
	}
	e.cursorFromEnd = len(e.Text) - wordRightBoundary(e.Text, pos)
}

// DeleteWordBackward removes the word (and any trailing spaces) before the cursor.
func (e *LineEditor) DeleteWordBackward() {
	pos := e.Cursor()
	if pos == 0 {
		return
	}
	target := wordLeftBoundary(e.Text[:pos])
	after := e.Text[pos:]
	e.Text = e.Text[:target] + after
	e.cursorFromEnd = len(after)
}

// ApplyKey applies the editing and cursor-movement keys every LineEditor
// shares, reporting whether the key was handled and whether insertion hit
// MaxRunes. ctrl+e is intentionally left unbound because the shell binds it
// globally to the emote picker; end and alt+e jump to the end of the line.
func (e *LineEditor) ApplyKey(msg tea.KeyPressMsg) (handled, capped bool) {
	switch msg.String() {
	case "left":
		e.MoveLeft()
		return true, false
	case "right":
		e.MoveRight()
		return true, false
	case "home", "ctrl+a":
		e.MoveStart()
		return true, false
	case "end", "alt+e":
		e.MoveEnd()
		return true, false
	case "alt+b", "ctrl+left", "alt+left":
		e.MoveWordLeft()
		return true, false
	case "alt+f", "ctrl+right", "alt+right":
		e.MoveWordRight()
		return true, false
	case "backspace", "ctrl+h":
		e.Backspace()
		return true, false
	case "delete":
		e.Delete()
		return true, false
	case "ctrl+w", "alt+backspace":
		e.DeleteWordBackward()
		return true, false
	case "ctrl+u":
		e.Clear()
		return true, false
	case "space":
		return true, e.Insert(" ")
	default:
		if msg.Text == "" {
			return false, false
		}
		return true, e.Insert(msg.Text)
	}
}

// HandleKey applies the editing keys every input shares.
func (e *LineEditor) HandleKey(msg tea.KeyPressMsg) {
	e.ApplyKey(msg)
}

func (e LineEditor) String() string {
	return e.Text
}

// DeleteLastGrapheme returns text without its last grapheme cluster.
func DeleteLastGrapheme(text string) string {
	return text[:prevClusterBoundary(text)]
}

func prevClusterBoundary(text string) int {
	last, offset := 0, 0
	for cluster := range termtext.Clusters(text) {
		last = offset
		offset += len(cluster)
	}
	return last
}

func nextClusterBoundary(text string, pos int) int {
	for cluster := range termtext.Clusters(text[pos:]) {
		return pos + len(cluster)
	}
	return len(text)
}

func snapClusterBoundary(text string, target int) int {
	if target <= 0 {
		return 0
	}
	if target >= len(text) {
		return len(text)
	}
	offset := 0
	for cluster := range termtext.Clusters(text) {
		if offset == target || offset+len(cluster) > target {
			return offset
		}
		offset += len(cluster)
	}
	return len(text)
}

func wordLeftBoundary(before string) int {
	type span struct {
		start int
		space bool
	}
	var spans []span
	offset := 0
	for cluster := range termtext.Clusters(before) {
		spans = append(spans, span{start: offset, space: isSpaceCluster(cluster)})
		offset += len(cluster)
	}
	i := len(spans)
	for i > 0 && spans[i-1].space {
		i--
	}
	for i > 0 && !spans[i-1].space {
		i--
	}
	if i == len(spans) {
		return len(before)
	}
	return spans[i].start
}

func wordRightBoundary(text string, pos int) int {
	offset := pos
	inWord := false
	for cluster := range termtext.Clusters(text[pos:]) {
		space := isSpaceCluster(cluster)
		if !inWord && !space {
			inWord = true
		} else if inWord && space {
			return offset
		}
		offset += len(cluster)
	}
	return len(text)
}

func isSpaceCluster(cluster string) bool {
	r, _ := utf8.DecodeRuneInString(cluster)
	return unicode.IsSpace(r)
}

// SanitizeTypedText makes typed or pasted text safe to keep in a single-line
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
func truncateRunesAtClusterBoundary(text string, maxRunes int) (truncated string, capped bool) {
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
