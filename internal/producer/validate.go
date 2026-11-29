package producer

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// MaxActionRunes bounds the text of an IRC /me action: the chat limit
	// less the CTCP ACTION framing Twitch counts against it.
	MaxActionRunes = 491
	// MaxIdentifierBytes bounds a reply parent ID or a record client ID.
	MaxIdentifierBytes = 512
)

// ValidateMessage applies the send rules that need no Twitch state, in
// order: the action length, the reply identifier, then the text.
func ValidateMessage(text, reply string, action bool) error {
	if action && utf8.RuneCountInString(text) > MaxActionRunes {
		return errors.New("IRC action exceeds 491-character framed limit")
	}
	if len(reply) > MaxIdentifierBytes || textsafe.NeedsSanitizing(reply) {
		return errors.New("invalid reply identifier")
	}
	return ValidateText(text)
}

// ValidateText preserves message whitespace while enforcing the documented send
// bound and excluding controls that cannot form a single safe chat record.
func ValidateText(text string) error {
	if !utf8.ValidString(text) {
		return errors.New("message is not valid UTF-8")
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("message text cannot be empty")
	}
	if utf8.RuneCountInString(text) > twitch.MaxChatMessageRunes {
		return errors.New("message exceeds 500 characters")
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return errors.New("message contains forbidden control")
		}
	}
	return nil
}
