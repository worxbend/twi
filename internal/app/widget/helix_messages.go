package widget

import (
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

var credentialRedactor = secret.NewRedactor()

// HelixAuthFailedDetail is the Helix counterpart of livechat's IRC auth
// failure detail, whose IRC wording and chat:read scope do not fit a Helix call.
const HelixAuthFailedDetail = "Twitch rejected your login (or the token expired); run `twi login` to re-authenticate"

type HelixErrorCase struct {
	Matches func(error) bool
	Message string
}

// HelixUserMessage turns a non-nil Helix error into user-facing text:
// missingScope when the token lacks the endpoint's scope, else the message of
// the first extra case that matches err, else helixSafeDetail(err).
func HelixUserMessage(err error, missingScope string, extra ...HelixErrorCase) string {
	if broadcast.IsMissingScope(err) {
		return missingScope
	}
	for _, c := range extra {
		if c.Matches(err) {
			return c.Message
		}
	}
	return helixSafeDetail(err)
}

// helixSafeDetail renders a Helix error for display. Its text can echo the
// request, token included, so it is always redacted; a credential rejection
// gets a re-login hint instead.
func helixSafeDetail(err error) string {
	if err == nil {
		return ""
	}
	if twitch.IsAuthError(err) {
		return HelixAuthFailedDetail
	}
	return RedactCredentialText(err.Error())
}

// RedactCredentialText strips terminal controls from value and redacts
// anything credential-shaped, for error text shown in chrome.
func RedactCredentialText(value string) string {
	return credentialRedactor.RedactDisplay(value)
}
