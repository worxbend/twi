# 0008: Local SQLite history with explicit capture coverage

Status: accepted.

Use CGO-free modernc SQLite, WAL, FULL synchronous mode, one OS-locked writer,
private state files, and bounded readers. Store observed normalized events,
identity deduplication, capture intervals/gaps, and monotonic sequence cursors.
Replay and follow share the database; no independent live handover or hidden daemon.
Retention and moderation preserve accurate cursor/coverage failures.

Consequences: prior chat requires earlier recording. Coverage is observation
coverage, never arbitrary Twitch backfill or guaranteed exactly-once delivery.
Checkpoints permit repeated output after crashes. Network filesystems are unsupported.

## Addendum (2026-11-29): one gap rule for every capture recorder

Context: two recorders write capture coverage. `twi record`
(`internal/cli/record.go`) and `history.Attachment`, which backs
`twi chat --record-history`, wrote different rows for the same upstream
event (review findings ARCH-031, DATA-004, CLI-009). On an upstream overflow,
`twi record` ended and re-began coverage, wrote a gap for every selected
channel, and attached the lost count when one channel was selected. The
attachment kept coverage, wrote gaps for ready channels only, and attached
the count when one channel was ready. The two also disagreed on transport
loss and storage failure. The tests in `internal/cli/record_test.go` and
the attachment's own tests pinned each path.

Decision: every capture recorder follows these rules.

1. Coverage is the capture interval. A gap row records a known loss and its
   cause. It never stands in for ending an interval.
2. Gap rows name only channels that are ready, meaning they have an open
   capture interval, when the loss happens. A selected channel that never
   became ready has no coverage to interrupt.
3. Upstream overflow (`upstream_overflow`). The connection and channel
   readiness survive, so coverage continues and no interval ends. Each ready
   channel gets one gap from the event's `Since` to its `At`, with the end
   1ns exclusive. The lost count is attached only when exactly one channel
   is ready: an aggregate count over several channels cannot be attributed
   to any one of them. A recorder rejects a zero or inverted interval and a
   count above `MaxInt64`.
4. Transport loss (`disconnected`, `reconnecting`, `authorization_failed`).
   Readiness is gone. The recorder ends the session's coverage at the event
   time, unclean, and writes one gap with the reason for each channel that
   was ready. Coverage resumes only on a new ready event.
5. Recorder failure (`recorder_storage_failure`, and `recorder_overflow` for
   the attachment's full queue). The recorder writes one gap per ready
   channel per failure, then ends coverage unclean. The gap starts at the
   earlier of the last durable write and the oldest pending record's
   receive time, so a pending record received before the last durable
   write still falls inside the gap. It ends 1ns after the failure.

Alternatives rejected:

- Ending and re-beginning coverage on overflow. It splits one connection
  into two intervals, so `twi history status` shows different boundaries
  for the same outage depending on the command. It adds nothing: coverage
  checks merge back-to-back intervals, and the gap rows already mark the
  overflow window incomplete.
- Gap rows for every selected channel. A channel without coverage loses
  nothing, and counting selected rather than ready channels attached the
  lost count to a channel that was not receiving.
- Ending coverage on a transport loss without a gap row, as the attachment
  does. The reason would disappear from `twi history status`, and
  `twi record` users already see it.

State when this addendum was written (T-096):

| Rule | `twi record` | `history.Attachment` |
| --- | --- | --- |
| 3, overflow coverage, channels and count | meets (changed by T-096) | meets |
| 3, overflow input checks | no checks | meets |
| 4, transport-loss gap rows | one per selected channel | none |
| 5, failure gap channels | ready only | every selected |
| 5, failure gap start | meets | last durable write only |
| 5, one gap per failure | writes it twice: the final flush retries the failed batch | meets |

T-097 moved both paths onto one `capture.Recorder` that implements every
rule, and deleted `history.Attachment`. The rule tests now live in
`internal/capture/recorder_history_test.go` and
`internal/capture/recorder_test.go` and, for `twi record`, in
`internal/cli/record_test.go`.

Consequences: a `twi record` capture keeps one interval across an upstream
overflow, and its overflow gap now carries the lost count when exactly one
channel is ready. Coverage and replay answers do not change, because a gap
row already made the overflow window incomplete for every ready channel.

## Addendum (2026-11-29): a heartbeat vouches for durable records

Context (T-209): a recorder commits batches asynchronously, so a record
received before a follow's `--until` could become durable after the until
had passed. The follow read the high-water mark once at the until, drained
up to it, and exited 0 without that record. Coverage could not catch it:
it proves a recorder was live, not that it had stored what it received.

Decision:

1. A recorder heartbeats at time T only after every record handed to it
   before T is durable: it applies the commands already queued, flushes,
   then writes the heartbeat with the time it started. It ends a channel's
   or a session's coverage only after storing what it holds.
2. A follow with an until ends only once the until has passed and, for
   every channel, the live recorder has heartbeated at or after the until,
   or no recorder is live any more. Until then it keeps following. It then
   checks coverage and drains to the high-water mark as before.

Consequences: `consume --history --follow --until` ends up to one
heartbeat interval (2 s) after the until while a recorder runs. A record
still in the reader's own buffer, not yet handed to the recorder, is not
covered by rule 1. With `--time-field event` a record whose event time is
before the until can still be received after it; coverage describes
observation time, so the follow cannot vouch for such late events.

## Addendum (2026-12-18, MT-14): sessions and backups

Session listing (`twi history sessions`) is a read-only view over
`capture_intervals`: a session is the intervals that share a session id,
grouped when read, with no stored row and no schema change. Events carry no
session, so a session's message counts, and the consume window that exports
it, are the channel's stored events within its intervals, whichever recorder
stored them. Retention deletes intervals that ended before its cutoff, and so
the sessions made of them; a channel whose first interval starts at or before
its retention bound is reported partial.

`twi history backup` holds the writer lock for the whole copy, so it never runs
beside a recorder and never migrates or prunes. It copies with `VACUUM INTO`,
then merges the copy's FTS5 index (`optimize`) and vacuums it, so the copy
carries no search terms or free pages of moderated or pruned messages, and
checks its integrity, UUID and schema. Redaction semantics stay logical, not
physical: a copy holds the records the store held when it was taken, reads of
it apply the same moderation, later moderation never reaches it, and neither
file proves physical erasure (ADR 0013).
