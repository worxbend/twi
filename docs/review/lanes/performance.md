# Lane: performance

## Summary

Verifier pass over the performance reviewer's 30 findings. Read-only on source. Evidence was re-measured at HEAD (b7702a9):

- `GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkTUIWorkload/busy-one$' -benchtime=2s -benchmem -cpuprofile ... ./internal/app`
- A throwaway history probe in a `git archive HEAD` scratch copy, deleted afterwards. It seeded one channel, appended a 100-reply batch, a 100-plain batch, a ban, a repeated ban and a single delete, and ran `EXPLAIN QUERY PLAN` on the append and moderation SQL.

State:

- Measurement exists. docs/tui-performance.md has model and native baselines plus budgets (busy-one budget 40 ms/op, line 63). scripts/profile-tui.py has a `--check` mode. docs/history-performance.md has a slow-consumer gate.
- No optimization from those profiles has landed. CI runs no performance step: .github/workflows has no bench or profile job.

Main problems, by measured impact:

1. **History writer scales with store size (data loss).** This is PERF-001, PERF-002 and the new PERF-031.
   - Probe, same machine, plain messages in one channel:

     | Rows | 100-reply batch | 100-plain batch | Ban | Same ban again | One delete |
     | --- | --- | --- | --- | --- | --- |
     | 5k | 289 ms | 11 ms | 31 ms | 30 ms | 13 ms |
     | 20k | 1.32 s | 11 ms | 133 ms | 127 ms | 50 ms |

   - `EXPLAIN QUERY PLAN` shows a whole-channel scan (`SEARCH events USING INDEX event_channel_received (channel=?)`) for every `message_id=?` lookup on events. The only message-id index, `event_message_identity`, is partial (`WHERE message_id<>''`), and SQLite cannot prove that `message_id=?` implies `message_id<>''`. Adding `AND message_id<>''` switches the plan to `SEARCH events USING [COVERING] INDEX event_message_identity`.
   - The interactive Attachment queue holds 100 records, and overflow ends capture for good (attachment.go:53, 77-83). A busy channel with a growing store therefore stops recording.
2. **TUI ingestion is O(backlog) per message.**
   - busy-one at HEAD: 24.7 ms/op, 13.2 MB/op, 48,176 allocs/op. clampScroll cum 53.9% CPU. visibleChatRowBlocks cum 59.1% CPU and 77% of all allocated bytes (1.29 GB flat in 2 s).
   - clampScroll is a no-op whenever scrollOffset==0, yet it pays a full backlog rebuild. Bubble Tea v2.1.0 calls View after every Update (tea.go:899-907), and the idle 10 fps frame clock also forces a full rebuild in each View. PERF-003, PERF-004, PERF-005.
3. **The row cache is invalidated every minute.** `AuthorMeta.Now` is truncated to the minute and is part of the cache key (shell.go:2632, chat_row_cache.go:80). The map is also cleared wholesale at 8192 entries. PERF-006.
4. **Repeated per-frame chrome and style work.** PERF-007 to PERF-012.
5. **Visual striping depends on head position.** Trimming the head of the backlog flips group backgrounds. PERF-013.

Corrections to the reviewer:

- **LiveChatClient is dead in production.** NewLiveChatClient and NewRestartableLiveChatClient are called only from tests. Production builds ServiceIRCClient (cli/dependencies.go:53) and ServiceChatSource (cli/cli.go:1369). App-shell lane SHELL-003 already tracks this.
  - PERF-014, PERF-020 and PERF-027 targeted the dead bridge and are rejected.
  - PERF-019 is narrowed to the live shell helpers.
- **Several findings duplicate other lanes:**
  - PERF-026 duplicates SHELL-002/SHELL-010.
  - PERF-028 duplicates DATA-001/002/003/006.
  - PERF-021 duplicates NET-011. Measured here: `unsafe.Sizeof(twitch.Event{})` = 1600 B, ChatMessage = 416 B.
  - PERF-030 duplicates NET-012.
  - PERF-014 duplicates DATA-016 on the production path (service_chat.go).
- **Overlaps kept here because this lane owns the measured fix:**
  - PERF-002 supersedes DATA-034.
  - PERF-003 merges with SHELL-014. SHELL-014's `if scrollOffset == 0 { return }` quick win is now PERF-003 step 1.
- **Severities lowered after measurement:**
  - PERF-016: a plain 100-record flush is about 11 ms, so fsync dominates, not SQL compiles.
  - PERF-018: it costs anything only while a filter is active.
  - PERF-010 and PERF-023: microseconds per frame or per message.

Initial-review status:

- **A20** (measure render hotspots): measurement done; optimization open (PERF-003..013, PERF-025).
- **A9** (bounded sends and scrollback): done. maxPendingComposerSends=100 (composer_send.go:13). Nonpositive scrollback falls back to config.DefaultScrollbackLimit (channel_state.go:62, 277-279).
- **A4** (separate UI drop policy from capture): partly done. Capture runs before the UI queue in ServiceChatSource.handle. But recorder control writes (Ready/Loss/Lost) and the blocking moderation send (service_chat.go:314) still couple capture to store and UI speed. Tracked as DATA-016 and SHELL-007, and made worse by PERF-001/002.
- **A10** (shell.go split): open, tracked by SHELL-002. PERF-003 depends on its chat-projection step.

Re-measured regression, needs-check: busy-one is 24.7 ms/op today vs 14.80 ms in docs/tui-performance.md:29. It is within the 40 ms budget. Rerun `scripts/profile-tui.py --check` on the reference machine to tell regression from machine noise.

Not reviewed in depth: eventsub decode path, helix, the history read and query path, the cli produce path.

## Findings

### PERF-001 — History append scans the whole channel for every reply (ingest cost grows with store size)

- Severity: critical
- Category: performance
- Effort: M
- Locations: internal/history/store.go:403-424, internal/history/store.go:404, internal/history/store.go:410, internal/history/store.go:416, internal/history/store.go:398, internal/history/redaction_migration.go:13, internal/history/attachment.go:53, internal/history/attachment.go:73-85, internal/history/attachment.go:188-205
- Evidence:
  - appendRecord runs up to three lookups for every record with `r.Reply != nil`. Each of them scans the channel today.
    - store.go:404 is a UNION over tombstones and `events WHERE channel=? AND message_id=? AND deleted=1`. Its plan has `RIGHT SEARCH events USING INDEX event_channel_received (channel=?)`, which is a channel scan (see PERF-031).
    - store.go:410 is `moderation_boundaries ... NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=?)`. Its scalar subquery is also a channel scan, but it runs only when the channel has boundary rows.
    - store.go:416 is `SELECT count(*) FROM events e WHERE channel=? AND kind='user_notice' AND deleted=1 AND legacyNoticeIdentity`. Its plan is `SEARCH e USING INDEX event_channel_received (channel=?)`, so it walks every event in the channel and runs `json_extract(e.payload,'$.reason')` per row (redaction_migration.go:13). It runs whenever the parent is neither tombstoned nor covered by a boundary, which is the common case.
  - Measured in this pass: one 100-reply AppendBatch takes 289 ms at 5k rows and 1.32 s at 20k rows. A 100-plain batch takes 11 ms at both sizes. The reviewer measured 3.06 s at 50k rows and 257 rec/s total ingest with 10% replies, vs 9,591 rec/s in docs/history-performance.md.
  - Attachment.run flushes synchronously inside its select loop (attachment.go:192-198). The queue capacity is 100 (attachment.go:53). On a full queue Submit sets `closed=true`, sends ErrAttachmentOverflow and cancels the run context (attachment.go:77-83).
- Problem: Per-reply cost is O(rows in channel), so total ingest is quadratic in store size. The default policy keeps 7 days and 1 GiB (store.go:183,240), so a busy channel reaches 100k+ rows. At that size one flush outlasts the time 100 messages take to arrive. The queue then overflows and interactive capture ends permanently. This is silent history loss in exactly the busy channels where history matters.
- Recommendation:
  1. Pin first: add internal/history/ingest_scaling_test.go with `TestReplyIngestDoesNotScaleWithStoreSize`.
     - Seed 5k and then 50k message rows in one channel with AppendBatch (100 per batch, 500 authors).
     - At each size, time one AppendBatch of 100 replies whose parents exist.
     - Assert `t50k/t5k < 3`, and an absolute 100-reply batch under 250 ms at 50k (a generous CI budget).
     - Mark it `if testing.Short() { t.Skip() }` so `go test -short` stays fast.
  2. Apply PERF-031 first. It makes :404 and :410 index lookups with no schema change.
  3. Add schema 8 (coordinate placement with DATA-003, which reorganizes migrations). Create one partial index: `CREATE INDEX event_deleted_notice ON events(channel,event_at) WHERE kind='user_notice' AND deleted=1;`. The queries at :398 and :416 contain exactly the terms `kind='user_notice' AND deleted=1`, so SQLite can use it. Each lookup becomes O(deleted notices in the channel) instead of O(channel). Bump the `version > 7` guard at store.go:153 to 8.
  4. Cache the :416 result per channel for the duration of one AppendBatch. It depends only on channel and on rows deleted earlier in the same transaction, so invalidate the cache entry inside moderate() for that channel. Pass a small `batchFacts map[string]*channelFacts` from AppendBatch into appendRecord.
  5. Verify with `EXPLAIN QUERY PLAN` (add a test helper `explainPlan(t, db, sql, args...)` in a _test.go file that asserts the plan does not contain `event_channel_received` for these statements). Also re-run `go test -race ./internal/history` and TestSlowConsumerWorkload.
  6. Add a reply-heavy row (10% replies, 50k rows) to docs/history-performance.md with before and after numbers.
- Target: internal/history/store.go (append path; after DATA-006, internal/history/append.go), the schema 8 migration
- Depends on: PERF-031
- Skills: performance-optimization, performance-engineering, code-review-and-quality
- Initial-review ref: PLAN.md §8 Durable history (resource ownership and failure policy); docs/history-performance.md

### PERF-031 — message_id lookups never use the partial unique index event_message_identity (new)

- Severity: high
- Category: performance
- Effort: S
- Locations: internal/history/store.go:226, internal/history/store.go:404, internal/history/store.go:410, internal/history/store.go:478, internal/history/redaction_migration.go:27-28
- Evidence:
  - The only events index with message_id is `CREATE UNIQUE INDEX event_message_identity ON events(channel,message_id,kind) WHERE message_id<>''` (store.go:226).
  - SQLite uses a partial index only when the query's WHERE implies the index WHERE. `message_id=?` does not imply `message_id<>''`.
  - Probe, `EXPLAIN QUERY PLAN` at HEAD:
    - `... events WHERE channel='alpha' AND message_id='x' AND deleted=1` gives `SEARCH events USING INDEX event_channel_received (channel=?)`.
    - The moderate() delete predicate `channel=? AND kind IN ('message','user_notice') AND message_id=?` gives the same channel scan.
  - With `AND message_id<>''` appended, the plans become `SEARCH events USING INDEX event_message_identity (channel=? AND message_id=?)`, and for the UPDATE `SEARCH events USING COVERING INDEX event_message_identity (channel=? AND message_id=? AND kind=?)`.
  - Measured effect of the scan: a single `message_deleted` takes 13 ms at 5k rows and 50 ms at 20k rows (reviewer: 122 ms at 50k).
- Problem: Every reply append and every single-message deletion walks the whole channel, even though a unique index on exactly those columns exists. This is the cheapest high-impact fix in the history writer.
- Recommendation:
  1. Pin first: add `TestMessageIDLookupsUseIdentityIndex` in internal/history/query_plan_test.go. Run `EXPLAIN QUERY PLAN` for the three statements below and assert each plan contains `event_message_identity`.
  2. store.go:404: change the events half of the UNION to `SELECT message_id FROM events WHERE channel=? AND message_id=? AND message_id<>'' AND deleted=1`.
  3. store.go:410: change it to `NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=? AND message_id<>'')`.
  4. Preserve behavior for an empty parent id. Today `r.Reply.ParentID==""` matches rows whose message_id is ''. Before running steps 2-3, branch in Go: `if r.Reply.ParentID == "" { /* keep the existing statements verbatim */ }`. Pin it with `TestReplyWithEmptyParentKeepsLegacyRedaction`: insert a deleted row with message_id '', then a reply with ParentID '', and expect Reply.Text == "". If the test shows the empty-parent case is unreachable from output.FromEvent, delete the branch and document why.
  5. store.go:478: the delete predicate already rejects an empty TargetMessageID at :475. Append `AND message_id<>''` to the predicate: `predicate += " AND message_id=? AND message_id<>''"`.
  6. redaction_migration.go:27-28 runs only in the one-time schema 7 migration. Leave it alone unless the migration is touched.
  7. Verify: `go test -race ./internal/history`, then re-run the PERF-001 scaling test.
- Target: internal/history/store.go
- Depends on: none
- Skills: performance-optimization, code-review-and-quality
- Initial-review ref: new

### PERF-002 — Each moderation event runs JSON-predicate scans and rewrites already-redacted rows and their FTS entries

- Severity: high
- Category: performance
- Effort: M
- Locations: internal/history/store.go:471-511, internal/history/store.go:484, internal/history/store.go:490, internal/history/store.go:502, internal/history/store.go:505, internal/history/store.go:509, internal/history/search.go:32, internal/history/store.go:142
- Evidence:
  - User moderation matches with `json_extract(payload,'$.author.id')=?` or `'$.author.login'` (store.go:484,490). The plan is `SEARCH events USING INDEX event_channel_received (channel=?)`, a channel scan that parses JSON per row.
  - The tombstone INSERT at :502 and the redaction UPDATE at :505 reuse that predicate. The UPDATE has no `AND deleted=0`, so a repeated ban rewrites every already-redacted row.
  - The reply UPDATE at :509 runs on every moderation record. It rewrites `$.reply.text` for every reply row in the channel with deleted=1 or a tombstoned parent, including rows whose reply.text is already ''. Its plan is a channel scan with a list subquery over tombstones.
  - Each payload rewrite fires `event_search_update` (search.go:32), which runs a DELETE plus an INSERT on the FTS table.
  - Measured: a ban takes 31 ms at 5k rows and 133 ms at 20k rows, and an identical second ban still takes 127 ms, which confirms the rewrites (reviewer: 300 ms at 50k).
  - The writer has a single connection (store.go:142), so the transaction blocks Ready/Loss/AddGap callers too (see DATA-016).
- Problem: Moderation cost is O(channel rows) with JSON parsing, and write amplification grows with every moderation event. Ban waves during raids are common. Each one holds the only writer connection and pushes the Attachment toward overflow (PERF-015).
- Recommendation:
  1. Pin first, in internal/history/moderation_perf_test.go:
     - `TestModerationIsIdempotentOnWrites`: apply the same ban twice and assert `SELECT total_changes()` grows by 0 events rows on the second application. Read total_changes through the same connection inside a test-only hook, or compare `SELECT count(*) FROM event_search` plus a payload checksum.
     - `TestModerationCostIsIndexed`: at 50k rows a ban must take under 50 ms (skip in -short).
  2. Cheap step, no schema change: add `AND deleted=0` to the UPDATE at :505. Add `AND json_extract(payload,'$.reply.text')<>''` to the UPDATE at :509. Those rows already satisfy the target state, so the change preserves behavior and removes the rewrite and FTS churn.
  3. Schema 8, together with PERF-001:
     - Add `author_id TEXT NOT NULL DEFAULT ''`, `author_login TEXT NOT NULL DEFAULT ''` and `reply_parent_id TEXT NOT NULL DEFAULT ''` columns.
     - Populate them in the INSERT at store.go:441 from r.Author.ID, r.Author.Login and r.Reply.ParentID.
     - Backfill them in the migration with json_extract.
     - Add the partial indexes `(channel,author_id) WHERE author_id<>''`, `(channel,author_login) WHERE author_login<>''` and `(channel,reply_parent_id) WHERE reply_parent_id<>''`.
  4. Rewrite the predicates at :484 and :490 to `author_id=? AND author_id<>''` and `author_login=? AND author_login<>''`. The explicit `<>''` term lets the partial index apply (see PERF-031).
  5. Replace the blanket reply UPDATE at :509 with targeted statements:
     - (a) For message deletion, `... WHERE channel=? AND reply_parent_id=? AND reply_parent_id<>'' AND json_extract(payload,'$.reply.text')<>''` with TargetMessageID.
     - (b) For user moderation, `... WHERE channel=? AND reply_parent_id IN (SELECT message_id FROM events WHERE channel=? AND <user predicate> AND message_id<>'') AND json_extract(payload,'$.reply.text')<>''`.
     - (c) For rows deleted by this call that carry a reply, the :505 json_set already blanks `$.reply.text` when you extend :505's json_set with `'$.reply.text',''` guarded by `CASE WHEN json_type(payload,'$.reply')='object'`. Keep null replies null, as the comment at :508 requires.
  6. Run the existing moderation tests in store_test.go and redaction_migration_test.go plus the new pins. Note in docs/history-performance.md that this supersedes DATA-034.
- Target: internal/history/store.go (after DATA-006: internal/history/moderation.go), the schema 8 migration
- Depends on: PERF-031
- Skills: performance-optimization, code-review-and-quality
- Initial-review ref: PLAN.md §8 Moderation, retention, and data lifecycle; supersedes DATA-034

### PERF-003 — Every chat message rebuilds the whole backlog projection inside Update (clampScroll -> visibleChatRowBlocks)

- Severity: high
- Category: performance
- Effort: L (step 1 is S)
- Locations: internal/app/shell.go:651, internal/app/shell.go:662, internal/app/shell.go:773, internal/app/shell.go:2066-2085, internal/app/shell.go:1488-1498, internal/app/shell.go:1515-1561, internal/app/shell.go:2404-2423, internal/app/shell.go:2425-2442, internal/app/shell.go:1047-1071, internal/app/mouse.go:136-160
- Evidence:
  - updateChatStream calls m.clampScroll() after each chat message (shell.go:651,662). So do the reveal tick (:773) and about 27 other call sites across 8 files (30 calls total).
  - clampScroll calls maxScrollOffset, then chatRowCount, then visibleChatRowBlocks (2066-2085, 1488-1498, 1515). visibleChatRowBlocks walks every retained message: filter match, assignChatAuthorGroups, authorMeta plus roster lookup, row-cache lookup, and a ChatMessage copy per block (PERF-005).
  - clampScroll can only change a positive scrollOffset. With offset 0 the clamp to [0, maxScroll] is a no-op because maxScroll >= 0, but the rebuild still runs.
  - When the view is scrolled, appendStaticMessage and completeReveals call chatRowCount twice more per message (2414/2420, 2432/2440).
  - View rebuilds again in visibleChatRows (1058). The 10 fps frame clock (animation.DefaultFrameInterval=100ms) makes View rebuild the full projection 10 times a second even when idle.
  - Measured at HEAD (busy-one, GOMAXPROCS=2, 2 s): clampScroll cum 53.9% CPU, visibleChatRowBlocks cum 59.1% CPU and 1.29 GB flat (77% of allocated bytes), 24.7 ms/op.
- Problem: Per-message cost grows with backlog, so throughput falls as scrollback fills. Most of the work computes a value (the total row count) that is not even needed when scrollOffset==0, which is the normal live-tail state. This overlaps SHELL-014. Implement once, here.
- Recommendation:
  1. Quick win (S), behavior-preserving. Add `if active.scrollOffset <= 0 { active.scrollOffset = 0; return }` right after `active := m.activeChannelState()` in clampScroll (shell.go:2066). Pin with `go test ./internal/app -run 'Scroll|Golden'`. Measure before and after with `GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkTUIWorkload' -benchmem -count 5 ./internal/app | tee perf.txt`, then benchstat. busy-one should lose about half its CPU.
  2. In completeReveals, compute beforeRows once before the loop and afterRows once after it, and apply the total delta (from SHELL-014 step 3).
  3. Pin for the structural fix: `TestIngestAllocsIndependentOfBacklog` in internal/app/chat_viewport_test.go. Use testing.AllocsPerRun around one chatClientMessageMsg Update plus one View, with scrollOffset>0, at backlog 200 and at backlog 2000. Assert `allocs(2000)/allocs(200) < 1.5`. It fails today.
  4. Introduce `chatViewport` in internal/app/chat_viewport.go, held per channelState behind a pointer (shellModel is copied by value, as rowCache already is).
     - Fields: `blocks []chatRowBlock`, `totalRows int`, `key viewportKey{width int; params chatRenderParams; filters messageFilterSet; metaBucket time.Time}`, `dirty bool`.
     - Methods: `Append(msg *twitch.ChatMessage)`, `TrimHead(n int)`, `MarkChanged(ids ...string)`, `Invalidate()`, `TotalRows() int`, `Window(start, count int) []chatRowBlock`.
  5. Notify the viewport from the mutators instead of letting the next View rediscover changes: channelState.trimScrollback (channel_state.go:276), appendStaticMessage (shell.go:2425), markMessageDeleted, removeLocalEcho, and applyModeration chat-cleared. Width, filter, display-toggle and theme changes call Invalidate.
  6. Make chatRowCount return viewport.TotalRows() (rebuild only when dirty). visibleChatRows uses Window.
  7. Keep visibleChatRowBlocks as the reference implementation in a test (`TestViewportMatchesFullRebuild`, a randomized sequence of append, trim, delete, filter toggle and resize) until it is deleted.
  8. Later, when SHELL-009/SHELL-010 extract the channel timeline into a UI-free package, the viewport subscribes to timeline events. That is the DDD end state: domain timeline, UI read model.
- Target: internal/app/shell.go (step 1), internal/app/chat_viewport.go (steps 3-7)
- Depends on: none for steps 1-2; SHELL-002 (chat projection extraction) and SHELL-009 for steps 4-8
- Skills: performance-optimization, refactoring-guru, code-review-and-quality
- Initial-review ref: PLAN.md §10 A20, A10; docs/tui-performance.md "Profiles and regression budgets"; merges with SHELL-014

### PERF-004 — One Bubble Tea command, one Update and one full View per chat message; the message stream is never batched

- Severity: high
- Category: performance
- Effort: M
- Locations: internal/app/shell.go:2112-2133, internal/app/shell.go:655-665, /home/worxbend/.go-workspace/pkg/mod/charm.land/bubbletea/v2@v2.1.0/tea.go:899-907, internal/app/service_chat.go:325-331
- Evidence:
  - receiveCommand reads exactly one value per Cmd (shell.go:2112-2122). The chatClientMessageMsg handler re-arms with nextClientMessageCommand (shell.go:663).
  - Bubble Tea v2.1.0's event loop runs `model, cmd = model.Update(msg)` and then `p.render(model)`, which calls `model.View()` (tea.go:899-907, 913-916).
  - ServiceChatSource drops the newest message when its 128-slot channel is full (service_chat.go:325-331, `c.dropped.Add(1)`).
  - docs/tui-performance.md native table: busy-many does 100 views/s for 100 msgs/s offered, at 70.1% of one core.
- Problem: Each message costs a goroutine for the Cmd, an O(backlog) Update (PERF-003) and a full-screen View, while the renderer coalesces frames anyway. During a raid the UI channel fills and messages are dropped from display.
- Recommendation:
  1. Pin first: a model test that delivers 64 messages as one `chatClientMessageBatchMsg` and asserts the resulting channel state equals 64 sequential single-message Updates. Compare messages, unread counts, scrollOffset, activity log and reveal queue length.
  2. Add `type chatClientMessageBatchMsg struct{ messages []twitch.ChatMessage; ok bool }` and `func receiveBatch[T any](ch <-chan T, max int, wrap func([]T, bool) tea.Msg) tea.Cmd`. The Cmd blocks for the first value, then drains with `select { case v, ok := <-ch: ...; default: }` up to max=64.
  3. In updateChatStream, ingest every message in the batch, then call clampScroll and withAsyncAssetCommands once and re-arm once. Keep chatClientMessageMsg for the mock source and the tests.
  4. Benchmark: add `BenchmarkTUIWorkload/busy-many-batched` in internal/app/workload_bench_test.go that delivers each frame's arrivals as one batch. Record frames/s, ns/op and allocs/op in docs/tui-performance.md.
  5. Re-run `scripts/profile-tui.py --check`. The busy-many-slow-terminal overflow fraction should fall.
- Target: internal/app/shell.go now (after SHELL-002: internal/app/chat_stream_cmds.go)
- Depends on: PERF-003 step 1 (to measure the gain separately)
- Skills: performance-engineering, performance-optimization
- Initial-review ref: docs/tui-performance.md native event-loop baseline; PLAN.md §10 A4

### PERF-006 — Row cache invalidates every entry each minute (Now is part of the key) and is cleared wholesale at 8192 global entries

- Severity: high
- Category: performance
- Effort: M
- Locations: internal/app/shell.go:2627-2661, internal/app/shell.go:2632, internal/app/chat_row_cache.go:24-27, internal/app/chat_row_cache.go:62-93, internal/render/message.go:49-54, internal/render/message.go:225-245, internal/render/message.go:386, internal/render/message.go:813-832, internal/app/channel_state.go:276-293
- Evidence:
  - authorMeta sets `now := m.metricsNow().Truncate(time.Minute)` for every message (shell.go:2632). chatRowCache.rows requires `entry.meta == meta` (chat_row_cache.go:80), so the first rebuild after each minute boundary misses for every message.
  - Only two renderer outputs depend on Now:
    - the timestamp, relative only when younger than relativeTimestampWindow=5m (message.go:813-832, used at :386);
    - the "follows"/"seen" durations (message.go:236,240), which change at humanizeDuration granularity (minutes under 1h, hours under 24h, and so on).
  - The cache is one map for all channels (shell.go:107,514). It is replaced by an empty map once it reaches 8192 entries (chat_row_cache.go:84-86). The default scrollback plus a 128 margin across a few channels exceeds that.
  - trimScrollback deletes localEchoes for dropped messages but never prunes cache entries (channel_state.go:283-285).
  - Reviewer's cold measurement: about 130 µs per message (BenchmarkMaxScrollOffset/messages=5000 cold iteration 650 ms, 843k allocs). A minute boundary on a 2000-message channel therefore stalls the UI goroutine for roughly 260 ms. That figure is extrapolated, not measured end to end.
  - Minor related defect: before the first frame tick metricsNow() is zero, so the key carries Now=zero while render falls back to the wall clock (message.go:50-51). Rows cached in that window freeze their relative timestamps until the first tick.
- Problem: There is a periodic full re-render of the active backlog on the UI goroutine, plus wholesale cache drops after channel switching. Both produce visible hitches, and IRC events queue up behind them.
- Recommendation:
  1. Pin first: `TestMinuteBoundaryDoesNotRerenderOldMessages` in internal/app/chat_row_cache_test.go.
     - Add a test-only miss counter (`misses int` on chatRowCache, incremented on renderRows calls).
     - Seed 500 messages older than 1h from authors with no roster entry, call View, advance the injected clock by 61 s, call View again.
     - Assert misses == 0 on the second View.
  2. Key the cache on the rendered time-dependent text, not on Now. Add `func TimeDependentKey(msg twitch.ChatMessage, meta AuthorMeta) string` in internal/render/message.go next to timestampText. It returns `timestampText(msg.Timestamp, meta.now())` concatenated with the joined meta duration strings that authorMetaFragments would render. Store that string in chatRowCacheEntry (replace `meta render.AuthorMeta` with `meta authorMetaKey{Role string; SubscribedMonths int; FollowKnown bool; timeText string}`). Rows whose visible text does not change then hit across minute boundaries. This is exactly correct by construction, with no new window logic.
  3. Move the cache into channelState (`rowCache *chatRowCache` per channel, created in channelState construction). Delete entries for dropped IDs inside trimScrollback's existing loop, and clear on moderation chat-cleared. Remove chatRowCacheLimit (per-channel size is bounded by scrollback).
  4. Use a non-zero Now for the key before the first frame tick (fall back to the injected animation clock).
  5. Add `BenchmarkMinuteBoundaryFrame` (busy-one, clock crosses a minute every iteration). Budget: at most 2x a normal busy-one frame. Record it in docs/tui-performance.md.
- Target: internal/app/chat_row_cache.go, internal/app/channel_state.go, internal/render/message.go
- Depends on: none (coordinate with SHELL-009's channelState split)
- Skills: performance-optimization, code-review-and-quality
- Initial-review ref: docs/tui-performance.md; PLAN.md §10 A20

### PERF-005 — visibleChatRowBlocks copies every 416-byte ChatMessage into a fresh slice on each call

- Severity: medium
- Category: performance
- Effort: S
- Locations: internal/app/shell.go:368-383, internal/app/shell.go:1515-1561, internal/app/mouse.go:136-160, internal/twitch/messages.go:50-89
- Evidence:
  - `blocks := make([]chatRowBlock, 0, len(active.messages)+len(active.activeOrder))` and `blocks = append(blocks, chatRowBlock{message: message})` (shell.go:1519-1524). chatRowBlock embeds `message twitch.ChatMessage` by value (shell.go:369).
  - `unsafe.Sizeof(twitch.ChatMessage{})` = 416 B, measured in this pass. chatRowBlock adds a rows slice header plus flags.
  - busy-one at HEAD: visibleChatRowBlocks 1.29 GB flat of 1.68 GB allocated in 2 s; 13.2 MB/op.
- Problem: Allocation volume is backlog x calls per frame, which drives GC work. The block only needs a reference to the message for the duration of one call.
- Recommendation:
  1. Change `chatRowBlock.message` to `*twitch.ChatMessage`. Point it at `&active.messages[i]`. For animating entries, take the address of a local copy (`message := active.activeMessages[id]; blocks = append(..., chatRowBlock{message: &message})`). Blocks never outlive one Update or View call, and channelState.messages is not mutated while blocks are alive (single goroutine).
  2. Update the readers: assignChatAuthorGroups/chatGroupIdentityOf, styleChatRowWindow, messageRowString, messageGroupBackground, messageRailColor, messageAuthorColor, messageGroupSeparatorString, and mouse.go messageAtVisibleChatRow (return `*block.message`).
  3. Optional: reuse the blocks backing array through a scratch slice on the shared *chatRowCache (reset `[:0]` per call). This is safe for the same single-goroutine reason documented at chat_row_cache.go:43-46.
  4. Verify: `go test ./internal/app` (goldens unchanged) and BenchmarkTUIWorkload/busy-one -benchmem. B/op should fall by most of the 13 MB. Record the number.
- Target: internal/app/shell.go (later internal/app/chat_viewport.go)
- Depends on: none (superseded in part by PERF-003 steps 4-7, but independently shippable)
- Skills: performance-optimization, code-review-and-quality
- Initial-review ref: docs/tui-performance.md (allocation share of visibleChatRowBlocks)

### PERF-007 — Animation-off and completed-reveal paths render each message twice and build a discarded reveal sequence

- Severity: medium
- Category: performance
- Effort: S
- Locations: internal/app/shell.go:2298-2334, internal/app/shell.go:2322, internal/app/shell.go:2404-2423, internal/animation/reveal.go:115-127, internal/animation/reveal.go:241-250, internal/animation/reveal.go:327-334, internal/animation/reveal.go:87
- Evidence:
  - enqueueMessage always runs `state.revealQueue.Enqueue(revealID, render.Rows(message, options))` (shell.go:2322).
  - In ModeOff, newSequence still runs cloneRows and Units, which splits every fragment into per-grapheme RevealUnits (reveal.go:115-127). Enqueue then calls completedReveal, which calls Frame() and clones the rows again (reveal.go:243-249, 327-334).
  - appendStaticMessage discards those rows, and the row cache renders the message a second time on the next rebuild.
  - completeReveals also ignores `reveal.Rows` (shell.go:2404-2423).
  - busy-one at HEAD (animation off): animation.Units 95.9 MB cum and animation.fragmentUnits 46.6 MB of 1.68 GB allocated.
- Problem: Every message pays a wasted render, a grapheme split and two row copies. Completed fast-mode reveals are rendered again by the cache.
- Recommendation:
  1. Pin first: give `TestAnimationOffRendersOnce` a render-call counter (reuse the PERF-006 miss counter plus a counter around the render.Rows call in enqueueMessage, via a package-level `var renderRows = render.Rows` seam used only in shell.go). Animation off plus one arriving message must give exactly 1 render across Update+View.
  2. In enqueueMessage, after the scrollOffset branch: `if m.channels.animationConfig.Mode == animation.ModeOff { m.appendStaticMessage(message, false); return nil }`. Confirm the config field name (`grep -n animationConfig internal/app/channel_state.go`).
  3. Add `func (c *chatRowCache) seed(message twitch.ChatMessage, continuesGroup bool, key authorMetaKey, params chatRenderParams, rows []render.Row)`. Call it from completeReveals with reveal.Rows, but only when the reveal was rendered with the same options as renderOptions plus ContinuesGroup and Meta. messageRenderOptions (shell.go:2589) must produce identical options; add an equality assertion in a test.
  4. In animation.newSequence, skip Units() when `cfg.mode == ModeOff`. Mark the sequence complete with a `complete bool` field that Done() honors.
- Target: internal/app/shell.go (after SHELL-002: internal/app/chat_ingest.go), internal/animation/reveal.go
- Depends on: PERF-006 (for the seed key)
- Skills: performance-optimization, code-simplification
- Initial-review ref: docs/tui-performance.md

### PERF-008 — Reveal frames are rebuilt from scratch on every call; a fixed 20 ms reveal tick runs even in reduced mode; every tick clamps unconditionally

- Severity: medium
- Category: performance
- Effort: M
- Locations: internal/animation/reveal.go:163-180, internal/animation/reveal.go:299-305, internal/animation/reveal.go:22-26, internal/app/shell.go:31, internal/app/shell.go:757-785, internal/app/shell.go:2509-2519, internal/app/shell.go:1526
- Evidence:
  - Sequence.Frame() allocates fresh rows and re-Appends every visible unit (reveal.go:171-178). Row.Append concatenates strings, so building a frame costs O(units) allocations.
  - Queue.Frames() allocates a map of all frames (reveal.go:299-305). It is called inside visibleChatRowBlocks (shell.go:1526), so it runs on every clampScroll and every View.
  - scheduleRevealTick always uses mockRevealDelay=20ms (shell.go:31, 2515). Reduced mode advances only every defaultReducedInterval=80ms (reveal.go:24), so 3 of 4 ticks change nothing.
  - The mockAnimationTickMsg arm calls m.clampScroll() unconditionally (shell.go:773), and Bubble Tea renders afterwards.
- Problem: Up to 50 Update+View cycles per second run while any reveal is pending. Each does O(backlog) work plus O(units) frame rebuilding for every animating message.
- Recommendation:
  1. Cache the frame inside Sequence: keep `frame []render.Row` and `frameUnits int`. On Frame(), append only units[frameUnits:visibleUnits] to the cached rows. Document that callers must treat the result as read-only. ReplaceRows resets the cache.
  2. Replace `Frames() map[string][]render.Row` with `FrameOf(id string) ([]render.Row, bool)`, a linear scan over at most defaultMaxQueued=32 items, so no map is allocated per call. Update visibleChatRowBlocks.
  3. Add `func (q *Queue) TickInterval() time.Duration { return q.cfg.interval }`. Use it in scheduleRevealTick. Rename mockRevealDelay to defaultRevealTick, since it drives live chat (SHELL-016 renames the "mock" names too).
  4. In the mockAnimationTickMsg arm, call clampScroll only when `changed || len(result.Completed) > 0`.
  5. Re-run BenchmarkTUIWorkload/busy-animated and record the delta in docs/tui-performance.md.
- Target: internal/animation/reveal.go, internal/app/shell.go
- Depends on: none
- Skills: performance-optimization
- Initial-review ref: docs/tui-performance.md busy-animated

### PERF-009 — Color math and lipgloss style construction run per visible row (IdentityColor, Mix and SeamlessGradient per row)

- Severity: medium
- Category: performance
- Effort: M
- Locations: internal/app/shell.go:1812-1848, internal/app/shell.go:1860-1914, internal/app/shell.go:1981-2013, internal/theme/palette.go:154, internal/theme/palette.go:198-267, internal/render/message.go:103-117, internal/render/message.go:577, internal/render/message.go:595
- Evidence:
  - messageRowString calls messageGroupBackground and messageRailColor for every row (shell.go:1814,1821). Both call messageAuthorColor, which calls theme.IdentityColor (palette.go:222: hashing, hex parsing, HSL candidates, math.Pow luminance at :317, fmt.Sprintf at :117). Both then run theme.Mix (palette.go:198).
  - Animating rows build `theme.SeamlessGradient(..., 8)` per row (shell.go:1878).
  - There are two lipgloss.NewStyle chains per row (shell.go:1823-1847).
  - render.Options.emoteHighlight/emojiHighlight recompute theme.Mix for every emote or emoji fragment (message.go:103-117, used at :577,:595). This affects only cache misses.
- Problem: Identical derivations repeat per row per frame. They become the main View cost once PERF-003/004 land.
- Recommendation:
  1. Add `identityColors map[string]string` to the shared *chatRowCache, keyed by the trimmed identity and reset when `params.palette` changes. messageAuthorColor reads through it.
  2. Compute `blockStyle{background, rail, author string}` once per block in styleChatRowWindow before iterating rows, and pass it to messageRowString instead of recomputing per row.
  3. Compute the animating rail gradient once per View (it depends only on palette and phase) and pass it in.
  4. In render.Rows, compute emoteHighlight and emojiHighlight once after defaults, in a private `renderContext` struct passed to the fragment builders.
  5. Benchmark with BenchmarkView warm (PERF-025 fix) before and after.
- Target: internal/app/shell.go (after SHELL-002: internal/app/chat_row_style.go), internal/render/message.go
- Depends on: PERF-003 (block-level memo lives on the viewport)
- Skills: performance-optimization, code-simplification
- Initial-review ref: docs/tui-performance.md (Lip Gloss style rendering share)

### PERF-011 — Sidebar styles every channel line and then truncates to pane height; the selected channel can sit off-screen

- Severity: medium
- Category: performance
- Effort: S
- Locations: internal/app/shell.go:1205-1242, internal/app/shell.go:1213-1223, internal/app/shell.go:1230-1232, internal/app/shell.go:1236, internal/app/shell.go:888, internal/app/shell.go:1380-1426, internal/app/mouse.go:221-240
- Evidence:
  - `for index, key := range m.channels.order { ... lines = append(lines, m.sidebarChannelLine(...)) }` styles all channels (shell.go:1213-1223) before `lines = lines[:layout.sidebarContentHeight]` (1230-1232).
  - The title uses `len(m.channels.channelNames())`, which allocates a slice just to count (1236). statusLine does the same (888).
  - There is no windowing, so with more channels than rows the highlighted `panes.sidebarSelected` row is never drawn.
  - Reviewer's quiet-many profile (not re-measured): sidebarView 28.5% of CPU, 3.84 ms/op.
- Problem: With 100 channels about 70% of sidebar styling is discarded every frame, at 10 fps even when idle. It is also a UX defect: keyboard selection moves off-screen.
- Recommendation:
  1. Pin first: a test with 100 channels and sidebarSelected=80 asserting that the rendered sidebar contains the channel80 label. It fails today.
  2. Add `func sidebarWindowStart(total, height, selected int) int`, modeled on chatWindowStart, which keeps selected inside the window. Style only `order[first:first+height]`.
  3. Replace `len(m.channels.channelNames())` with `len(m.channels.order)` at shell.go:888 and :1236. Check first that channelNames does not filter nil states; if it does, count non-nil states without allocating.
  4. Apply the same window offset in mouse.go sidebarRowAtMouse, so hit tests match.
  5. Re-measure quiet-many and record it. Budget: quiet-many <= 3 ms/op.
- Target: internal/app/sidebar.go (move sidebarView and sidebarChannelLine there per SHELL-002)
- Depends on: none
- Skills: performance-optimization, frontend-ui-engineering
- Initial-review ref: docs/tui-performance.md quiet-many

### PERF-012 — Styled terminal strings are never cached; renderFragment builds a lipgloss style for every fragment on every frame

- Severity: medium
- Category: performance
- Effort: M
- Locations: internal/render/fragment.go:152-157, internal/render/fragment.go:187-205, internal/app/shell.go:1786-1803, internal/app/shell.go:1812-1848, internal/app/chat_row_cache.go:29-34
- Evidence:
  - chatRowCache stores []render.Row (fragments), not output strings (chat_row_cache.go:29-34).
  - Every View, terminalRowString measures the row and calls row.TerminalStringWithBackground (fragment.go:152-157). That runs renderFragment, a `lipgloss.NewStyle()...Render()` per fragment (fragment.go:187-205), and then pads with another Render (shell.go:1801).
  - Reviewer's busy-one profile: lipgloss Style.Render 12.75% CPU, ansi.StringWidth 5.2%. docs/tui-performance.md attributes 33% of native CPU to Lip Gloss and 19% to ANSI width.
- Problem: Rows that never change, which is most of the screen, are re-styled and re-measured every frame, including idle frame ticks.
- Recommendation:
  1. Extend chatRowCacheEntry with `styled []string` and `styledKey struct{ background, rail string; gutter, content int; rowCount int }`.
  2. In messageRowString, for non-animating blocks, look up the styled string for (message ID, rowIndex, styledKey) first. On a miss, compute it and store it. Animating blocks bypass the cache.
  3. Cache the cell width per Row: add an unexported `width int` that render.wrap sets, plus a `Width()` fast path. This lets terminalRowString stop re-measuring.
  4. This needs stable parity (PERF-013) and the minute-stable key (PERF-006) so the key does not churn.
  5. Benchmark with BenchmarkView warm. allocs/op should then be dominated by non-chat panes.
- Target: internal/app/chat_row_cache.go, internal/render/fragment.go
- Depends on: PERF-013, PERF-006
- Skills: performance-optimization
- Initial-review ref: docs/tui-performance.md

### PERF-013 — Group stripe parity depends on position from the oldest retained message, so stripes flip when the head is trimmed

- Severity: medium
- Category: correctness
- Effort: S
- Locations: internal/app/shell.go:1584-1606, internal/app/shell.go:1428-1480, internal/app/shell.go:1860-1871, internal/app/channel_state.go:276-293
- Evidence:
  - assignChatAuthorGroups numbers groups from 0 at the oldest visible message (shell.go:1585-1601).
  - styleChatRowWindow passes `block.groupIndex` as `blockIndex` to messageRowString and messageGroupSeparatorString (rows built around lines 1456-1477). messageGroupBackground picks Background or Surface by `blockIndex%2` (shell.go:1862).
  - trimScrollback drops up to 128 messages from the head in one step (channel_state.go:280-292). When an odd number of groups is dropped, every visible group's background flips at once. Filter toggles renumber groups the same way.
- Problem: Visible striping flickers whenever the trim margin fires in busy chat. The position-dependent key also defeats styled-row caching (PERF-012).
- Recommendation:
  1. Pin first: a test asserting that a visible group's background string is identical before and after trimScrollback drops an odd number of older groups.
  2. Assign a stable `groupSeq uint64` at ingestion time on channelState. Increment it when the author identity differs from the previously appended message, using chatGroupIdentityEqual. Store it in a parallel slice or in the timeline entry (SHELL-009), not in twitch.ChatMessage. Trim the parallel slice together with messages.
  3. Use `groupSeq%2` for parity. With a filter active, use the first visible message's groupSeq for each visible group.
  4. Keep assignChatAuthorGroups only for separatorBefore, continuesGroup and groupEnd.
- Target: internal/app/channel_state.go, internal/app/shell.go (later internal/app/chat_viewport.go)
- Depends on: none (pairs with SHELL-009)
- Skills: code-review-and-quality, frontend-ui-engineering
- Initial-review ref: new

### PERF-015 — Attachment queue holds 100 records and flushes synchronously inside its loop; overflow terminates capture

- Severity: medium
- Category: performance
- Effort: M
- Locations: internal/history/attachment.go:53, internal/history/attachment.go:64-86, internal/history/attachment.go:99-120, internal/history/attachment.go:188-205, internal/history/store.go:136
- Evidence:
  - `queue: make(chan automation.Record, 100)` (attachment.go:53).
  - run() calls flush synchronously in the select loop (attachment.go:192-198), so nothing is dequeued while a transaction plus fsync (synchronous(FULL), store.go:136) is in flight.
  - Submit on a full queue sets closed=true, records ErrAttachmentOverflow and cancels (attachment.go:77-83).
  - Measured in this pass: a plain 100-record flush takes 11 ms. With replies or moderation it reaches seconds (PERF-001/002). There is no burst benchmark for Attachment.
- Problem: Any flush that lasts longer than the time 100 messages take to arrive ends recording. A 1,000 msg/s raid leaves 100 ms of headroom.
- Recommendation:
  1. Pin first: add `TestAttachmentSurvivesBurst` in internal/history/attachment_test.go. Submit 2,000 records at about 2,000/s against a store pre-seeded with 50k rows (10% replies, 1% moderation), and assert no ErrAttachmentOverflow. Skip in -short.
  2. Double-buffer. run() keeps draining the queue into `pending` while a dedicated flusher goroutine commits `inflight`, handed off through a 1-slot channel. Keep the 100-record AppendBatch cap. Preserve ordering: Ready, Lost and Gap calls must still observe all earlier records as durable (see DATA-016 for moving those calls onto the run goroutine).
  3. Size the queue from measurement: capacity >= peak rate x p99 flush latency x 2, for example 1,000. Document the figure in docs/tui-performance.md and docs/history-performance.md.
  4. Keep the terminal overflow contract (it is documented). Expose a queue high-water mark in Status for visibility.
- Target: internal/history/attachment.go
- Depends on: PERF-001, PERF-002, PERF-031; coordinate with DATA-004 and DATA-016
- Skills: performance-engineering
- Initial-review ref: docs/history-performance.md "Explicit search and interactive capture"

### PERF-025 — Benchmarks include cold cache fills, CI has no performance gate, and history lacks batch, reply, moderation and burst benchmarks

- Severity: medium
- Category: test
- Effort: M
- Locations: internal/app/render_bench_test.go:47-73, internal/app/workload_bench_test.go:64-120, internal/history/benchmark_test.go:13-69, .github/workflows/ci.yml, scripts/profile-tui.py, docs/tui-performance.md:29, docs/tui-performance.md:62-63
- Evidence:
  - BenchmarkView and BenchmarkMaxScrollOffset build the model and enter `for b.Loop()` with no warm-up (render_bench_test.go:50-55,65-70). b.Loop includes the first, cold iteration. At short benchtimes the 5000-message cases report a cold fill (reviewer: 527 ms and 650 ms with 843k allocs, vs 3.87 ms warm at 1000).
  - busy-one is 24.7 ms/op today vs 14.80 ms documented (docs/tui-performance.md:29). Budget is 40 ms (:63). needs-check: regression or machine.
  - No workflow under .github/workflows runs a bench or profile step (grep for 'bench' and 'profile' is empty).
  - History has only the single-record Append benchmark. There is no AppendBatch, reply-heavy, moderation or attachment-burst coverage, which is why PERF-001 went unnoticed.
- Problem: The regressions in this lane (O(store) replies, O(backlog) ingest) are invisible to CI, and the existing microbenchmarks can mislead.
- Recommendation:
  1. Warm before measuring: call `_ = model.View().Content` (and `model.maxScrollOffset()`) once before the loop in render_bench_test.go.
  2. Add deterministic allocation and render-count tests that run in plain `go test ./...`, in internal/app/perf_budget_test.go:
     - TestIngestAllocsIndependentOfBacklog (PERF-003)
     - TestMinuteBoundaryDoesNotRerenderOldMessages (PERF-006)
     - TestAnimationOffRendersOnce (PERF-007)
     - TestViewAllocBudget: warm View at 120x40 busy-one <= N allocs, with N set from the post-fix baseline times 2
  3. Add the history pins TestReplyIngestDoesNotScaleWithStoreSize (PERF-001), TestMessageIDLookupsUseIdentityIndex (PERF-031), TestModerationCostIsIndexed and TestModerationIsIdempotentOnWrites (PERF-002) and TestAttachmentSurvivesBurst (PERF-015), plus `BenchmarkAppendBatch100` and `BenchmarkAppendBatch100Replies` at 20k rows. Wall-clock assertions skip in -short; the query-plan assertions always run.
  4. CI: add a non-blocking `perf-evidence` job to ci.yml running `go test -run '^$' -bench 'BenchmarkTUIWorkload|BenchmarkAppendBatch100' -benchtime=1s -count=5 ./internal/app ./internal/history`, and upload the output as an artifact. Follow github-actions-advanced: SHA-pinned actions, `permissions: contents: read`. Compare with benchstat against main's artifact. Only the deterministic tests from steps 2-3 block.
  5. Proposed SLOs for docs/tui-performance.md, set at or slightly above the measured post-fix baseline:
     - TUI: busy-one <= 12 ms/op after PERF-003 step 1; minute-boundary frame <= 2x a normal frame; quiet-many <= 3 ms/op.
     - History: >= 2,000 rec/s with 10% replies at 100k rows; moderation transaction p99 <= 50 ms at 100k rows; Attachment survives a 2,000-record burst at 2,000/s.
- Target: internal/app/perf_budget_test.go, internal/app/render_bench_test.go, internal/history/*_perf_test.go, .github/workflows/ci.yml, docs/tui-performance.md, docs/history-performance.md
- Depends on: none (tests land red-first alongside their fixes)
- Skills: performance-engineering, code-review-and-quality
- Initial-review ref: PLAN.md §10 A20, §12 Verification; docs/tui-performance.md

### PERF-010 — theme.For token derivation is recomputed on every tokens()/canvasBackground() call

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/app/components.go:34-36, internal/app/pane.go:22-24, internal/app/pane.go:73-112, internal/theme/tokens.go:84-117, internal/app/shell_view.go:13, internal/app/shell_view.go:81, internal/app/theme_settings.go:43, internal/app/theme_settings.go:71, internal/app/theme_settings.go:109, internal/app/overlay.go:49, internal/app/shell.go:515
- Evidence:
  - tokens() returns theme.For(m.theme) (components.go:35). For runs one Darken, 6 Mix and 5 ContrastCorrectedForeground calls, each with hex parsing and Sprintf (tokens.go:84-117).
  - There are 21 non-definition call sites of tokens()/canvasBackground() in internal/app. renderPane alone calls canvasBackground() up to 6 times per pane (pane.go:73,84,98,105,110,112).
  - m.theme is assigned at 5 places: shell.go:515, theme_settings.go:43,71,109 and overlay.go:49.
- Problem: Pure, palette-only derivations repeat about 20+ times per frame. This costs microseconds, but the fix is trivial and removes a recurring cost from every frame.
- Recommendation:
  1. Add `tokens theme.Tokens` next to `theme theme.Palette` in shellModel, and `func (m *shellModel) setTheme(p theme.Palette) { m.theme = p; m.tokens = theme.For(p) }`.
  2. Replace the 5 assignments with setTheme. In the constructor, call setTheme after the literal.
  3. Make tokens() return m.tokens, and canvasBackground() return m.tokens.Canvas.
  4. Test: after each theme path (apply, preview, cancel, overlay close), assert `m.tokens == theme.For(m.theme)`.
- Target: internal/app/components.go, internal/app/theme_settings.go, internal/app/overlay.go, internal/app/shell.go
- Depends on: none
- Skills: performance-optimization, code-simplification
- Initial-review ref: new

### PERF-016 — Append path runs unprepared SQL per record

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/history/store.go:388, internal/history/store.go:393, internal/history/store.go:398, internal/history/store.go:404, internal/history/store.go:410, internal/history/store.go:416, internal/history/store.go:441, internal/history/store.go:349
- Evidence:
  - Each message runs tx.QueryRowContext for tombstones (:388) and boundaries (:393), then tx.ExecContext INSERT (:441). user_notice and reply records add up to four more statements.
  - There is no PrepareContext anywhere in internal/history.
  - Measured in this pass: a plain 100-record batch commits in about 11 ms (about 110 µs per record including fsync). Statement compilation is therefore a minor share.
- Problem: SQL is re-parsed inside the writer transaction. The cost is small next to fsync and the scans in PERF-001/002.
- Recommendation:
  1. Benchmark first: add BenchmarkAppendBatch100 (PERF-025 step 3).
  2. Only if a profile shows sqlite prepare above 10% of append CPU: add internal/history/statements.go with `type appendStatements struct{ tombstoneCount, boundaryCount, insertEvent *sql.Stmt }`. Prepare it once in open() for writers after migrations, close it in Store.Close, and use `tx.StmtContext(ctx, s.stmts.insertEvent)` in appendRecord.
- Target: internal/history/statements.go
- Depends on: PERF-025 (benchmark), DATA-006 (append split)
- Skills: performance-optimization
- Initial-review ref: new

### PERF-017 — Any moderation record in a batch forces a re-read and JSON unmarshal of every inserted record

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/history/store.go:325-359
- Evidence: `if hasModeration { for i := range results { ... SELECT payload FROM events WHERE seq=? ... json.Unmarshal(payload, &results[i].Record) ... } }` (store.go:342-359). The loop runs for every inserted record, including records later in the batch and records in other channels.
- Problem: A 100-record batch with one CLEARMSG does up to 99 unneeded SELECT+Unmarshal round trips inside the write transaction.
- Recommendation:
  1. Pin: a test asserting that results reflect redaction for an in-batch message followed by its deletion, and do not change for an unrelated channel's record in the same batch.
  2. Record the index of the last moderation record and its channels while looping. Re-read only results with `i < lastModerationIndex` whose channel was moderated. A record inserted after the last moderation already went through appendRecord's tombstone and boundary checks.
- Target: internal/history/store.go (after DATA-006: append.go)
- Depends on: none
- Skills: performance-optimization
- Initial-review ref: new

### PERF-018 — Active message filters re-classify every message on every rebuild, with allocations

- Severity: low
- Category: performance
- Effort: M
- Locations: internal/app/message_filter.go:86-97, internal/app/message_filter.go:114-173, internal/app/message_filter.go:193-211, internal/app/shell.go:1521, internal/app/shell.go:1528, internal/app/shell.go:1648-1653
- Evidence:
  - messageFilterSet.matches returns early when no filter is active (message_filter.go:87-89), so the default path is cheap.
  - With a filter active, each rebuild per message runs the following per retained message:
    - normalizeMentionLogin(mentionLogin), with []rune and ToLower (:115, :157-173);
    - textHasMention, which converts each fragment and the text to []rune (:131-155);
    - messageIsError, which lowercases every RawTags key and value (:194-196) and builds `message.ID + " " + message.Text` (:210).
- Problem: Message traits are immutable after ingest, yet they are recomputed for the whole backlog several times per message while a filter is on.
- Recommendation:
  1. Add `type messageTraits uint8` (mentionsSelf, hasRole, isNotice, isError) and `func classifyMessage(msg twitch.ChatMessage, mentionTarget string) messageTraits`, with mentionTarget normalized once.
  2. Compute the traits when a message enters channelState (applyMessage and appendStaticMessage). Store them in a parallel slice or in the timeline entry from SHELL-009, trimmed with messages.
  3. matches becomes a bit test. Recompute a channel's traits only when mentionLogin changes.
  4. Pin: rewrite message_filter_test.go cases against classifyMessage plus matches, unchanged expectations.
- Target: internal/app/message_filter.go, internal/app/channel_state.go
- Depends on: PERF-003 (or SHELL-009 timeline entry)
- Skills: performance-optimization, refactoring-guru
- Initial-review ref: new

### PERF-019 — Shell debug helpers build attribute slices per message even when debug logging is disabled

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/app/debug.go:33-35, internal/app/debug.go:37-39, internal/app/debug.go:120-141, internal/app/shell.go:660, internal/debuglog/debuglog.go:51, internal/debuglog/debuglog.go:76
- Evidence:
  - The Update path calls m.debugChatMessage for every message (shell.go:660). debugChatMessage evaluates `chatMessageDebugAttrs(msg)...` (debug.go:34, building at :120-141) before Logger.Log can check enablement.
  - debuglog.Logger exposes `Enabled()` (debuglog.go:51).
  - The LiveChatClient helpers (debug.go:83-101) are dead in production (SHELL-003) and excluded here.
- Problem: An attribute-slice allocation per message on the hottest path, for output nobody reads in normal runs.
- Recommendation:
  1. Add `if !m.debugLogger.Enabled() { return }` as the first line of debugChatMessage and debugConnectionState.
  2. Test: with a zero (disabled) logger, `testing.AllocsPerRun(100, func(){ m.debugChatMessage("x", msg) }) == 0`.
- Target: internal/app/debug.go
- Depends on: none (FEAT-027 moves the file's LiveChatClient half)
- Skills: performance-optimization, code-simplification
- Initial-review ref: new

### PERF-022 — RawTags map is cloned per message and retained in every scrollback entry (needs-check on retained share)

- Severity: low
- Category: performance
- Effort: M
- Locations: internal/twitch/irc/normalize.go:310, internal/twitch/irc/normalize.go:544-553, internal/twitch/messages.go:84-88, internal/app/message_filter.go:193-206, internal/app/inspect.go:59, internal/app/channel_state.go:276-293
- Evidence:
  - normalizeChatMessage sets `RawTags: cloneStringMap(tags)` (normalize.go:310), about 15-25 IRC tags per PRIVMSG.
  - The field doc says "retained only for diagnostics/debug views" (messages.go:86-87). Behavioral readers are messageIsError (message_filter.go:194) and the inspect panel (inspect.go:59).
  - Scrollback keeps limit + margin messages per channel, across up to 100 channels. docs/tui-performance.md reports 1.575 MB retained per channel in busy-many.
- Problem: There is a map allocation per ingested message and a likely large share of retained heap. The size is not measured.
- Recommendation:
  1. needs-check first: extend BenchmarkTUIRetainedMemory (workload_bench_test.go:102) with a variant whose messages carry 20 realistic RawTags, and report the per-channel delta.
  2. Only if the delta is material (>25% of retained bytes):
     - compute isError at ingest (PERF-018);
     - move RawTags into a per-channel side map keyed by message ID, trimmed by trimScrollback;
     - keep tags only for the newest N messages (for example 200).
     This changes what inspect shows for old messages, so get product sign-off and document it on the field.
- Target: internal/app/channel_state.go, internal/twitch/messages.go
- Depends on: PERF-018
- Skills: performance-optimization
- Initial-review ref: docs/tui-performance.md retained memory

### PERF-023 — Chat bitrate samples are trimmed with an O(window) walk on every message

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/app/status_metrics.go:104-111, internal/app/status_metrics.go:149-158, internal/app/status_metrics.go:161-170, internal/app/shell.go:2499
- Evidence:
  - recordChatBytes appends one sample per message and calls trimChatByteSamples, which walks the whole 5 s window (status_metrics.go:104-111, 149-158). At 1,000 msg/s that is 5,000 samples walked per message.
  - chatBitrateBps sums the window again per status line (161-170).
  - recordChatBytes uses time.Now() (:105), while advanceFrame trims with the frame clock (shell.go:2499). The clock half is tracked by FEAT-022.
- Problem: The cost is quadratic in arrival rate during raids. Absolute cost is microseconds per message, small next to PERF-003.
- Recommendation:
  1. Replace chatByteSamples with `type rateWindow struct{ buckets [5]int; stamps [5]int64 }`, with `Add(now time.Time, n int)` and `Sum(now time.Time) int`, using 1-second buckets: O(1) per message, no allocation.
  2. Take the clock from FEAT-022's resolution (frame clock or injected clock).
  3. Pin: a table test in status_metrics_test.go covering accumulation, bucket expiry, and gaps longer than the window.
- Target: internal/app/status_metrics.go
- Depends on: FEAT-022 (clock choice)
- Skills: performance-optimization, code-simplification
- Initial-review ref: new

### PERF-024 — runtime.ReadMemStats (stop-the-world) is sampled every second from the UI goroutine

- Severity: low
- Category: performance
- Effort: S
- Locations: internal/app/status_metrics.go:17, internal/app/status_metrics.go:140-145, internal/app/shell.go:2498
- Evidence: advanceFrame calls sampleResourceUsage, which runs `runtime.ReadMemStats(&stats)` once per memSampleInterval=1s for the status bar's mem= figure (status_metrics.go:140-145).
- Problem: ReadMemStats stops the world, briefly. runtime/metrics reads the same figure without a STW pause.
- Recommendation:
  1. Keep `samples []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}` on m.runtime and call `metrics.Read(samples)` at the same 1 s cadence. Convert `samples[0].Value.Uint64()` to MB.
  2. Unit test: after one sample, memoryMB > 0. Update the comment at status_metrics.go:113-123.
- Target: internal/app/status_metrics.go
- Depends on: none
- Skills: performance-optimization
- Initial-review ref: new

### PERF-029 — The render cache-miss path allocates heavily: oversized grapheme slices, triple segmentation and per-cluster string concatenation

- Severity: low
- Category: performance
- Effort: M
- Locations: internal/render/text.go:72-79, internal/render/wrap.go:99-131, internal/render/wrap.go:138-170, internal/render/fragment.go:101-111, internal/render/message.go:658-713
- Evidence:
  - graphemeStrings preallocates `make([]string, 0, len(value))` (text.go:74), so capacity equals the byte length times 16 B headers.
  - Segmentation runs in splitTextFragments (message.go:679), in wrapChunks (wrap.go:106) and per chunk in appendWrappedClusters (wrap.go:139).
  - Row.Append merges with `r.Fragments[last].Text += fragment.Text` (fragment.go:107), reallocating per cluster.
  - HEAD alloc profile: render.graphemeStrings 33 MB flat in 2 s of busy-one.
- Problem: Each cache miss costs about 130 µs per message. A resize, a theme change or a minute boundary (PERF-006) re-renders the whole backlog in one frame.
- Recommendation:
  1. Benchmark first: BenchmarkRows in internal/render (an 80-character message with emoji and a mention, width 60, -benchmem).
  2. Size graphemeStrings with `utf8.RuneCountInString(value)` as capacity.
  3. Segment once in Rows and pass []string clusters into splitTextFragments, wrapChunks and appendWrappedClusters.
  4. In appendWrappedClusters, accumulate a run in a strings.Builder and Append once per style change or row break.
  5. Verify the render goldens are byte-identical.
- Target: internal/render/text.go, internal/render/wrap.go, internal/render/message.go
- Depends on: none
- Skills: performance-optimization
- Initial-review ref: docs/tui-performance.md (ANSI width share)

## Rejected

- PERF-014 — Duplicate of DATA-016 (Attachment holds its mutex across SQLite I/O on the ingestion goroutine). It also targeted LiveChatClient.bridge/captureEvent, which is dead in production. The production path is ServiceChatSource.handle (service_chat.go:234-334), where Ready, Loss and Lost run synchronously; SQLite writes happen only on readiness, gaps and disconnects, not per event.
- PERF-020 — Targets the LiveChatClient bridge, which is dead in production (SHELL-003). The live equivalent, chatservice/service.go:304 calling reportLoss per event, costs one type assertion plus time.Now per event. That is negligible and gives no maintenance benefit.
- PERF-021 — Duplicate of NET-011 (fat twitch.Event union copied by value). Measured here for NET-011: `unsafe.Sizeof(twitch.Event{})` = 1600 B, ChatMessage = 416 B, UserNotice = 360 B.
- PERF-026 — Duplicate of SHELL-002 (shell.go split map) and SHELL-010 (ingestion pipeline as application logic). PERF-003 now depends on SHELL-002.
- PERF-027 — Wrong premise. LiveChatClient is used only by tests (NewLiveChatClient and NewRestartableLiveChatClient have no non-test callers; production uses NewServiceIRCClient at cli/dependencies.go:53). Splitting a dead file is wasted work. SHELL-003 (move the shared helpers, then delete) covers it.
- PERF-028 — Duplicate of DATA-001 (history god package), DATA-002 (open routine), DATA-003 (migrations) and DATA-006 (appendRecord). PERF-001/002/016 now reference those instead.
- PERF-030 — Duplicate of NET-012 (lease.Remove inline on the parser goroutine). Note for NET-012: the same handler also calls `c.Close()` on the parser goroutine (irc/client.go:434), and Close calls `Disconnect()` (client.go:689). Whether that can wait on the calling goroutine needs a check.
