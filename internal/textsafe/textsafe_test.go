package textsafe

import (
	"testing"
	"unicode/utf8"
)

func TestDisplayStripsEscapeSequencesAndControls(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain text is untouched", "hello chat", "hello chat"},
		{"csi cursor move", "hi \x1b[2Jgone", "hi [2Jgone"},
		{"osc window title", "hi \x1b]0;pwned\x07 there", "hi ]0;pwned there"},
		{"carriage return and newline", "line one\r\nline two", "line oneline two"},
		{"del and nul", "a\x7fb\x00c", "abc"},
		{"c1 control", "a\u0085b", "ab"},
		{"bidi override", "safe\u202egnp.exe", "safegnp.exe"},
		{"emoji with zero width joiner survives", "\U0001F469\u200D\U0001F4BB\uFE0F", "\U0001F469\u200D\U0001F4BB\uFE0F"},
		{"non-latin script survives", "привет 日本語", "привет 日本語"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Display(tc.in); got != tc.want {
				t.Fatalf("Display(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if NeedsSanitizing(tc.in) != (tc.in != tc.want) {
				t.Fatalf("NeedsSanitizing(%q) disagrees with Display", tc.in)
			}
		})
	}
}

func TestDisplayReturnsInputUnchangedWhenNothingToStrip(t *testing.T) {
	in := "an ordinary message with emoji \U0001F600"
	if got := Display(in); got != in {
		t.Fatalf("Display changed clean text: %q", got)
	}
}

// SEC-013: a lone 0x9b is an 8-bit CSI to terminals that honour C1, but
// ranging over the string decodes it as U+FFFD, which is not a control.
func TestDisplayDropsInvalidUTF8Bytes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"lone c1 csi byte", "a\x9b2Jb", "a2Jb"},
		{"invalid byte next to another unsafe rune", "a\x9b\x1bb", "ab"},
		{"truncated multi-byte sequence", "a\xe2\x80b", "ab"},
		{"well-formed replacement character survives", "a\ufffdb", "a\ufffdb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Display(tc.in)
			if got != tc.want {
				t.Fatalf("Display(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("Display(%q) = %q is not valid UTF-8", tc.in, got)
			}
			if NeedsSanitizing(tc.in) != (tc.in != tc.want) {
				t.Fatalf("NeedsSanitizing(%q) disagrees with Display", tc.in)
			}
		})
	}
}

func TestDisplayDropsArabicLetterMarkAndLineSeparators(t *testing.T) {
	for _, in := range []string{"\u061c", "\u2028", "\u2029"} {
		if got := Display(in); got != "" {
			t.Errorf("Display(%q) = %q, want empty", in, got)
		}
		if !NeedsSanitizing(in) {
			t.Errorf("NeedsSanitizing(%q) = false, want true", in)
		}
	}
}

func TestDisplayCleanASCIIDoesNotAllocate(t *testing.T) {
	allocs := testing.AllocsPerRun(100, func() {
		_ = Display("hello")
	})
	if allocs != 0 {
		t.Fatalf("Display on clean ASCII allocated %v times, want 0", allocs)
	}
}
