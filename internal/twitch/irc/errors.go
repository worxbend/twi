package irc

import (
	"errors"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

func credentialSafeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gempir.ErrLoginAuthenticationFailed) {
		// Joined to ErrAuthFailed so the app can classify this without
		// inspecting the message, and to the original cause so nothing
		// further up loses context it might need.
		return twitch.NewSafeError(
			"twitch IRC authentication failed; verify username, OAuth token, and chat:read scope",
			errors.Join(twitch.ErrAuthFailed, err),
		)
	}
	return twitch.NewSafeError("twitch IRC connection failed: "+redactError(err.Error()), err)
}

// redactError makes a transport error safe to show and to log.
//
// It carries no secrets of its own, so it relies entirely on the patterns in
// internal/secret. This used to run a second, wider oauth: pattern afterwards to
// catch the quoted form Twitch uses in its IRC errors; that case now lives in
// internal/secret with the rest of the policy.
func redactError(value string) string {
	return secret.NewRedactor().Redact(value)
}

// errMissingChannel rejects a send, join, or depart that names no channel.
var errMissingChannel = errors.New("missing Twitch channel")

// errAuthRetryable signals connectWithAuthRefresh that a refresh succeeded and
// the replacement session is ready to be connected.
var errAuthRetryable = errors.New("twitch IRC auth refreshed; retry connect")

// errLeaseReleaseStuck ends a client whose own-PART lease releases no longer
// fit their queue because the lease stopped answering.
var errLeaseReleaseStuck = errors.New("twitch IRC channel lease releases are stuck")
