package producer

import (
	"errors"

	"github.com/worxbend/twi/internal/twitch"
)

// Outcome classifies one delivery in the producer's own terms. The CLI maps
// it to an exit status and the TUI to a send result. The zero value is not
// an outcome.
type Outcome int

const (
	// OutcomeSent: Twitch accepted the message.
	OutcomeSent Outcome = iota + 1
	// OutcomeUnconfirmed: the message was written, but the transport
	// confirms nothing (IRC).
	OutcomeUnconfirmed
	// OutcomeInvalid: the input or the selected sender refused it before
	// any port was used.
	OutcomeInvalid
	// OutcomeAuthFailed: the credentials or a required authorization are
	// missing or refused.
	OutcomeAuthFailed
	// OutcomeUnavailable: a lookup or the network failed, or Twitch may or
	// may not have taken the message.
	OutcomeUnavailable
	// OutcomeRejected: Twitch dropped the message, or the local quota
	// refused it under the fail-fast policy.
	OutcomeRejected
	// OutcomeLocalFailure: a failure on this machine, such as the private
	// credential store or the quota journal.
	OutcomeLocalFailure
)

// Failed reports whether the message did not reach Twitch as far as twi can
// tell. An unconfirmed IRC write did not fail.
func (o Outcome) Failed() bool { return o != OutcomeSent && o != OutcomeUnconfirmed }

// ClassifyAuthError maps an authorization failure: one on this machine (the
// credential store), then a refused credential, else unavailable.
func ClassifyAuthError(err error) Outcome {
	switch {
	case isLocalFailure(err):
		return OutcomeLocalFailure
	case errors.Is(err, twitch.ErrAuthFailed):
		return OutcomeAuthFailed
	default:
		return OutcomeUnavailable
	}
}

// localFailureError is an error that says whether it happened on this
// machine. auth.ErrCredentialStore is one; matching the behaviour keeps
// producer free of runtimeauth and of each port's own sentinels (ADR 0011).
type localFailureError interface {
	error
	LocalFailure() bool
}

// isLocalFailure reports whether the first localFailureError in err's tree
// says it happened on this machine.
func isLocalFailure(err error) bool {
	local, ok := errors.AsType[localFailureError](err)
	return ok && local.LocalFailure()
}
