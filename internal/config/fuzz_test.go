package config

import (
	"strings"
	"testing"
)

// FuzzQuotedValueRoundTrip writes a value the way WriteNonSecretFile does,
// as one `key = <quote(value)>` line, and reads the line back the way
// applyFile does. Every value must come back unchanged, whatever quotes,
// "#", brackets, backslashes or control bytes it holds.
func FuzzQuotedValueRoundTrip(f *testing.F) {
	for _, seed := range []string{
		"", "alpha", "#beta", "a, b", `"quoted"`, `'single'`, "[x]", "[", `back\slash`, "tab\there",
		"new\nline\r", "\x00\xff", "  spaced  ", `a\" # not a comment`, "=", "key = value", "日本語", "\u202e",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		line := "key" + keyValueSeparator + quote(value)
		if strings.ContainsAny(line, "\r\n") {
			t.Fatalf("quote(%q) = %q spans lines", value, quote(value))
		}
		line = strings.TrimSpace(stripInlineComment(strings.TrimSpace(line)))
		key, raw, err := splitConfigLine(line)
		if err != nil || key != "key" {
			t.Fatalf("splitConfigLine(%q) = %q, %q, %v", line, key, raw, err)
		}
		if got := trimValue(raw); got != value {
			t.Fatalf("value %q wrote %q and read back as %q", value, quote(value), got)
		}
	})
}
