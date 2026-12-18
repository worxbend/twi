# 0007: Explicit automation commands and versioned output

Status: accepted.

Keep the interactive command and no-argument help. Add explicit producer,
consumer, recorder, and history commands. JSONL v1 DTOs are the default regardless
of terminal detection. Data stdout contains only records; diagnostics use stderr.
Use injected context/streams, strict input routing, typed receipts, and documented
exit codes. Text output reuses terminal safety protections.

Consequences: scripts can compose commands without terminal state. Output evolves
additively within schema v1; incompatible meaning changes require a new version.

## Amendment 2026-12-18 (MT-11): executable contract examples

The offline contract is also executable. `cmd/twi/testdata/script/*.txtar`
are [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript)
scripts that `go test ./cmd/twi` runs against the real `twi` binary, with no
network and its XDG directories under the script's `$WORK`. They pin exit
codes (2 for usage errors, 3 for missing credentials, 6 for an unavailable
history store), stdout records, stderr messages, `produce --dry-run`
receipts, `config show` and `config path`, completion scripts, help, and
`history status` and `consume` against a store the script seeds. Records they
print are validated against `docs/schemas`, as are the records the
`internal/cli` data-contract tests capture. A script is a worked example of
the contract: a change that breaks one changes the contract and needs this
ADR's versioning rule. Commands that reach Twitch, such as `doctor`, stay out
of them.

## Amendment 2026-12-18 (MT-14): history_session and history_backup

`twi history sessions` and `twi history backup` add two record types within
schema version 1: `history_session`
([schema](../schemas/history-session-v1.schema.json)), one recorder session
per line, and `history_backup` ([schema](../schemas/history-backup-v1.schema.json)),
the copy a backup wrote. The change is additive: no existing record changed,
and a consumer that skips unknown `type` values is unaffected. Both commands
keep the contract: records on stdout, diagnostics on stderr, `--format text`
through the same terminal-safe text, and the documented exit codes (6 for a
missing store; 7 for a running writer, an existing or unsafe backup
destination, or a storage failure). `cmd/twi/testdata/script/history.txtar`
runs both.
