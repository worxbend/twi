package cli

import (
	"errors"
	"os"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/producer"
)

// exitCode is a twi process exit status. The meanings are the automation
// contract (PLAN.md §7 "Exit status and signals", ADR 0007); interactive
// commands reuse them as docs/automation.md lists. RunContext returns it as
// an int. cmd/twi owns 130 and 143 (SIGINT, SIGTERM).
type exitCode int

const (
	// exitOK: "Successful bounded read, normal EOF, or all requested sends
	// accepted/validated."
	exitOK exitCode = 0
	// exitInternal: "Unexpected internal failure."
	exitInternal exitCode = 1
	// exitUsage: "Invalid arguments, record syntax, or option combination
	// before any successful send."
	exitUsage exitCode = 2
	// exitAuth: "Missing/invalid credentials or required authorization."
	exitAuth exitCode = 3
	// exitUnavailable: "Network/readiness failure, exhausted reconnect
	// policy, or unknown send outcome."
	exitUnavailable exitCode = 4
	// exitRejected: "Explicit send rejection, including configured
	// fail-fast rate refusal."
	exitRejected exitCode = 5
	// exitCoverage: "History/capture coverage or cursor validity failure."
	exitCoverage exitCode = 6
	// exitLocalIO: "Local input/output, checkpoint, or storage failure."
	exitLocalIO exitCode = 7
	// exitPartialBatch: "Mixed producer batch: at least one success and at
	// least one failed/unknown/unprocessed record due to failure."
	exitPartialBatch exitCode = 8
)

// classifyDataError maps a live reader failure: authorization, then local
// configuration or file errors, else network.
func classifyDataError(err error) exitCode {
	if isAuthDataError(err) {
		return exitAuth
	}
	var local dataLocalError
	var path *os.PathError
	if errors.As(err, &local) || errors.As(err, &path) {
		return exitLocalIO
	}
	return exitUnavailable
}

// classifyHistoryError maps a history store failure: coverage, cursor or a
// missing store, else local storage. Unlike classifyDataError the default is
// local, because a history read never touches the network.
func classifyHistoryError(err error) exitCode {
	if errors.Is(err, history.ErrIncomplete) || errors.Is(err, history.ErrCursorExpired) || errors.Is(err, os.ErrNotExist) {
		return exitCoverage
	}
	return exitLocalIO
}

// classifyProducerError maps a send setup failure with the producer's rule:
// credential store, then authorization, else network. It checks the store
// before authorization, unlike classifyDataError.
func classifyProducerError(err error) exitCode {
	return outcomeExit(producer.ClassifyAuthError(err))
}

// outcomeExits is the exit status of each producer outcome.
var outcomeExits = map[producer.Outcome]exitCode{
	producer.OutcomeSent: exitOK, producer.OutcomeUnconfirmed: exitOK, producer.OutcomeInvalid: exitUsage,
	producer.OutcomeAuthFailed: exitAuth, producer.OutcomeUnavailable: exitUnavailable,
	producer.OutcomeRejected: exitRejected, producer.OutcomeLocalFailure: exitLocalIO,
}

// outcomeExit maps a producer outcome to its exit status; an unknown one is
// an internal failure, never success.
func outcomeExit(outcome producer.Outcome) exitCode {
	if code, ok := outcomeExits[outcome]; ok {
		return code
	}
	return exitInternal
}
