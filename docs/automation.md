# Automation and recorded history

`twi chat` retains the interactive interface. No arguments print help. Automation
requires an explicit command and channels; saved TUI channels are never selected
implicitly. `-P` and `-C` alias `produce` and `consume`.

```sh
twi login --capability chat-read
twi consume -t alpha --duration 10m

twi login --capability chat-send
printf '%s\n' 'Hello chat' | twi produce -t alpha
twi produce -t alpha -m 'First' -m 'Second' --dry-run

# Run before the history interval you need, in another terminal.
twi record -t alpha --retention 168h --max-bytes 1GiB
twi consume -t alpha --last 10
twi consume -t alpha --since 10m
twi consume -t alpha --last 10 --follow
twi consume -t alpha --offset beginning --follow --cursor-file ./alpha.cursor
twi history status
twi history sessions -t alpha --since 24h
twi history backup --to /path/to/private/backups/history.sqlite3
twi history upgrade --history /path/to/existing/history.sqlite3
twi history prune --dry-run
```

Twitch does not provide arbitrary earlier chat through these adapters. A recorder
must already have observed the requested interval. History requests fail with
exit 6 when capture coverage is incomplete. `--allow-partial` explicitly accepts
known gaps with stderr warnings. Relative times resolve once at command start.
`--last N` selects N messages per channel; `--count N` bounds total output.
History selections are finite by default; `--follow` tails the same database.
Live reads follow by default. `--duration` limits lifetime, not historical age.

Output defaults to LF-delimited JSON objects, schema version 1. Diagnostics go to
stderr, optionally `--diagnostic-format jsonl`. `--format text` escapes line breaks
and removes terminal controls/bidi formatting. `--text-only` loses identity.
No raw tags or credentials enter public records. See [schemas](schemas/README.md).

Producer lines preserve spaces and accept CRLF/final unterminated lines. Empty
records fail unless `--skip-empty`. JSONL input accepts only `channel`, `text`,
`reply_to_message_id`, and `client_id`; supplied channel flags form an allowlist.
Multiple line destinations require `--broadcast`. A batch is not transactional:
a malformed later file/stdin record cannot undo earlier sends. Finite `-m` input
is validated before sending. Input never executes slash commands or shell code.

A `sent` receipt means Helix acknowledged `is_sent=true`. HTTP 200 alone does not
mean sent. Timeouts can yield `unknown`; they are never automatically retried.
`client_id` correlates receipts and is not a Twitch idempotency key. Shared chat
may propagate user-token sends beyond the selected observed channel. Dry runs
return `validated` and need no credentials. Normal-account quotas are reserved
in a private account journal shared by local twi processes; other hosts/apps can
still consume the same quota.

The foreground recorder writes no data stdout. Its SQLite store defaults to
`$XDG_STATE_HOME/twi/history.sqlite3`, or `~/.local/state/twi/history.sqlite3`.
Use `--history PATH` to override. One writer and multiple local readers use WAL
and FULL synchronous commits. Network filesystems are unsupported. Directories
are private (0700), files/checkpoints/locks private (0600); unsafe paths fail.
Defaults retain 168 hours within a 1 GiB target including WAL. Maintenance has
bounded headroom; this is not a byte-exact filesystem ceiling.

Capture heartbeats distinguish quiet channels from stopped capture. Disconnections,
queue loss, and unclean restarts produce coverage failures. Coverage means no
known observation gaps; event-time completeness cannot be proven when late
messages arrive. Recorders only store observed messages, never TUI local echoes.
IRC self-message observation and credentialed shared-chat/moderation parity need
controlled-channel validation. Use explicit `--transport eventsub` with
`eventsub-read` capability for the newer adapter; IRC remains the default.

Moderation removes retained message bodies/fragments/reply previews. Logical
redaction cannot retract previous stdout, backups, or prove physical secure erase.
Back up with `twi history backup` after stopping the recorder ([Backups](#backups));
copying only the main file during WAL activity can lose committed data. Restore
with private modes and preserve the store UUID. Newer schema versions fail
clearly on older binaries.

Cursor files save store identity, scan position, selection fingerprint, and resolved
time bounds. First use requires a selector. Changed selections/different stores/
pruned positions fail. Checkpoints advance after successful output. A crash after
output but before checkpoint may repeat a record; downstream durability is not
proved by a pipe write. Deduplicate by message identity/cursor when required.

Exit codes (`internal/cli/exitcode.go`):

| Code | Meaning |
| --- | --- |
| 0 | Normal bounded read, normal EOF, or all sends accepted or validated |
| 1 | Internal failure |
| 2 | Invalid arguments, input record or option combination |
| 3 | Missing or invalid credentials or authorization |
| 4 | Network or readiness failure, or unknown send outcome |
| 5 | Explicit send rejection, including fail-fast rate refusal |
| 6 | History, capture coverage or cursor failure |
| 7 | Local input/output, checkpoint or storage failure |
| 8 | Mixed send batch: at least one send succeeded and at least one failed, was unknown or was not processed |
| 130 / 143 | SIGINT / SIGTERM |

Consumer broken pipes succeed; producer broken pipes stop sends and fail with 7
because receipts cannot be reported reliably.

Saved credentials that cannot be loaded at startup exit 7 in `consume`,
`record`, `produce`, live `chat` (IRC and EventSub, with or without
`--allow-send`) and `chat --history --allow-send`. Once a reader is running, its token validation or refresh
may have to reload or save the
private credentials. If that store step fails, `consume` and `record` exit 4,
not 7: the reader cannot become or stay ready, which ADR 0007 and PLAN.md §7
class as a readiness failure. `produce` sender setup reports the same store
failure as 7.

Interactive commands use the same codes:

- `twi chat`: 2 for flags, conflicting options, an invalid account, an
  invalid channel, or more than 42 channels with `--transport eventsub`
  (checked before a history recorder or the reader opens); 3 when the
  OAuth token is missing, rejected or lacks a scope; 7 when saved
  credentials cannot be loaded, or a history database cannot be attached or
  recorded; 1 when the config or debug log cannot be
  loaded, the chat source cannot start, or the terminal UI fails (every
  source). `--transport
  eventsub` startup failures and `--allow-send` sender setup failures use the
  data and producer classes above (3, 4 or 7).
- `twi login`: 2 for flags, an unknown capability, an invalid account, a
  missing client ID (or, for browser login, client secret), or an unusable
  callback URL; 7 when the private credential store cannot be opened or
  written (browser and `--device`); 1 when the config or debug log cannot be
  loaded or written, or the OAuth flow fails.
- `twi setup`: 2 for flags, unanswered prompts or invalid values; 1 when the
  config cannot be loaded or written, or prompt input fails; then `twi login`'s
  codes when it hands off.
- `twi doctor`, `twi config`, `twi profile`: 2 for flags; 1 when the config
  cannot be loaded or saved. `doctor` exits 0 whatever its checks report: a
  config file it cannot parse is a `config file` warning, and it falls back
  to the environment.
- `twi account`: 2 for usage or an invalid account; 7 for credential store
  failures. `account remove NAME` exits as `logout --account NAME`.
- `twi logout`: 0 when the saved token was revoked or already invalid, or
  nothing was saved; 4 when the saved credentials were deleted but Twitch did
  not confirm the revocation (network failure, refusal, no client ID, or an
  unreadable record), so the token may still work until it expires; 7 when
  the credential store cannot be opened or locked, or the delete fails; 1
  when the config cannot be loaded; 2 for flags or an invalid account.
  `--local-only` never contacts Twitch and does not load the config.
- `twi version`, `twi completion`: 2 for unexpected arguments.
- A config load failure exits 1 in these interactive commands (`doctor`
  excepted, above) and 7 in `produce`, `consume` and `record`.
- `account`, `config`, `doctor`, `login`, `logout`, `profile`, `setup`,
  `version` and `completion` exit 7 when stdout or stderr cannot be written.

Discover commands with `twi --help`, command `--help`, `twi version`, and
`twi completion bash|zsh|fish`. Credentials use the existing private store or
configuration/environment precedence. No data command opens browser login.

Reader capabilities differ:

| Capability | IRC | EventSub |
| --- | --- | --- |
| Message, reply, fragments | Supported normalized records | Supported normalized records |
| Delete, channel/user clear | Supported | Four selected chat subscriptions cover these |
| User notices/membership/room state | Supported when Twitch supplies them | Not subscribed; not promised by `--events all` |
| Shared source identity/delivery ID | Limited IRC tags | Explicit source fields and delivery identity |
| Historical network replay | None | None |

The EventSub implementation checks returned subscription cost/quota rather than
assuming a fixed per-channel cost. Scope/lifecycle reference:
[chat subscription types](https://dev.twitch.tv/docs/eventsub/eventsub-subscription-types/)
and [WebSocket handling](https://dev.twitch.tv/docs/eventsub/handling-websocket-events/).

Implementation scope and evidence: [validation](automation-validation.md).

Local IRC authentication and join attempts share conservative 20-per-10-second
permit journals. IRC and EventSub share a conservative 100-distinct-room account
lease limit. Multiple local clients of the same room share that room reservation;
other hosts/apps remain outside local coordination. Large channel sets may need
a larger `--connect-timeout` because channel additions are paced.

## Additional CLI features

`history search --query PHRASE --history PATH [-t CHANNEL]` searches a literal
phrase through private captured message bodies. Results are bounded and respect
moderation and retention; it never searches a remote provider.

`login --account NAME` stores a separate private account. `account list`,
`account show NAME`, and `account remove NAME` inspect/manage those records
without printing tokens; `account remove NAME`, like `logout --account NAME`,
revokes the token at Twitch before it deletes the record. `account list` prints
one name per line on stdout and skips an entry it cannot use with a
`warning: skipped account entry ...` line on stderr; it still exits 0.
Explicit `--account NAME` selects that store and never
falls back to a default account's token. `profile` continues to mean a theme.

TUI options: `chat --history PATH` replays/follows an existing local store and is
read-only by default. `--allow-send` separately enables acknowledged Helix sends.
`chat --record-history PATH` explicitly records observed startup-channel events
in the foreground; UI filters/local echoes cannot become history. Runtime-added
display channels are not automatically recorded. `--transport eventsub` uses the
same shared reader engine as headless commands; IRC remains the default.

Normal destinations keep 20 messages/30s and 1 message/s/channel. Proven own
broadcaster/moderator/VIP roles may use 100 messages/30s, with explicit user pacing
still enforced. Every send counts toward both account windows. Roles never come
from display names or a user-provided override.

EventSub now subscribes to seven read-scoped chat types per channel; the local
ceiling is 42 channels within 300 subscriptions. Full moderation is added only
when both the necessary scopes and a verified moderator/broadcaster role exist.
Actual subscription costs from Twitch are checked. Unsupported membership and
room-state semantics are not invented.

Private environment helper: `python3 scripts/run-with-env.py --env-file .env
COMMAND ...` accepts literal assignments only, rejects unsafe files, and never
evaluates shell code or prints credential values. Live checks are opt-in through
`scripts/live-validation.py`; see [implementation evidence](automation-validation.md).

## Recorded sessions

`twi history sessions` lists recorder sessions, newest first, as one
`history_session` record each ([schema](schemas/history-session-v1.schema.json)):

```sh
twi history sessions
twi history sessions -t alpha --since 24h --limit 10 --format text
```

A session is the capture intervals one `twi record` or `twi chat
--record-history` run wrote; `origin` is `record` or `tui`. Sessions are a
read-only view over those intervals, not stored rows. Each channel lists its
intervals (a part and rejoin adds one), `message_count`, the visible messages
it received within them, and `partial`, set when retention removed records
from its first interval. `ended` is null while an interval is open, `clean`
means every interval ended in an orderly stop, and `healthy` that an open
interval's heartbeat is fresh. A crashed session stays open until the next
writer starts and ends it, unclean, at its last heartbeat. `-t` selects the
sessions that captured a channel and still lists all of their channels;
`--since` keeps sessions still capturing at or after the time; `--limit`, 1 to
1000 (default 100), keeps the newest.

Export a session's messages for one channel with consume over the session's
`started` and `ended` (leave out `--until` while it is open):

```sh
twi consume --source history -t alpha --time-field received \
  --since 2026-10-12T12:00:00Z --until 2026-10-12T13:00:00Z --allow-partial
```

Events carry no session. The export, like `message_count`, is the channel's
stored messages in that window, so it also returns messages another recorder
stored for the same channel then. Retention deletes a session once all of its
intervals ended before the retention cutoff, and a `partial` channel has
already lost its oldest messages.

## Explicit offline history upgrade

Stop the recorder holding the database writer lease, then run:

```sh
twi history upgrade --history /path/to/existing/history.sqlite3
```

This command requires an existing private database. It does not create a missing
file or parent directory, start network recording, prune history, or change the
retention policy. It performs supported schema migrations and returns the normal
`history_status` JSON with `database_schema`. Store UUID, sequence numbers, and
cursor positions remain stable. Cancellation interrupts migration and rolls
back the active transaction. Keep a consistent backup before upgrading valuable
stores: run `twi history backup` after stopping the writer.

Schema7 repairs previously removed notice/message bodies and reply previews,
including older user-clear controls that did not apply their privacy effects.
Legacy notice identities that cannot be matched reliably are redacted
conservatively; suppression persists for delayed copies. Schema6 read-only
queries apply logical privacy overlays without changing the file. Older schemas
require an explicit writer upgrade; `history prune --dry-run` stays read-only
and cannot upgrade them. Physical remnants in old WAL pages/backups are outside
the logical redaction guarantee.

## Backups

Copy the store into a new private file:

```sh
twi history backup --to /path/to/private/backups/history-2026-10-12.sqlite3
```

The command takes the store's writer lock without opening the store as a
writer, so nothing migrates or prunes it during the copy. Stop the recorder,
or the `twi chat --record-history` session, first: while one runs, the backup
exits 7 with `history_unavailable`. Readers may keep running. A missing store
exits 6. The destination must not exist and its directory must pass the
private-file policy (0700, created when missing); an existing destination or
an unsafe directory exits 7 with `storage_failed` before anything is written.

The copy is a consistent SQLite snapshot (`VACUUM INTO`) that includes the
committed contents of the WAL, written with mode 0600. twi then merges its
search index and vacuums it, so the copy keeps no search terms or free pages
left over from moderated and pruned messages, and checks its integrity, store
UUID and schema. A failed or interrupted backup removes the partial file. On success it prints one
`history_backup` record ([schema](schemas/history-backup-v1.schema.json)): the
copy's absolute path, size, store UUID, schema and high-water mark.

The copy keeps the store's UUID and sequence numbers, so the store's cursors
and cursor files stay valid against it, and `twi history status --history COPY`
reads it. Redaction stays logical (ADR 0008, ADR 0013): the copy holds the
records the store held when it was taken, and reads of it apply the same
moderation. A schema 6 store, which applies moderation only when it is read,
keeps moderated text in the copy as it does in the store. Later moderation
never reaches a copy, and neither file proves physical secure erase.

To recover, stop all processes using the store, preserve the failed database
and any matching `-wal`/`-shm` files together, and restore the consistent backup
at the original database path with mode0600. Move the failed sidecars away from
that original path before opening the restored database. Keep its directory at
0700. A restored pre-upgrade store can then be upgraded explicitly again. Do
not replace an active recorder's files or copy only its main database while its
WAL is changing. Backups retain their own historical bodies and need the same
private storage and retention controls.
