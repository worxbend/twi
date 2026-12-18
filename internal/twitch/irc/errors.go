package irc

import (
	"errors"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

func credentialSafeError(err error, secrets ...secret.Secret) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errLoginRejected) {
		// Joined to ErrAuthFailed so the app can classify this without
		// inspecting the message, and to the original cause so nothing
		// further up loses context it might need.
		return twitch.NewSafeError(
			"twitch IRC authentication failed; verify username, OAuth token, and chat:read scope",
			errors.Join(twitch.ErrAuthFailed, err),
		)
	}
	return twitch.NewSafeError("twitch IRC connection failed: "+redactError(err.Error(), secrets...), err)
}

// redactError makes a transport error safe to show and to log, scrubbing both
// explicit secrets and OAuth patterns as well as terminal control sequences.
func redactError(value string, secrets ...secret.Secret) string {
	return secret.NewRedactor(secrets...).RedactDisplay(value)
}

// errSessionClosed ends a connect, join or session that Close or Disconnect
// stopped. startSession reports it as a clean close.
var errSessionClosed = errors.New("twitch IRC session closed")

// errLoginRejected ends a session whose login Twitch rejected with an
// authentication NOTICE. connectWithAuthRefresh refreshes on it, and
// credentialSafeError maps it to twitch.ErrAuthFailed.
var errLoginRejected = errors.New("twitch IRC login authentication failed")

// errMissingChannel rejects a send, join, or depart that names no channel.
var errMissingChannel = errors.New("missing Twitch channel")

// errAuthRetryable signals connectWithAuthRefresh that a refresh succeeded and
// the replacement session is ready to be connected.
var errAuthRetryable = errors.New("twitch IRC auth refreshed; retry connect")

// errLeaseReleaseStuck ends a client whose own-PART lease releases no longer
// fit their queue because the lease stopped answering.
var errLeaseReleaseStuck = errors.New("twitch IRC channel lease releases are stuck")
