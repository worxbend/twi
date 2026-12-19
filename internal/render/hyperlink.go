package render

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/textsafe"
	"mvdan.cc/xurls/v2"
)

const (
	osc8OpenPrefix = "\x1b]8;;"
	osc8ST         = "\x1b\\"
	osc8Close      = "\x1b]8;;\x1b\\"
	osc8Overhead   = len(osc8OpenPrefix) + len(osc8ST) + len(osc8Close)
)

var (
	httpURLOnce   sync.Once
	httpURLRegexp *regexp.Regexp
	linkRedactor  = secret.NewRedactor()
)

func compiledHTTPURLRegexp() *regexp.Regexp {
	httpURLOnce.Do(func() {
		re, err := xurls.StrictMatchingScheme(`\bhttps?://`)
		if err != nil {
			panic("render: compile http/https URL regexp: " + err.Error())
		}
		httpURLRegexp = re
	})
	return httpURLRegexp
}

type linkSpan struct {
	start int
	end   int
	url   string
}

// findHyperlinks locates strict http:// and https:// URLs in text and returns
// their byte ranges paired with sanitised, redacted OSC 8 targets. Text that
// contains no "://" returns nil without running the regular expression.
func findHyperlinks(text string) []linkSpan {
	if !strings.Contains(text, "://") {
		return nil
	}
	matches := compiledHTTPURLRegexp().FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	spans := make([]linkSpan, 0, len(matches))
	for _, m := range matches {
		start, end := m[0], m[1]
		if embeddedInOuterScheme(text, start) {
			continue
		}
		target := sanitizeHyperlinkURL(text[start:end])
		if target == "" {
			continue
		}
		spans = append(spans, linkSpan{start: start, end: end, url: target})
	}
	return spans
}

// embeddedInOuterScheme reports whether text[start:] sits immediately after an
// outer URI scheme or path separator such as "javascript:https://..." or
// "file:///https://...", where the outer token is not an http/https URL.
func embeddedInOuterScheme(text string, start int) bool {
	if start == 0 {
		return false
	}
	switch text[start-1] {
	case '/':
		return true
	case ':':
		return start >= 2 && isSchemeChar(text[start-2])
	default:
		return false
	}
}

func isSchemeChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

// sanitizeHyperlinkURL validates and cleans an OSC 8 URI target: it strips
// control characters (including ESC, BEL, CR, LF, NUL, DEL, and C1), invalid
// UTF-8, bidi controls, and line/paragraph separators (ADR 0012), redacts
// embedded credentials, and requires a well-formed http or https URL with a
// non-empty host. It returns "" when raw must not become a hyperlink.
func sanitizeHyperlinkURL(raw string) string {
	if raw == "" {
		return ""
	}
	clean := linkRedactor.RedactDisplay(raw)
	if clean == "" || !utf8.ValidString(clean) || textsafe.NeedsSanitizing(clean) {
		return ""
	}
	if strings.ContainsAny(clean, " \t\r\n") || !hasHTTPPrefix(clean) {
		return ""
	}
	parsed, err := url.Parse(clean)
	if err != nil || parsed.Host == "" || parsed.Opaque != "" {
		return ""
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return ""
	}
	return clean
}

func hasHTTPPrefix(s string) bool {
	return (len(s) >= len("http://") && strings.EqualFold(s[:len("http://")], "http://")) ||
		(len(s) >= len("https://") && strings.EqualFold(s[:len("https://")], "https://"))
}

func linkFragment(text, target string, opts Options) Fragment {
	return Fragment{
		Kind:  FragmentText,
		Text:  text,
		Style: opts.styles.text,
		Link:  target,
	}
}
