package widget

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// CopyTarget names which field of a selected message to copy to the clipboard.
type CopyTarget int

const (
	CopyTargetText CopyTarget = iota
	CopyTargetAuthor
	CopyTargetLink
)

var httpURLPattern = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>]+`)

// CopyPayload extracts target from message, sanitises terminal controls and
// bidi characters (ADR 0012), and redacts credential patterns before the
// payload is handed to tea.SetClipboard. When ok is false, payload is empty
// and notice explains why nothing was written.
func CopyPayload(message twitch.ChatMessage, target CopyTarget) (payload, notice string, ok bool) {
	switch target {
	case CopyTargetText:
		if message.Deleted {
			return "", "copy: message deleted", false
		}
		clean := strings.TrimSpace(RedactDiagnosticText(messageBodyText(message)))
		if clean == "" {
			return "", "copy: message has no text", false
		}
		return clean, "copied message text", true
	case CopyTargetAuthor:
		clean := strings.TrimSpace(RedactDiagnosticText(message.AuthorLogin))
		if clean == "" {
			return "", "copy: message has no author", false
		}
		return clean, "copied author login", true
	case CopyTargetLink:
		if message.Deleted {
			return "", "copy: message deleted", false
		}
		link, found := FirstMessageURL(message)
		if !found {
			return "", "copy: message has no link", false
		}
		return link, "copied message link", true
	default:
		return "", "copy: unknown target", false
	}
}

// FirstMessageURL returns the first valid http/https URL in message's body
// text, sanitised and secret-redacted. Deleted messages, raw tags, and asset
// CDN references are ignored.
func FirstMessageURL(message twitch.ChatMessage) (string, bool) {
	if message.Deleted {
		return "", false
	}
	raw := messageBodyText(message)
	if !strings.Contains(raw, "://") {
		return "", false
	}
	safe := textsafe.Display(raw)
	for _, match := range httpURLPattern.FindAllString(safe, -1) {
		candidate := trimURLTrailing(match)
		parsed, err := url.Parse(candidate)
		if err != nil || parsed.Host == "" {
			continue
		}
		if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
			continue
		}
		if clean := strings.TrimSpace(RedactDiagnosticText(candidate)); clean != "" {
			return clean, true
		}
	}
	return "", false
}

func messageBodyText(message twitch.ChatMessage) string {
	if strings.TrimSpace(message.Text) != "" {
		return message.Text
	}
	if len(message.Fragments) == 0 {
		return ""
	}
	var b strings.Builder
	for _, fragment := range message.Fragments {
		b.WriteString(fragment.Text)
	}
	return b.String()
}

func trimURLTrailing(candidate string) string {
	for candidate != "" {
		last := candidate[len(candidate)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '\'', '"':
			candidate = candidate[:len(candidate)-1]
		case ')':
			if strings.Count(candidate, ")") <= strings.Count(candidate, "(") {
				return candidate
			}
			candidate = candidate[:len(candidate)-1]
		case ']':
			if strings.Count(candidate, "]") <= strings.Count(candidate, "[") {
				return candidate
			}
			candidate = candidate[:len(candidate)-1]
		case '}':
			if strings.Count(candidate, "}") <= strings.Count(candidate, "{") {
				return candidate
			}
			candidate = candidate[:len(candidate)-1]
		default:
			return candidate
		}
	}
	return candidate
}
