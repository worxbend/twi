package auth

import (
	"github.com/worxbend/twi/internal/secret"
	"strings"

	"github.com/worxbend/twi/internal/textsafe"
)

// maxRemoteErrorDetailRunes bounds how much remote text (a proxy's HTML error
// page, a crafted callback description) an OAuth error repeats.
const maxRemoteErrorDetailRunes = 256

// remoteErrorDetail makes text from Twitch or the OAuth callback safe to print:
// login errors reach the terminal, and remote text may carry escape sequences.
// Controls go before redaction, so an escape byte cannot split a secret past
// the redactor; the cap comes after it, so it cannot cut a secret short of
// matching and leave its prefix behind.
func remoteErrorDetail(value string, redactor secret.Redactor) string {
	detail := redactor.Redact(strings.TrimSpace(textsafe.Display(value)))
	if runes := []rune(detail); len(runes) > maxRemoteErrorDetailRunes {
		return string(runes[:maxRemoteErrorDetailRunes])
	}
	return detail
}

type redactedWrapError struct {
	message string
	cause   error
}

func (e redactedWrapError) Error() string {
	return e.message
}

func (e redactedWrapError) GoString() string {
	return e.message
}

func (e redactedWrapError) Unwrap() error {
	return e.cause
}
