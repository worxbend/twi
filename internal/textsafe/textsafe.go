// Package textsafe strips the characters that let remote text take over the
// terminal it is displayed in.
//
// twi draws text it did not write: chat messages, display names, notices,
// stream titles. A terminal does not distinguish "text to show" from
// "commands to obey" -- an ESC (0x1b) in the middle of a message starts an
// escape sequence, and everything after it is interpreted rather than
// printed. A chatter who types the right bytes could move the cursor, clear
// the screen, rewrite the window title, or, on some terminal emulators, worse.
// Nothing about the message looks unusual to the person sending it.
//
// So every string that reaches the screen from outside is passed through
// Display first, at ingest: the Twitch adapters apply it to every display
// field when they normalize wire data into twitch types, so normalized text
// is display-safe wherever twi stores, forwards or draws it. The renderer
// applies it again as defence in depth. See docs/adr/0012.
package textsafe

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// isBidiControl reports whether r is one of the Unicode formatting characters
// that reorder the text around them. They are not control characters in the
// C0/C1 sense and they print as nothing, but they let one string display as
// another -- the trick behind lookalike usernames and "trojan source" -- so
// display text does without them.
//
// Zero-width joiners (U+200D), zero-width non-joiners (U+200C) and variation
// selectors are deliberately absent from this list: emoji are built out of
// them and twi renders emoji on purpose.
func isBidiControl(r rune) bool {
	switch r {
	case '\u061c', '\u200e', '\u200f': // ARABIC LETTER MARK, LEFT-TO-RIGHT MARK, RIGHT-TO-LEFT MARK
		return true
	case '\u202a', '\u202b', '\u202c', '\u202d', '\u202e': // embeddings and overrides
		return true
	case '\u2066', '\u2067', '\u2068', '\u2069': // isolates
		return true
	}
	return false
}

// isLineSeparator reports LINE SEPARATOR and PARAGRAPH SEPARATOR. Unicode
// line breaking (UAX #14) makes both mandatory breaks, so wrapping code that
// follows it would start a new row in the middle of one chat message.
func isLineSeparator(r rune) bool {
	return r == '\u2028' || r == '\u2029'
}

// unsafeAt reports whether r, decoded at byte offset i of value, is dropped
// for display. Ranging over a string yields utf8.RuneError both for a
// well-formed U+FFFD and for a byte that is not valid UTF-8; only the second
// is dropped. A lone 0x9b is an 8-bit CSI to terminals that honour C1
// controls, and it is not a control rune once decoded.
func unsafeAt(value string, i int, r rune) bool {
	if r == utf8.RuneError {
		_, size := utf8.DecodeRuneInString(value[i:])
		return size == 1
	}
	// unicode.IsControl covers C0 (including ESC), DEL, and C1.
	return unicode.IsControl(r) || isBidiControl(r) || isLineSeparator(r)
}

// Display returns value with everything a terminal would act on removed,
// leaving the printable text -- including emoji and non-Latin scripts --
// exactly as it was. The result is always valid UTF-8.
//
// Characters are dropped rather than replaced. A replacement glyph would put
// visible noise into ordinary messages that merely contain a stray control
// byte, and there is nothing useful to show in its place.
func Display(value string) string {
	if !NeedsSanitizing(value) {
		// The overwhelmingly common case: nothing to do, no allocation.
		return value
	}
	var b strings.Builder
	b.Grow(len(value))
	for i, r := range value {
		if unsafeAt(value, i, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// NeedsSanitizing reports whether Display would change value. It exists so
// hot paths can skip the copy, and so tests can assert on the condition
// directly.
func NeedsSanitizing(value string) bool {
	for i, r := range value {
		if unsafeAt(value, i, r) {
			return true
		}
	}
	return false
}
