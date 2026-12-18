package textsafe_test

import (
	"testing"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/textsafe"
)

// FuzzDisplay holds Display to the invariants ADR 0012 states: the result is
// valid UTF-8 and display-safe, a second pass changes nothing, and
// NeedsSanitizing reports exactly when Display changes its input.
func FuzzDisplay(f *testing.F) {
	for _, seed := range []string{
		"", "hello", "hi\x1b[2Jthere", "\u202eevil", "\x9b31m", "a\xffb", "\xe2\x82",
		"line\u2028break\u2029", "\u061cmark", "\ufffd kept", "\u200d\ufe0f emoji joiners stay",
		"\x01ACTION waves\x01", "\x7f", "\u0085next line", "家族👨‍👩‍👧",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		got := textsafe.Display(value)
		if !utf8.ValidString(got) {
			t.Fatalf("Display(%q) = %q, not valid UTF-8", value, got)
		}
		if textsafe.NeedsSanitizing(got) {
			t.Fatalf("Display(%q) = %q, which still needs sanitizing", value, got)
		}
		if again := textsafe.Display(got); again != got {
			t.Fatalf("Display is not idempotent: Display(%q) = %q, Display of that = %q", value, got, again)
		}
		if needs, changed := textsafe.NeedsSanitizing(value), got != value; needs != changed {
			t.Fatalf("NeedsSanitizing(%q) = %t, but Display changed it: %t", value, needs, changed)
		}
	})
}
