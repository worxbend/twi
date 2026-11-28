package app

import "github.com/worxbend/twi/internal/twitch"

type helixErrorCase struct {
	matches func(error) bool
	message string
}

// helixUserMessage turns a Helix error into user-facing text: missingScope
// when the token lacks the endpoint's scope, else the message of the first
// extra case that matches err, else fallback(err).
func helixUserMessage(err error, missingScope string, fallback func(error) string, extra ...helixErrorCase) string {
	if twitch.IsMissingScope(err) {
		return missingScope
	}
	for _, c := range extra {
		if c.matches(err) {
			return c.message
		}
	}
	return fallback(err)
}
