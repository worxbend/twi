package render

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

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
// their byte ranges paired with sanitised OSC 8 targets. Text that contains no
// "://" returns nil without running the regular expression.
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
// outer URI scheme, an RFC 3986 compound scheme prefix (such as "git+https://",
// "custom-https://", or "foo.http://"), or a path separator (such as
// "file:///https://..."), where the outer token is not an http/https URL.
func embeddedInOuterScheme(text string, start int) bool {
	if start == 0 {
		return false
	}
	switch text[start-1] {
	case '/':
		return true
	case ':':
		return start >= 2 && isSchemeChar(text[start-2])
	case '+', '-', '.':
		pos := start - 1
		for pos > 0 && isSchemeChar(text[pos-1]) {
			pos--
		}
		return isASCIILetter(text[pos]) && isSchemeBoundary(text, pos)
	default:
		return false
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isSchemeBoundary(text string, pos int) bool {
	if pos == 0 {
		return true
	}
	b := text[pos-1]
	return !isSchemeChar(b) && b != '_'
}

func isSchemeChar(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

// sanitizeHyperlinkURL validates and cleans an OSC 8 URI target: it strips
// control characters (including ESC, BEL, CR, LF, NUL, DEL, and C1), invalid
// UTF-8, bidi controls, and line/paragraph separators (ADR 0012), requires a
// well-formed http or https URL with a non-empty hostname, and refuses URLs
// carrying explicit credentials (userinfo or explicit token parameters). It
// returns "" when raw must not become a hyperlink.
func sanitizeHyperlinkURL(raw string) string {
	if raw == "" {
		return ""
	}
	clean := textsafe.Display(raw)
	if clean == "" || !utf8.ValidString(clean) || textsafe.NeedsSanitizing(clean) {
		return ""
	}
	if strings.ContainsAny(clean, " \t\r\n") || !hasHTTPPrefix(clean) {
		return ""
	}
	parsed, err := url.Parse(clean)
	if err != nil || parsed.Hostname() == "" || parsed.Opaque != "" {
		return ""
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return ""
	}
	if hasExplicitURLCredentials(parsed) {
		return ""
	}
	return clean
}

func hasExplicitURLCredentials(parsed *url.URL) bool {
	if parsed.User != nil {
		return true
	}
	return hasCredentialParam(parsed.RawQuery) || hasCredentialParam(parsed.Fragment)
}

func hasCredentialParam(s string) bool {
	for len(s) > 0 {
		var part string
		if idx := strings.IndexAny(s, "&;"); idx >= 0 {
			part, s = s[:idx], s[idx+1:]
		} else {
			part, s = s, ""
		}
		if _, after, ok := strings.Cut(part, "?"); ok {
			part = after
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if strings.ContainsAny(key, "%+") {
			if unescaped, err := url.QueryUnescape(key); err == nil {
				key = unescaped
			}
		}
		if isExplicitCredentialParam(key) || hasOAuthPrefix(val) {
			return true
		}
	}
	return false
}

func isExplicitCredentialParam(key string) bool {
	switch strings.ToLower(key) {
	case "access_token", "access-token",
		"oauth_token", "oauth-token",
		"refresh_token", "refresh-token",
		"client_secret", "client-secret",
		"authorization_code", "authorization-code",
		"device_code", "device-code",
		"code_verifier", "code-verifier",
		"code_challenge", "code-challenge",
		"authorization":
		return true
	default:
		return false
	}
}

func hasOAuthPrefix(val string) bool {
	return len(val) > len("oauth:") && strings.EqualFold(val[:len("oauth:")], "oauth:")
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
