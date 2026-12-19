package parse

// Code is a twi process exit status. The meanings are the automation
// contract (PLAN.md section 7 "Exit status and signals", ADR 0007);
// interactive commands reuse them as docs/automation.md lists. RunContext
// returns it as an int. cmd/twi owns 129, 130 and 143 (SIGHUP, SIGINT,
// SIGTERM).
type Code int

const (
	// OK: successful bounded read, normal EOF, or all requested sends
	// accepted or validated.
	OK Code = 0
	// Internal: unexpected internal failure.
	Internal Code = 1
	// Usage: invalid arguments, record syntax, or option combination
	// before any successful send.
	Usage Code = 2
	// Auth: missing or invalid credentials, or required authorization.
	Auth Code = 3
	// Unavailable: network or readiness failure, exhausted reconnect
	// policy, or unknown send outcome.
	Unavailable Code = 4
	// Rejected: explicit send rejection, including configured fail-fast
	// rate refusal.
	Rejected Code = 5
	// Coverage: history or capture coverage, or a cursor validity failure.
	Coverage Code = 6
	// LocalIO: local input, output, checkpoint, or storage failure.
	LocalIO Code = 7
	// PartialBatch: mixed producer batch, at least one success and at
	// least one failed, unknown, or unprocessed record.
	PartialBatch Code = 8
)
