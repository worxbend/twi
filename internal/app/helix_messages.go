package app

import (
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

var credentialRedactor = secret.NewRedactor()

// helixAuthFailedDetail is the Helix counterpart of livechat's IRC auth
// failure detail, whose IRC wording and chat:read scope do not fit a Helix call.
const helixAuthFailedDetail = "Twitch rejected your login (or the token expired); run `twi login` to re-authenticate"

type helixErrorCase struct {
	matches func(error) bool
	message string
}

// helixUserMessage turns a non-nil Helix error into user-facing text:
// missingScope when the token lacks the endpoint's scope, else the message of
// the first extra case that matches err, else helixSafeDetail(err).
func helixUserMessage(err error, missingScope string, extra ...helixErrorCase) string {
	if broadcast.IsMissingScope(err) {
		return missingScope
	}
	for _, c := range extra {
		if c.matches(err) {
			return c.message
		}
	}
	return helixSafeDetail(err)
}

// helixSafeDetail renders a Helix error for display. Its text can echo the
// request, token included, so it is always redacted; a credential rejection
// gets a re-login hint instead.
func helixSafeDetail(err error) string {
	if twitch.IsAuthError(err) {
		return helixAuthFailedDetail
	}
	return redactCredentialText(err.Error())
}

func redactCredentialText(value string) string {
	return credentialRedactor.Redact(value)
}
