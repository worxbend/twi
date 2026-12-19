# History batching, failure acceptance, and performance budget

Measured 2026-10-12 with Go 1.27.2 on Linux x86_64. Reproduce with:

```sh
go test -count=1 -v ./internal/history/sqlite -run TestSlowConsumerWorkload
go test -race ./internal/history/...
scripts/history-disk-full-smoke.sh
go test ./internal/cli -run TestOutputBeforeCheckpointCrashReplaysDuplicate
```

The workload records 600 messages across two busy channels while a third channel
remains quiet but has explicit capture coverage. Ingestion uses 100-record
transactions and a two-batch producer queue. Historical output reads pages of
64 messages and deliberately sleeps 1 ms after each output message. Live writes
continue between pages; the reader releases each SQL transaction before sleeping.
The captured high-water boundary excludes those later records from the replay.

Observed baseline:

| Metric | Measured | Regression budget |
| --- | ---: | ---: |
| Ingestion throughput | 9,591 records/s | 600 records within 10 s |
| Heap growth across ingestion and replay | 1,059,336 bytes | 64 MiB |
| Maximum queued producer batches | 2 | 2 |
| Maximum replay page | 64 messages | 64 |
| WAL size at end of workload | 1,062,992 bytes | 16 MiB |
| Maximum page output latency | 68.32 ms | 2 s |

These deliberately broad CI budgets detect runaway buffering, pinned read
transactions, or stalled ingestion. Throughput depends on CPU, storage, and
instrumentation; these figures are local measurements rather than Twitch
capacity claims. `TestSlowConsumerWorkload` enforces every budget and reports
fresh measurements with `-v`. Race instrumentation has also passed these gates.

The foreground recorder commits at 100 messages or the next 100 ms tick, whichever
comes first, and flushes pending records before recording a transport gap and
before completing graceful shutdown. A process kill can lose the current batch;
restart marks the prior capture interval unclean rather than inventing continuity.

Failure acceptance exercises the actual SQLite engine and processes:

- `TestSQLiteDiskFullRollsBackBatch` restricts SQLite's page allocation, triggers
  real `SQLITE_FULL`, and checks the batch remains absent. This proves database
  exhaustion behavior.
- `TestIsolatedFilesystemFull`, run by `scripts/history-disk-full-smoke.sh`,
  fills a fresh private 8 MiB container tmpfs until the operating system returns
  `ENOSPC`. The nonroot, network-disabled container reached exhaustion after
  8,192,000 filler bytes. Append then returns `ErrStorageFull`, preserves the
  previous committed sequence, and records unclean capture after capacity is
  restored. The container tmpfs disappears at exit; the host disk is never filled.
- `TestCorruptDatabaseRejected` overwrites a closed database and checks startup
  rejects its contents.
- `TestProcessKillRecoveryAndInterruptedMigration` kills subprocesses holding an
  active writer and an unfinished DDL transaction. Restart releases stale writer
  ownership, preserves committed records, marks capture unclean, and rolls back
  the incomplete schema change.
- `TestOutputBeforeCheckpointCrashReplaysDuplicate` exits a `--cursor-file`
  consumer subprocess after writing its second page of output, before that
  page's checkpoint. Restart repeats that page, and no earlier record, then
  persists the completed checkpoint.
- `TestPruneBetweenPageAndEmission` removes a row after paging but before emission;
  refresh reports an expired cursor instead of emitting a stale buffered body.

# Explicit search and interactive capture

Schema 6 adds an FTS5 Unicode phrase index for `message` event bodies.
User notifications and moderation controls remain available through historical
consumption with `--events all`; they are outside this search index.
Search accepts a literal phrase (or a quoted prefix query with `--prefix`,
appending a single `*` outside the quotes), optionally filters by channel,
author login (`--author`), and received-time window (`--since` / `--until`),
orders results newest first (`--order newest`, default) or by FTS5 BM25 score
with newest-first tie-breaking (`--order relevance`), and caps results at
1,000. SQL and FTS operators in the input remain literal. Transactional
triggers remove moderated or pruned bodies from the searchable index. Existing
stores migrate atomically when explicitly opened by a recorder or prune
command.

```sh
twi history search --history /path/to/history.sqlite3 --query 'hello chat' --limit 100
twi history search --history /path/to/history.sqlite3 --query speedrun --prefix --author @alice --since 24h --order relevance
```

Search only inspects locally captured records and does not assert complete
historical coverage. Stores older than schema 6 require an explicit writer upgrade before read-only
use. `twi history upgrade --history PATH` performs that offline upgrade without
starting a recorder or changing retention policy. Read-only schema-6 stores apply
logical privacy protection immediately; an explicit writer persists repairs as
schema 7. The schema-6 FTS index remains message-event-only; `--author` uses
the schema-8 `author_login` column when present and falls back to
`json_extract(e.payload, '$.author.login')` on read-only schema 6 and 7 stores.

Search reads the FTS5 index newest first and stops once it has `--limit`
visible matches. Until 2026-12-18 it ordered by `e.seq`: SQLite then
collected every match and sorted them in a temporary B-tree before applying
the limit, so a common word cost time in proportion to the messages that
contain it. It now joins `event_search f CROSS JOIN events e ON e.seq=f.rowid`
and orders by `f.rowid DESC` (`--order newest`) or `bm25(event_search), f.rowid
DESC` (`--order relevance`). Pinning the join order with `CROSS JOIN` keeps
SQLite driving from `event_search` and looking up `events` by primary key even
without `ANALYZE` statistics: with a plain `JOIN` and a single channel plus
`--since`/`--until`, SQLite otherwise chose `event_channel_received` as the
outer loop and ran per-row FTS5 probes (`:=M2`) plus a temporary B-tree.
`TestSearchReadsMatchesNewestFirst` pins the plan for every filter combination
class (unfiltered, channel, prefix, time-bounded, author-bounded, and combined)
without statistics and after `ANALYZE`: `SCAN f VIRTUAL TABLE INDEX 192:M2`
and `SEARCH e USING INTEGER PRIMARY KEY` with no `USE TEMP B-TREE` for newest
order, and `SCAN f VIRTUAL TABLE INDEX 0:M2` with `SEARCH e USING INTEGER
PRIMARY KEY` (no `events` scan or per-row FTS5 probes) for relevance order.
`TestSearchMatchesLegacyOrder` checks that results and their order match the
old query's.

```sh
go test -run '^$' -bench 'BenchmarkSearch$' -benchmem -count=6 ./internal/history/sqlite
```

`BenchmarkSearch` seeds 200,000 messages that all contain "body" and searches
for it with the default limit of 100, in every channel and in a two-channel
list (plus prefix, time-bounded, author-bounded, and relevance sub-benchmarks),
under the benchmark's cancellable context. Before and after binaries
were interleaved, six samples each, compared with `benchstat` (2026-12-18,
same CPU, Go 1.27.5, all 16 threads, load average 2-4):

| Measurement | Before (`ORDER BY e.seq`) | After (`ORDER BY f.rowid`) |
| --- | ---: | ---: |
| `BenchmarkSearch/all-channels`, 200k matches | 358.3 ms, 1,340 allocs | 0.551 ms (-99.8%, p=0.002), 1,285 allocs |
| `BenchmarkSearch/channel-list`, 200k matches | 360.6 ms, 1,348 allocs | 0.563 ms (-99.8%, p=0.002), 1,294 allocs |

The slowest of the twelve samples after the change took 0.74 ms.

### Search on a 1.15 GiB store

Measured 2026-12-19 on AMD Ryzen 7 5700X (16 threads), Go 1.27.5, Linux amd64
ext4, against a seeded schema-8 store of 1,500,000 messages (1,235,922,944
bytes / 1.15 GiB, 5 channels, 1,000 authors, 30-day received-time span,
`--limit 100`, 1 warmup + 5 measured runs per query):

| Order | Query class | Filters | Median | Min–Max |
| --- | --- | --- | ---: | ---: |
| `newest` | Common (`"hello"`, ~300k hits) | none | 0.54 ms | 0.50–0.59 ms |
| `newest` | Prefix (`"speedrun"*`, ~18.8k hits) | none | 1.64 ms | 1.49–2.08 ms |
| `newest` | Rare (`"golden ticket"`, 600 hits) | none | 0.53 ms | 0.53–0.56 ms |
| `newest` | Common (`"hello"`) | `--channel alpha --since 168h` | 0.52 ms | 0.51–0.54 ms |
| `newest` | Common (`"hello"`) | `--channel alpha` + 24h window 15d ago | 171.5 ms | 171.1–174.5 ms |
| `newest` | Common (`"hello"`) | `--author viewer0` (all channels) | 62.0 ms | 61.9–62.1 ms |
| `newest` | Rare (`"golden ticket"`) | `--channel alpha --author viewer0` | 0.81 ms | 0.72–0.98 ms |
| `newest` | Prefix (`"speedrun"*`) | `--channel alpha --author viewer0` + 18d window | 6.76 ms | 6.33–7.00 ms |
| `relevance` | Rare (`"golden ticket"`, 600 hits) | none | 5.16 ms | 4.42–5.52 ms |
| `relevance` | Prefix (`"speedrun"*`, ~18.8k hits) | none | 68.6 ms | 68.4–69.2 ms |
| `relevance` | Medium (`"good game"`, ~45.4k hits) | none | 236.8 ms | 236.3–237.5 ms |
| `relevance` | Common (`"hello"`, ~300k hits) | none | 878.2 ms | 876.0–881.9 ms |
| `relevance` | Common (`"hello"`) | `--channel alpha --since 168h` | 490.6 ms | 487.5–493.2 ms |
| `relevance` | Common (`"hello"`) | `--channel alpha --author viewer0` | 376.0 ms | 374.0–378.0 ms |
| `relevance` | Prefix (`"speedrun"*`) | `--channel alpha --author viewer0` + 18d window | 36.5 ms | 36.4–37.3 ms |

Newest-first queries stop as soon as 100 matching rows pass the filters
(sub-millisecond when recent matches exist; ~171 ms when walking past half of a
300k-hit doclist to reach a 15-day-old window). Relevance queries score every
matching row that survives the `events` filters with `bm25(event_search)`, so
their cost scales with the surviving match count (5 ms for a rare phrase,
36–69 ms for a prefix family, 376–878 ms for a 300k-hit common word).

`capture.Open` starts the recorder that `twi record` and
`twi chat --record-history` share. A ready event starts capture only after
confirmed channel readiness; a transport loss writes a gap and ends coverage.
One goroutine owns the store; callers hand it events through a bounded
1,024-command queue. It hands each full batch to one commit goroutine and
keeps draining the queue into the next batch, so at most 1,224 events wait
(see "Recorder bursts" below). `Offer` (the chat UI) never waits, and a full
queue stops capture and marks it unclean; `Observe` (`twi record`) waits for room.
`Errors` reports failures; `Close` flushes and records capture completion.
The recorder requires an explicit channel selection and creates no daemon.

# Schema 7 legacy privacy repair

Schema 7 atomically reconciles retained text against deletion tombstones and
user/channel moderation boundaries. It also derives missing user boundaries
from already stored `user_messages_cleared` controls, which older dispatch code
persisted without applying them. Messages, notifications, system-text aliases,
notice parameters, fragments, and reply previews are protected. Store UUID,
sequences, and cursor positions remain unchanged.

Early notification records sometimes used a subtype such as `sub`, or an empty
ID, instead of the original message UUID. Matching a later deletion precisely is
impossible for those rows. If a channel deletion overlaps that older notification,
repair conservatively clears its body. Unmatched reply previews are also cleared
when they could refer to an ambiguous removed notification. A late notification
with the same author and old timestamp cannot restore that content, even with a
missing or newly recovered UUID. Later notifications remain readable.

Read-only schema-6 replay, refresh, search results, and tail selection apply the
same logical protection without modifying the database. Actual writer upgrade
persists body removal and refreshes FTS transactionally. Older unsupported schemas
fail with explicit upgrade guidance rather than leaking content or reporting raw
missing-column errors. `OpenExistingWriterContext` never creates a missing
store or its parent directory and refuses to initialize an empty file.

# Batch, reply and moderation cost

The slow-consumer workload above contains only plain messages. Reply and
moderation writes look up rows by `message_id` and author. Until T-014 to
T-017 those lookups scanned the whole channel (PERF-001, PERF-002, PERF-031),
so their cost grew with store size, and a slow flush can overflow the
128-command recorder queue, which ends capture (PERF-015). PERF-002 supersedes
DATA-034.

```sh
GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkAppendBatch100' -benchmem -benchtime=1s -count=5 ./internal/history/sqlite
go test ./internal/history/sqlite -run 'TestMessageIDLookupsUseIdentityIndex' -v
```

`BenchmarkAppendBatch100` and `BenchmarkAppendBatch100Replies` seed one channel
with 20,000 messages from 500 authors through `AppendBatch`, then time one
100-record batch per iteration. Every iteration commits, so the store grows by
100 rows per iteration from that size. `BenchmarkModerationOnLargeChannel`
seeds 200,000 messages (half replies) and times one round of 100 bans and 100
deletions in batches of 10; it reports the p99 batch latency.

T-010 baseline (2026-11-28, AMD Ryzen 7 5700X, Go 1.27.2, `GOMAXPROCS=2`,
medians of five one-second samples). The host was shared with other heavy jobs
(load average about 100 on 16 threads), so times are an upper bound:

| Benchmark | ms per 100-record batch | Records/s | Allocations/op |
| --- | ---: | ---: | ---: |
| `BenchmarkAppendBatch100` (plain) | 59.4 | 1,682 | 7,783 |
| `BenchmarkAppendBatch100Replies` | 5,195 | 19 | 15,070 |

Times spread 70-100% between samples on that host. A reply batch still costs
about 90 times a plain one, which matches PERF-001: each reply runs channel
scans. Rerun on an idle host before using these as a before figure.

T-015 (2026-11-28, same CPU, Go 1.27.4, all 16 threads, load average 20-50)
caches the legacy-notice check per channel for one `AppendBatch`, so a reply
batch walks the channel once instead of once per reply. Before and after
binaries were interleaved, eight samples each, compared with `benchstat`:

| Measurement | Before (T-014) | After (T-015) |
| --- | ---: | ---: |
| `BenchmarkAppendBatch100Replies`, 20k rows | 846.8 ms, 119 records/s | 36.9 ms, 2,729 records/s (p=0.000) |
| `BenchmarkAppendBatch100` (plain), 20k rows | 20.4 ms | 26.3 ms (no significant change, p=0.878) |
| 100-reply batch, `TestReplyIngestDoesNotScaleWithStoreSize` | 176 ms at 5k, 2.48 s at 50k (ratio 14.1) | 36 ms at 5k, 100 ms at 50k (ratio 2.75) |
| Rows rewritten by a repeated ban, `TestModerationIsIdempotentOnWrites` | 23 | 0 |

Samples spread 120-270% on the loaded host. The once-per-batch legacy-notice
check, user moderation by author and the reply-preview UPDATE still walk the
channel; T-017's schema 8 indexes remove those scans.

T-017 (2026-11-28, same CPU and Go, all 16 threads, load average 10-55) adds
schema 8 (see below). User moderation matches the indexed `author_id` or
`author_login` column, and the reply-preview UPDATE runs only for replies to
the messages this moderation removed, through `reply_parent_id`. A channel
clear needs no reply UPDATE, because it deletes every reply it could reach.
`TestModerationStatementsUseIndexes` pins each plan. Before and after binaries
were interleaved, eight samples each for the batch benchmarks; one round of
the moderation benchmark took over five minutes before, so it has one before
sample:

| Measurement | Before (T-016) | After (T-017) |
| --- | ---: | ---: |
| `BenchmarkModerationOnLargeChannel`, 200k rows, one round | 338 s, p99 batch 43.6 s (n=1) | 2.55 s, p99 batch 269 ms (n=3) |
| One ban at 50k rows, `TestModerationCostIsIndexed` | 293 ms | 6-7 ms |
| `BenchmarkAppendBatch100` (plain), 20k rows | 16.9 ms, 7,614 allocs | 20.7 ms (no significant change, p=0.505), 7,912 allocs (+3.9%) |
| `BenchmarkAppendBatch100Replies`, 20k rows | 43.1 ms | 48.1 ms (no significant change, p=1.000) |
| 100-reply batch, `TestReplyIngestDoesNotScaleWithStoreSize` | 36 ms at 5k, 100 ms at 50k | 30 ms at 5k, 57 ms at 50k (ratio 1.9) |

The moderation p99 is a batch of 10 bans, each redacting the banned user's 400
rows (200 replies) and their FTS entries: real writes, no channel scan. Each
insert now maintains up to three more partial indexes, which the plain batch
benchmark cannot separate from host noise.

T-103 (2026-11-29, same CPU and Go, all 16 threads, load average 12-45).
A CPU profile of the batch benchmarks put SQLite statement preparation
(`sqlite3Prepare`) at about 34% of `AppendBatch` CPU, over PERF-016's 10%
threshold. A writer now prepares the three statements every record runs (the
tombstone and boundary lookups and the insert) once at open, and each batch
binds them to its transaction with `tx.StmtContext`. Before (pre-T-103) and
after binaries were interleaved, five samples each, medians:

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkAppendBatch100` (plain), 20k rows | 16.3 ms, 7,913 allocs, 557 KB | 10.1 ms, 8,824 allocs, 619 KB |
| `BenchmarkAppendBatch100Replies`, 20k rows | 22.3 ms, 13,130 allocs, 747 KB | 18.6 ms, 14,043 allocs, 809 KB |

`database/sql` allocates about nine more objects per record on the prepared
path (statement dependency tracking), so allocations rise 7-12% while time
falls 17-38%. PERF-017 (same task) re-reads only the records a later in-batch
moderation reached; `BenchmarkAppendBatch100AfterDeletion`, one deletion then
99 messages, went from 11,400 to 7,900 allocations per batch before the
prepared statements landed.

Iteration 4 (2026-12-18, same CPU, Go 1.27.4, all 16 threads, load average
under 2). A CPU profile of the reply batch still put statement preparation
(`newStmt`) at about 10% of samples: the parent-state and channel-boundary
lookups replies run were ad hoc. A writer now prepares them with the
others. The tombstone and boundary checks every redactable record runs are
one `EXISTS ... OR EXISTS ...` statement, which saves one `database/sql`
execution, about 20 allocations, per record; `TestErasedLookupIsIndexed`
pins its plan. Separately, prune's age cutoff was
`MAX(seq) WHERE received_at<?`, which no index serves, so SQLite walked rowids
backwards from the newest event. An idle prune, which `twi record` runs every
few seconds under the write mutex, took 9.5 ms at 50k rows, 39 ms at 200k
and 80 ms at 400k, and blocked ingest meanwhile. The cutoff now skips from
channel to channel and reads only each channel's expired range of
`event_channel_received`; `TestPruneCutoffUsesChannelReceivedIndex` pins the
plan, and `TestPruneCutoffMatchesLegacyCutoff` compares it with the old query.
`BenchmarkPruneIdle` seeds 200,000 messages over eight channels through
`AppendBatch` (about 17 s) and times one prune with nothing to remove.

```sh
go test -run '^$' -bench 'BenchmarkAppendBatch100$|BenchmarkAppendBatch100Replies$|BenchmarkPruneIdle$' -benchmem -count=6 ./internal/history/sqlite
```

Before (iteration 3) and after binaries were interleaved, six one-second
samples each, medians; each change in the table is significant at p<=0.004 with
`benchstat`:

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkAppendBatch100` (plain), 20k rows | 8.41 ms, 8,824 allocs, 619 KB | 8.01 ms, 6,829 allocs, 543 KB |
| `BenchmarkAppendBatch100Replies`, 20k rows | 13.41 ms, 14,224 allocs, 825 KB | 10.33 ms, 12,731 allocs, 781 KB |
| `BenchmarkAppendBatch100AfterDeletion`, 20k rows | 8.62 ms, 8,822 allocs | 8.17 ms, 6,848 allocs |
| `BenchmarkPruneIdle`, 200k rows | 38.06 ms | 0.19 ms |

The reply batch time ranges did not overlap (13.15-13.66 ms against
10.01-10.58 ms). A reply's prepared parent-state lookup costs about five more
allocations than the ad hoc query did, which the merged check more than repays.

Driver refresh (2026-12-18, same CPU, Go 1.27.5, all 16 threads, load average
under 2). `modernc.org/sqlite` moved from v1.60.1 (SQLite 3.53.4) to v1.64.0
(SQLite 3.54.1, `modernc.org/libc` v1.80.1); twi's code did not change. The
driver's changelog says that on Go 1.27 it scans INTEGER and FLOAT columns
without boxing each value and makes two allocations fewer per `Exec`. Before
and after test binaries were interleaved, six samples each, medians; every
change in the table is significant at p<=0.004 with `benchstat`:

```sh
go test -run '^$' -bench 'BenchmarkAppendBatch100$|BenchmarkAppendBatch100Replies$|BenchmarkRefreshPage$' -benchmem -count=6 ./internal/history/sqlite
go test -run '^$' -bench BenchmarkRecordedWorkload -benchtime=10000x -benchmem -count=6 ./internal/history/sqlite
```

| Measurement | sqlite v1.60.1 | sqlite v1.64.0 |
| --- | ---: | ---: |
| `BenchmarkAppendBatch100` (plain), 20k rows | 7.98 ms, 6,830 allocs, 531 KiB | 7.37 ms (-7.6%), 6,032 allocs (-11.7%), 510 KiB |
| `BenchmarkAppendBatch100Replies`, 20k rows | 10.29 ms, 12,732 allocs, 763 KiB | 9.59 ms (-6.8%), 11,532 allocs (-9.4%), 744 KiB |
| `BenchmarkRefreshPage`, one 128-record page | 1.047 ms, 3,807 allocs | 1.015 ms (-3.1%), 3,551 allocs (-6.7%) |
| `BenchmarkRecordedWorkload`, per append | 123.3 µs, 92 allocs | 117.3 µs (-4.9%), 86 allocs (-6.5%) |

Replay time and the store's size on disk did not change.

# Recorder bursts

```sh
TWI_PERF_BUDGETS=1 go test ./internal/capture -run TestRecorderSurvivesBurst -count=20 -v
```

`TestRecorderSurvivesBurst` (named `TestAttachmentSurvivesBurst` before
T-212) offers 2,000 events at 2,000/s (20 every 10 ms) to a chat UI
recorder over a store seeded with 50,000 rows; 10% are
replies and 1% message deletions. Before T-098 the run goroutine stored
each batch itself, so nothing left the 128-command queue while a commit ran:
a commit slower than 64 ms filled it and ended capture with
`recorder_overflow` (PERF-015).

T-098 (2026-11-29, same CPU, Go 1.27.4, all 16 threads). The run goroutine
now hands each full batch to one commit goroutine and keeps filling the
next batch; a second full batch, a partial-batch tick while a commit runs,
and every other store call (coverage, gaps, heartbeat, retention) wait for
that commit, so store calls never overlap and keep event order. Close no
longer cancels a running commit, which used to surface as an `interrupted`
storage failure.

Commit latency under the burst, measured by timing `AppendBatch` with the
old 128-command queue raised to 4,096 so a slow run could finish:

| Host load average | Commit p50 | Commit p99 | Queue high-water |
| --- | ---: | ---: | ---: |
| 4-20 | 11-13 ms | 13-20 ms | 40 |
| 40-60 | 13-91 ms | 17-189 ms | 40-1,093 |

The queue is sized from the slowest commit, rounded up: 2,000 events/s x
250 ms x 2 = 1,000, so 1,024 commands. With one batch filling and one
committing, a recorder holds at most 1,224 events: about 1.7 MiB of queued
1,728-byte `chatservice.Event` values plus 200 552-byte records, before
their strings. `recorder_overflow` still ends capture once that bound is
exceeded, as ADR 0008 rule 5 says.

| Burst test | Before (128-command queue, synchronous commit) | After |
| --- | ---: | ---: |
| `-count=20` | 11 of 20 failed with `recorder attachment queue full` (load 11-48) | 0 of 20 failed (load 3-7) |
| Interleaved binaries, 20 rounds each, load 9-37 | 4 of 20 failed | 0 of 20 failed |
| Queue high-water at load 4-20 | 40 | 19 |

The burst test skips under `-race` as well as `-short`: the instrumented
pure-Go SQLite driver commits too slowly to keep up with 2,000 events/s, so
it overflows the bound by design. Five race runs failed that way and
reported no data race.

Since T-212 it also runs only with `TWI_PERF_BUDGETS=1`. It measures real
SQLite commits against 2,000 events/s, so host load alone failed it in a
plain `go test ./...` at load average 25. Two fake-clock tests hold its
contract in every run: `TestRecorderQueueOverflowEndsCaptureUnclean` pins
the 1,224-event bound exactly, and `TestRecorderAbsorbsBurstWhileCommitsLag`
offers the same burst to a store whose first commit runs 500 ms and every
later one 50 ms (the 2,000 records/s objective).

# Replay refresh

Replay (`consume --history`) and the chat UI's history source re-read each
buffered record with `Refresh` just before they emit it, so moderation that
lands after a page was read, for example while a send is blocked, still
removes the record. That is one query per record by sequence number. Since
2026-12-18 each store prepares the query on its first `Refresh` and keeps it
until `Close`; before, SQLite parsed it again for every record.

```sh
go test -run '^$' -bench 'BenchmarkRefreshPage' -benchmem -count=10 ./internal/history/sqlite
```

`BenchmarkRefreshPage` refreshes each record of one 128-record page of a
2,000-message store. Before and after binaries were interleaved, ten samples
each, compared with `benchstat` (2026-12-18, same CPU, Go 1.27.4, all 16
threads, load average about 1):

| Measurement | Before (parsed per record) | After (prepared once per store) |
| --- | ---: | ---: |
| `BenchmarkRefreshPage`, one 128-record page | 1.872 ms, 3,679 allocs, 276 KiB | 1.043 ms (-44.3%, p=0.000), 3,806 allocs (+3.4%), 273 KiB |

Per record that is 14.6 µs before and 8.1 µs after.

Until 2026-12-18 `BenchmarkRefreshPage` passed `context.Background()`, but
replay and the chat history source pass a cancellable context. Under one,
`database/sql` and the SQLite driver each start a goroutine per query to
watch it, so a page cost about a third more than the benchmark showed. The
benchmark now passes `b.Context()`. `Refresh` returns a cancelled context's
error first, then runs its one-row primary-key read under
`context.WithoutCancel`. Before and after binaries were interleaved, ten
samples each, compared with `benchstat` (2026-12-18, same CPU, Go 1.27.5,
all 16 threads, load average 1-2):

| Measurement | Before, `context.Background()` | Before, `b.Context()` | After, `b.Context()` |
| --- | ---: | ---: | ---: |
| `BenchmarkRefreshPage`, one 128-record page | 1.041 ms, 3,550 allocs, 268 KiB | 1.399 ms, 4,752 allocs, 327 KiB | 1.030 ms (-26.4% against `b.Context()` before, p=0.000), 3,678 allocs, 270 KiB |

The one extra allocation per record is the `WithoutCancel` wrapper. Under
`context.Background()` the new `Refresh` measured 1.026 ms and 3,678
allocations, so the benchmark's context no longer changes the result.

# Cursor-file replay

`twi consume --cursor-file` used to write each record to stdout and then
replace its cursor file: a temporary file, two fsyncs and a rename per
record. Since 2026-12-19 it holds the output of one page (up to 256
records), or of what one follow poll read, writes it to stdout in one write
and then replaces the cursor file once. Where a run ends inside a page, at
`--count`, on a closed pipe or on cancellation, it writes the cursor for the
last record written in full, so a graceful stop still leaves an exact
cursor. A crash between a write and its cursor file repeats at most that
page.

```sh
TMPDIR=/path/on/disk go test -run '^$' -bench BenchmarkHistoryCursorFileReplay -benchmem -count=10 ./internal/cli
```

`BenchmarkHistoryCursorFileReplay` replays a 2,000-message store, eight
pages, with a new cursor file each op, through the context-bound stdout
`twi consume` uses. The before binary was built from commit `c79d5574` with
the same benchmark file added. Before and after binaries were interleaved,
ten samples each, compared with `benchstat` (2026-12-19, same CPU, Go
1.27.5, all 16 threads; ext4 run at load average 3-4, tmpfs run at load
average 3-5):

| Measurement (2,000 records) | Before (cursor file per record) | After (cursor file per page) |
| --- | ---: | ---: |
| `BenchmarkHistoryCursorFileReplay` on disk-backed ext4 (`TMPDIR` on `/dev/sda1`) | 4,068.0 ms, 491.8 records/s, 146.8k allocs, 18.3 MiB | 53.7 ms (-98.7%, 75.8x, p=0.000), 37.28k records/s, 94.2k allocs (-35.8%), 11.9 MiB |
| `BenchmarkHistoryCursorFileReplay` on tmpfs (no device fsync wait) | 127.8 ms, 15.65k records/s, 146.3k allocs, 16.3 MiB | 37.3 ms (-70.8%, 3.4x, p=0.000), 53.67k records/s, 94.2k allocs (-35.7%), 11.9 MiB |

On disk-backed ext4, where `fsync` reaches the storage device, grouping
checkpoints by page cuts median replay time by 98.7% (75.8x faster, from
491.8 to 37,276.5 records/s) because the old path waited for two device
flushes per record while the new one waits for two per 256-record page. The
tmpfs row isolates the CPU and system-call cost of the cursor files without
device flush latency.

The two `twi` binaries were also compared end to end on tmpfs over a
20,000-message store: `twi consume -t alpha --offset beginning
--allow-partial` piped into `cat`, alternating binaries, six runs each,
median wall time. The seeded capture's heartbeat had gone stale by then, so
`--allow-partial` let the replay run past the coverage warning.

| Run (tmpfs, 20,000 records) | Before | After |
| --- | ---: | ---: |
| With `--cursor-file` | 1,345 ms, 14.9k records/s | 382 ms, 52.4k records/s (3.5x) |
| Without `--cursor-file` (unchanged path) | 493 ms | 494 ms |

Counted with `strace -f -c`, the same 20,000-record replay made 40,160
fsyncs, 20,080 renames and 40,085 writes before, and 160 fsyncs, 80 renames
and 163 writes after: one cursor file per page and one at the snapshot end.
Even on tmpfs a cursor-file replay is now faster than one without a cursor
file, which still writes each record to stdout on its own.

# Schema 8 moderation columns

Schema 8 copies `author.id`, `author.login` and `reply.parent_id` from each
event payload into the `author_id`, `author_login` and `reply_parent_id`
columns, and adds the partial indexes `event_author_id`, `event_author_login`
and `event_reply_parent` (each skips empty values) plus `event_deleted_notice`
over deleted user notices. The writer fills the columns on insert. The upgrade
also blanks the reply preview of rows that schema 7 marked deleted without
blanking it, which every moderation used to sweep.

The upgrade runs once, automatically, in the first writer open, and is
one-way: older releases refuse the store with `unsupported newer history
schema 8`. It rewrites every events row in one transaction (in 10,000-row seq
ranges, measured at the same speed as one table-wide UPDATE), so it needs
temporary disk space up to about the store's size. Measured on the loaded host
above, from a stored v7 fixture plus generated rows:

| Store | Upgrade |
| --- | ---: |
| 200,000 rows, 137 MB | 4.1 s |
| 1,000,000 rows, 685 MB | 12.9 s |

A 1,000,000-row upgrade first failed with `context deadline exceeded`: open
bounded migrations by its 10-second startup timeout, so a large store would
roll back and fail again on every open. Migrations now run under the caller's
context only (`twi history upgrade` stays cancellable), and the startup timeout
restarts for the steps after them.

The writer opens of `twi record` and `twi chat --record-history`, which run
the upgrade automatically, take the command's context as well, as do the
read-only opens of `consume --history`, `chat --history` and `twi history`.
SIGINT or SIGTERM now stops an upgrade under way: the schema version it was
applying rolls back, and the next writer open continues from the last
committed one. Before, those opens ignored cancellation, so a 1,000,000-row
upgrade outlasted Docker's 10-second stop grace period and ended in SIGKILL.

## Budget tests

Each test has its final assertion and skips until the named task deletes its
`t.Skip` line. Tests that seed 50k rows skip under `go test -short`;
`TestReplyIngestDoesNotScaleWithStoreSize` and `TestModerationCostIsIndexed`
also skip under `-race`, because the instrumented pure-Go SQLite driver makes
the seeding several times slower. The last
column is what each test reported when run unskipped at T-010 on the loaded
host above.

Since T-174, `TestReplyIngestDoesNotScaleWithStoreSize` and
`TestModerationCostIsIndexed` gate on pages read, not wall time. They count
SQLite page fetches (`sqlite3_db_status` cache hits plus misses) on the writer
connection, so host load cannot fail them. Their wall-clock budgets run only
with `TWI_PERF_BUDGETS=1`, which the non-blocking `perf-evidence` CI job sets;
without it they run in parallel. `TestTailReadDoesNotScaleWithStoreSize`
(2026-12-18) counts the pages a `--last 10` tail of one channel reads, tail
selection and pages, and always runs in parallel; it skips under `-short` and
`-race` like the other two. Before 2026-12-18 the first page of a tail
walked the channel's `event_channel_seq` entries from sequence 0 up to the
tail. It now starts at the earliest of the selected channels' first tail
messages, so a single-channel tail seeks straight to its start. A tail of
several channels where one quiet channel's tail starts early still walks
every channel from that point; reading each channel from its own start, for
example with a `UNION ALL` per channel, would remove that and is left for a
later change. Measured on the loaded host above, the tail test on an idle
one:

| Test | Healthy | Regression it catches |
| --- | ---: | ---: |
| `TestReplyIngestDoesNotScaleWithStoreSize` | 4,908 pages at 5k, 5,952 at 50k (ratio 1.21) | per-reply lookups without `event_message_identity`: ratio 9.31 |
| `TestModerationCostIsIndexed` | 481 pages at 5k, 503 at 50k (ratio 1.05) | `event_author_id` dropped: ratio 8.00 |
| `TestTailReadDoesNotScaleWithStoreSize` | 41 pages at 5k, 44 at 50k (ratio 1.07) | tail pages read from sequence 0: 61 at 5k, 263 at 50k (ratio 4.31) |

Dropping `event_deleted_notice` makes each reply batch walk the channel once,
which reads ratio 2.16 and just fails the 2x limit;
`TestModerationStatementsUseIndexes` pins that plan directly.

| Test | Contract | Enabled by | Measured at T-010 (unskipped) |
| --- | --- | --- | --- |
| `TestMessageIDLookupsUseIdentityIndex` | Every `message_id` lookup on `events` plans through `event_message_identity`, and the checked SQL still appears in the package | runs now (deletion tombstones); T-014 (reply parent, boundary, deletion redaction) | tombstone lookup passes; the other three plan as `event_channel_received` channel scans |
| `TestReplyIngestDoesNotScaleWithStoreSize` | 100-reply batch at 50k rows reads < 2x the pages it reads at 5k; with `TWI_PERF_BUDGETS=1`, < 250 ms (fastest of three batches) | T-015; pages since T-174 | 1.86 s at 5k, 35.3 s at 50k (ratio 18.9) |
| `TestModerationIsIdempotentOnWrites` | Repeating a ban rewrites 0 events rows, so no FTS churn | T-015 | 23 rows rewritten |
| `TestModerationCostIsIndexed` | Banning a user with 10 messages and 10 replies to them reads < 2x the pages at 50k rows as at 5k; with `TWI_PERF_BUDGETS=1`, one ban of a 100-row viewer at 50k rows < 50 ms | T-017; pages since T-174 | 1.93 s |
| `TestRecorderSurvivesBurst` | 2,000 records at about 2,000/s into a 50k-row store (10% replies, 1% deletions) without overflow; only with `TWI_PERF_BUDGETS=1` since T-212 | T-098 | queue full at record 200 |

The CI `perf-evidence` job uploads the batch benchmarks with the TUI workload
(see `docs/tui-performance.md`), and runs the two scaling tests and
`TestRecorderSurvivesBurst` with `TWI_PERF_BUDGETS=1`.

## Service-level objectives

Targets for the history writer on the reference machine (PERF-025). They are
the acceptance bar for T-014 to T-017 and T-098, not current behaviour.

| Objective | Target |
| --- | --- |
| Ingest throughput, 10% replies, 100k-row channel | >= 2,000 records/s |
| Moderation transaction p99, 100k-row channel | <= 50 ms |
| Attachment burst | 2,000 records at 2,000/s with no overflow |
