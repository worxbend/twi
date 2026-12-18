package cli

import (
	"fmt"
	"slices"
	"strings"
)

// The produce mode flags. Each type's constants are its flag's words.
type (
	// RateMode is what a send does while the local send quota holds no permit
	// (--rate-limit): wait for one, or fail at once.
	RateMode string
	// SharedChat is which chats of a shared chat session an app-token send
	// reaches (--shared-chat): the source channel's only, or all of them.
	SharedChat string
	// OnError is whether a batch goes on after a failed record (--on-error).
	OnError string
	// InputFormat is how produce reads its records (--input-format): one
	// message per line, or producer-input-v1 JSONL.
	InputFormat string
	// Delimiter ends each line record (--delimiter).
	Delimiter string
)

const (
	RateWait RateMode = "wait"
	RateFail RateMode = "fail"

	SharedChatSource SharedChat = "source"
	SharedChatAll    SharedChat = "all"

	OnErrorStop     OnError = "stop"
	OnErrorContinue OnError = "continue"

	InputLines InputFormat = "lines"
	InputJSONL InputFormat = "jsonl"

	DelimiterNewline Delimiter = "newline"
	DelimiterNUL     Delimiter = "nul"
)

// oneOf checks a mode flag after parsing, so a bad value is an
// invalid_arguments diagnostic in the chosen format. The error names the
// flag and its words, such as "--rate-limit must be wait or fail".
func oneOf[T ~string](flag string, value T, words ...T) error {
	if slices.Contains(words, value) {
		return nil
	}
	allowed := make([]string, len(words))
	for i, word := range words {
		allowed[i] = string(word)
	}
	return fmt.Errorf("%s must be %s", flag, strings.Join(allowed, " or "))
}
