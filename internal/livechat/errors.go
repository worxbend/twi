package livechat

import (
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

var (
	// ErrReconnectUnavailable is a manual reconnect of a source that has none.
	ErrReconnectUnavailable = errors.New("manual reconnect unavailable for this chat source")
	// ErrReconnectInProgress is Reconnect while another reconnect runs.
	ErrReconnectInProgress = errors.New("manual reconnect already in progress")
	// ErrClosed is a start or Reconnect once the source's Close has begun.
	ErrClosed = errors.New("live chat client closed")
	// ErrDisconnected is a send while no transport is current, or a join or
	// part once the source is closed. IRCSource records a join or part made
	// between transports and replays it on the next one.
	ErrDisconnected = errors.New("live chat client disconnected; reconnect with ctrl+r")
)

var credentialRedactor = secret.NewRedactor()

// authFailedDetail is shared by the notice-driven and error-driven auth
// failure paths so the two cannot drift apart.
const authFailedDetail = "Twitch IRC authentication failed; verify username, OAuth token, and chat:read scope"

// isRateLimited reports whether twi itself refused the send for going too fast
// (its limiter, a repeat, or a full outbound queue), so a retry can succeed.
// SendResult.RateLimited existed with nothing setting it, so hitting the
// ceiling was indistinguishable from a successful send.
func isRateLimited(err error) bool {
	return errors.Is(err, twitch.ErrRateLimited) || errors.Is(err, twitch.ErrDuplicateMessage) || errors.Is(err, twitch.ErrSendQueueFull)
}

// credentialSafeError is for connect and reconnect failures: dial errors can
// carry the OAuth token, and callers log err.Error().
func credentialSafeError(err error) error {
	if err == nil {
		return nil
	}
	return twitch.NewSafeError(SafeDetail(err), err)
}

// credentialRedactedError is for errors the CLI prints as is: it redacts the
// text but keeps an auth failure's own wording, whose login hint the generic
// SafeDetail label would replace.
func credentialRedactedError(err error) error {
	if err == nil {
		return nil
	}
	return twitch.NewSafeError(redactCredentialText(err.Error()), err)
}

func credentialSafeSendError(err error) error {
	if err == nil {
		return nil
	}
	return twitch.NewSafeError(SafeSendDetail(err), err)
}

// SafeDetail renders err for display without leaking credentials.
//
// Auth failures are identified by twitch.ErrAuthFailed, which the transport
// attaches when Twitch actually rejected the credentials -- not by searching
// the message for "auth". That search reported "x509: certificate signed by
// unknown authority" as a bad OAuth token, because "authority" contains
// "auth", sending anyone behind a corporate TLS proxy to re-run a login that
// would never have helped. Everything else is shown redacted, as itself.
func SafeDetail(err error) string {
	if err == nil {
		return ""
	}
	if twitch.IsAuthError(err) {
		return authFailedDetail
	}
	return redactCredentialText(err.Error())
}

// SafeSendDetail is SafeDetail for a failed send: an auth failure names the
// chat:edit scope instead of chat:read.
func SafeSendDetail(err error) string {
	if err == nil {
		return ""
	}
	if twitch.IsAuthError(err) {
		return "Twitch IRC send failed; verify username, OAuth token, and chat:edit scope"
	}
	return redactCredentialText(err.Error())
}

func detailOrFallback(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return redactCredentialText(value)
}

func redactCredentialText(value string) string {
	return credentialRedactor.RedactDisplay(value)
}
