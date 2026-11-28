# Lane: data

Scope: `internal/history` (1,919 non-test LOC in 10 files), `internal/config` (868), `internal/storage` (1,112), `internal/doctor` (664), `internal/debuglog` (248). Also the boundary call sites in `internal/cli/{record,consume_history,history,history_search,debug,cli}.go` and `internal/app/{history_chat,recording,service_chat,live_chat}.go`.

Verification: every finding below was re-opened against the code at `main` (b7702a9). `go vet` and `go tool staticcheck` pass on all five packages (run during verification). Line numbers are corrected to the current tree.

## Summary

1. Behavior is solid and well tested. Examples: process-kill recovery (`internal/history/acceptance_test.go:114`), the settings-table round-trip tests (`internal/config/settings_test.go:13-150`), doctor tests and credential tests. Structure has not caught up with PLAN.md §9.
2. `internal/history` is one flat package that mixes five concerns:
   - domain values: `Query`, `Capture`, `Gap`, `Retention`, `Checkpoint`, the cursor codec;
   - the SQLite adapter: SQL, migrations, FTS, redaction SQL;
   - a recorder application service (`Attachment`);
   - private-filesystem policy (`files.go`, `lock_*.go`);
   - public JSON DTOs (`Status`, `PruneResult`).

   The PLAN §9 target is still open. It calls for `internal/history/sqlite`, consumer-owned `HistoryReader`/`HistoryWriter` ports, an in-memory contract fake and a `Clock` port. PLAN also warns: "Do not move every file merely to match this tree". The splits below are therefore ordered so that ports come first and files move only when a caller needs it.
3. `Store.open` (`store.go:70-218`, 149 lines) is the longest routine in the lane. It is driven by a `writer, existing bool` pair and holds v1→v5 migrations inline, while v6 and v7 live in `search.go` and `redaction_migration.go`. The schema numbers 5, 6 and 7 are magic literals spread across 4 files.
4. The recorder batching loop exists twice: `history.Attachment.run` (`attachment.go:99-206`) and `internal/cli/record.go:84-234`. The two copies have already drifted. Failure-gap start time and upstream-overflow handling differ.
5. The read side has no port. The TUI (`app/history_chat.go:46,67`) and the CLI use the concrete `*history.Store`. The ADR 0008 snapshot-then-follow policy is orchestrated in `cli/consume_history.go`. The write side does have a consumer port, `app.ChatRecorder` (`internal/app/recording.go:13-18`). Its optional capabilities (`Loss`, `ChannelLost`, `Fail`) are discovered through 5 anonymous interface assertions.
6. The persisted payload is the public `automation.Record` JSON, so SQL `json_extract` paths are tied to public JSON tags. Record kinds are stringly typed and include two kinds no producer emits (`"delete"`, `"clear"`). Row decoding is duplicated 4 times. SQL aliases are rewritten with `strings.ReplaceAll`.
7. Moderation (`store.go:502-509`) runs channel-wide `UPDATE` scans for every moderation record inside the writer transaction. No benchmark covers a moderation-heavy workload (new finding DATA-034).
8. `config`:
   - `config.go` mixes types, defaults, the load pipeline, lexer, writer, env aliases, redaction scanners and paths.
   - `Config` mixes credentials, runtime settings and UI preferences, and imports `theme` (PLAN A12 still open).
   - Modes are untyped strings that only `twi doctor` validates. Bad ints and bools silently fall back.
9. Private-file and atomic-write policy is implemented 5 times with diverging rules:
   - mask vs exact mode;
   - owner check vs no owner check;
   - all-ancestor vs leaf-only symlink check;
   - directory fsync vs none.

   The all-ancestor symlink rejection in history may refuse legitimate paths (new finding DATA-035, needs-check).
10. `storage/credentials.go` (912 lines) is a god file. Test fakes ship in production code. `CredentialFilePlan` has single-valued fields. `doc.go` describes an asset cache that no longer exists. The package also hosts doctor-only probes.
11. `doctor/doctor.go` (664 lines) holds 16 checks. `tokenValidationCheck` is 87 lines. The package doc promises "read-only", but the cache probe creates directories and files. Doctor hard-codes env-var names that the settings table owns.
12. `debuglog` is healthy apart from one stale comment that names a non-existent `storage.containsCredentialCacheMarker`. The debug-log file hardening lives in `cli/debug.go`.

Initial-review status:
- §8 storage decisions: implemented (WAL, `synchronous(FULL)`, flock writer, private files, low-water cursor expiry, capture intervals/gaps, retention).
- PLAN §9 history/sqlite split, Reader/Writer ports, Clock: open.
- A12 (config split, UI import): open.
- A18 (reuse private-storage protections): partially done, by duplication rather than reuse.
- A16 (doc reconciliation): `storage/doc.go`, `debuglog/doc.go` and the debuglog scanner comment are still stale.
- A20 (measure before optimizing): no moderation workload has been measured.

Recommended execution order for implementers:
1. Pin with tests.
2. DATA-023: `privatefs` with explicit policies.
3. DATA-003 then DATA-002: migrations, then `open`.
4. DATA-007, DATA-009, DATA-011, DATA-013: small mechanical cleanups.
5. DATA-001 step 3: ports.
6. DATA-005 and DATA-036: ports adopted by callers.
7. DATA-004 and DATA-016: one recorder.
8. DATA-001 steps 4+: sqlite subpackage.
9. config and storage file splits (DATA-019, DATA-025) at any time.

## Findings

### DATA-001 — internal/history is a god package mixing domain, SQLite adapter, recorder service, filesystem policy and output DTOs

- Severity: high
- Category: god-package
- Effort: L
- Locations: `internal/history/store.go:1-519`, `internal/history/query.go:1-267`, `internal/history/coverage.go:1-272`, `internal/history/retention.go:1-233`, `internal/history/attachment.go:1-327`, `internal/history/files.go:1-58`, `internal/history/lock_unix.go:1-51`, `internal/history/search.go:1-84`, `internal/history/redaction_migration.go:1-90`
- Evidence:
  - `type Store struct{ db *sql.DB; path, uuid string; lock *os.File; mu sync.Mutex; schema int }` (`store.go:31-37`).
  - The domain value `Query` sits at `store.go:38-45`. `Capture`, `Gap` and `Status` are at `coverage.go:13-46`. `Retention`, `PruneResult` and `Checkpoint` are at `retention.go:14-26,162-170`.
  - The same package holds raw DDL (`store.go:225-241`), FTS DDL (`search.go:27-33`), the recorder goroutine (`attachment.go:99-206`) and uid/permission checks (`files.go:9-58`, `lock_unix.go:33-39`).
  - The PLAN.md target tree (`PLAN.md:681-683`) lists `internal/history/sqlite/ store.go, query.go, migrate.go, migrations/`. It does not exist.
  - No interface is declared in `internal/history`.
- Problem:
  - Schema changes, query policy, recorder lifecycle, filesystem hardening and the output contract all change in one package.
  - Nothing above SQLite can be tested without SQLite.
  - Nothing enforces dependency direction (domain → adapter).
- Recommendation: split gradually. Each step must compile on its own and keep `go test ./internal/history/... ./internal/cli/... ./internal/app/...` green.
  1. Pin first. Add `TestCursorEncodingIsStable` in `internal/history/cursor_test.go`: for uuid `"00000000000000000000000000000000"` and seq 42, `Store.Cursor` returns the same base64url string as today, and `ParseCursor` rejects a foreign uuid with `ErrCursorExpired`.
  2. Do DATA-023 first, so the filesystem policy (`checkFile`, `privateDirectory`, `validateDirectory`, `owned`, `lockWriter`/`unlockWriter`, `reserveDisk`) moves to `internal/privatefs`. Keep `reserveDisk` in history (it is a storage-capacity rule), or move it to `privatefs.FreeBytes(dir) (uint64, error)` and keep the 4 MiB comparison in history.
  3. Add `internal/history/ports.go` (domain plus ports stay in package `history`):
     - `type Reader interface { HighWater(ctx context.Context) (int64, error); ReadThrough(ctx context.Context, q Query, after, high int64, limit int) ([]automation.Record, int64, error); ReadAfter(ctx context.Context, q Query, after int64, limit int) ([]automation.Record, int64, error); Refresh(ctx context.Context, r automation.Record, all bool) (automation.Record, bool, error); TailBoundary(ctx context.Context, q Query) (TailSelection, error); UUID() string; Close() error }`
     - `type CoverageReader interface { CheckCoverage(ctx, channels []string, start, end time.Time) error; CoverageStarts(ctx, channels []string, after int64) (map[string]time.Time, error); CheckRetention(ctx, Query) error; Healthy(ctx, channels []string, at time.Time) error }`
     - `type Writer interface { AppendBatch(ctx, []automation.Record) ([]AppendResult, error); BeginCapture(ctx, channel, session, transport string, at time.Time) error; Heartbeat(ctx, session string, at time.Time) error; EndCapture(ctx, session string, at time.Time, clean bool) error; EndChannelCapture(ctx, channel, session string, at time.Time, clean bool) error; AddGap(ctx, Gap) error; Prune(ctx, Retention, bool) (PruneResult, error); Close() error }`

     In the same file add `var _ Reader = (*Store)(nil)`, `var _ CoverageReader = (*Store)(nil)` and `var _ Writer = (*Store)(nil)`. Callers can switch to the ports before anything moves.
  4. Only after DATA-005 and DATA-004 have moved callers to ports, create `internal/history/sqlite`. Move into it: `Store`, `open`/`initialize`, the SQL methods of `query.go`/`coverage.go`/`retention.go`, `search.go`, `redaction_migration.go` and `storageError`. Re-export constructors from `history` for one release if that reduces churn (`history.OpenWriter = sqlite.OpenWriter` wrappers).
  5. Move `Attachment` per DATA-004. PLAN.md:672 places recorder orchestration in `internal/chat/recorder.go`. If `internal/chat` does not exist when this lands, use `internal/history/recorder` and record the choice in `docs/architecture.md`.
  6. Move the `Status`/`PruneResult` JSON shapes to `internal/output` (DATA-015).
  7. Add `internal/history/boundary_test.go`, modelled on `internal/twitch/boundary_test.go`. It asserts that package `history` (domain) does not import `database/sql` or `modernc.org/sqlite` once step 4 lands.
- Target: `internal/history` (domain plus ports), `internal/history/sqlite` (adapter), recorder package (DATA-004), `internal/privatefs` (DATA-023)
- Depends on: DATA-023 (step 2), DATA-005 and DATA-004 (step 4)
- Skills: architecture, code-complete, code-perfection, refactoring-guru
- Initial-review ref: PLAN.md §9 target structure (`internal/history/sqlite`), §9 Ports table (`HistoryReader`/`HistoryWriter`, PLAN.md:708-709)

### DATA-004 — Recorder batching/heartbeat/gap loop duplicated between history.Attachment and the `twi record` command, already drifted

- Severity: high
- Category: duplication
- Effort: M
- Locations: `internal/history/attachment.go:99-206`, `internal/cli/record.go:84-234`
- Evidence:
  - Both create `make([]automation.Record, 0, 100)` (`attachment.go:107`, `record.go:102`).
  - Both run a 100 ms flush ticker and a 2 s heartbeat ticker (`attachment.go:103-106`, `record.go:98,131`).
  - Both have a `flush` closure that resets the slice and sets `lastDurable = time.Now().UTC()` (`attachment.go:110-120`, `record.go:120-130`).
  - Both use a 3 s shutdown budget (`attachment.go:125`, `record.go:134`).
  - Both apply the rule "a cancel is not a failure": `errors.Is(failure, context.Canceled) && ctx.Err() != nil` (`attachment.go:122`, `record.go:142`).
  - Both write a `"recorder_storage_failure"` gap (`attachment.go:157`, `record.go:115`).
  - Session ids differ: `"tui-%d"` (`attachment.go:51`) vs `"%d"` (`record.go:84`).
  - The copies have already drifted:
    - Failure-gap start. The CLI uses `min(lastDurable, earliest pending ReceivedAt)` (`record.go:107-112`). Attachment uses `lastDurable` or `failureSince` (`attachment.go:161-163`).
    - Gap channels. The CLI writes failure gaps only for `ready` channels (`record.go:114`). Attachment writes them for all selected channels (`attachment.go:167`).
    - Upstream overflow. The CLI ends capture, writes gaps for all `o.channels`, then re-begins capture for ready channels (`record.go:191-221`). Attachment `Loss` writes gaps only for ready channels and never ends capture (`attachment.go:265-285`).
- Problem: duplicate code with proven drift on the path that decides capture coverage, which is what ADR 0008 consumers trust. The CLI file holds recorder application logic that PLAN §9 assigns to `internal/chat/recorder.go`.
- Recommendation:
  1. Pin both entry points before refactoring. Add `TestAttachmentStorageFailureGap` and `TestRecordCommandStorageFailureGap`, each asserting gap Start/End/Cause/channel set after a forced `AppendBatch` failure (use a read-only or full store as `filesystem_full_unix_test.go` does). Write today's divergent values down explicitly in the tests.
  2. Decide the single intended semantics for gap start (the CLI's "earliest pending ReceivedAt" is the more conservative choice) and for overflow handling. Record the decision in ADR 0008 as an addendum. This is a deliberate behavior change for one entry point, so it gets its own commit.
  3. Create the recorder (`internal/chat/recorder.go` per PLAN, or `internal/history/recorder/recorder.go`) with `type Recorder struct { w history.Writer; session, transport string; pending []automation.Record; lastDurable time.Time; now func() time.Time; ready map[string]bool }`. Give it these methods:
     - `Add(ctx, automation.Record) error`, which flushes at `BatchSize`;
     - `Flush(ctx) error` and `Heartbeat(ctx) error`;
     - `Ready(ctx, channel string, at time.Time) error`, `ChannelLost(ctx, channel string, at time.Time) error` and `Lost(ctx, at time.Time) error`;
     - `Loss(ctx, start, end time.Time, lost uint64) error`;
     - `Finish(ctx, clean bool, cause string) error`, which flushes, writes failure gaps, then `EndCapture`.
  4. Name the constants once: `BatchSize = 100`, `FlushInterval = 100 * time.Millisecond`, `HeartbeatInterval = 2 * time.Second`, `ShutdownBudget = 3 * time.Second`. `AppendBatch`'s limit (`store.go:317`) must reference `history.MaxBatch = 100`.
  5. Rewrite `Attachment.run` as a select loop that feeds `Recorder` while keeping its queue/overflow semantics. Replace the `goto drained` block (`attachment.go:131-151`) with `drainQueue(ctx) error`.
  6. Rewrite the `cli/record.go` loop to drive the same `Recorder`. Keep only CLI concerns there: exit codes 0/3/4/7, `dataDiagnostic`, the 5 s `Prune` maintenance ticker.
  7. Session id: add `recorder.NewSessionID(prefix string) string`. Keep the `"tui-"` prefix for the attachment. `grep -rn '"tui-' internal` finds no reader that depends on it, but leave the format unchanged in this refactor.
  8. Verify with `go test -race ./internal/history/... ./internal/cli/... ./internal/app/...`, plus `TestSlowConsumerWorkload` and the `history_crash_test.go`/`container_recorder_test.go` tests in `internal/cli`.
- Target: `internal/chat/recorder.go` (or `internal/history/recorder/recorder.go`)
- Depends on: DATA-001 step 3 (Writer port)
- Skills: code-perfection, architecture, refactoring-guru, performance-engineering
- Initial-review ref: PLAN.md §9 target `internal/chat/recorder.go`; §8 resource ownership and failure policy

### DATA-005 — No read-side history port; TUI and CLI depend on concrete *history.Store, and replay/coverage policy lives in the CLI

- Severity: high
- Category: boundary
- Effort: L
- Locations: `internal/app/history_chat.go:46-67`, `internal/cli/consume_history.go:57-303`, `internal/cli/history.go:65-89`, `internal/cli/history_search.go:35`
- Evidence:
  - `store, err := history.Open(path)` (`history_chat.go:46`) and `func (c *HistoryChatSource) run(ctx context.Context, store *history.Store, query history.Query, boundary int64)` (`history_chat.go:67`).
  - `consume_history.go` calls `ParseCursor`, `ReadCheckpoint`, `Healthy`, `CheckRetention`, `HighWater`, `TailBoundary`, `CoverageStarts`, `CheckCoverage`, `Refresh`, `ReadThrough` and `ReadAfter` (lines 79-303) to implement the ADR 0008 snapshot-then-follow algorithm.
  - Correction to the original reviewer: the write side already has a consumer-owned port, `app.ChatRecorder` (`internal/app/recording.go:13-18`). No read-side interface exists anywhere.
  - 13 files import `internal/history`, including `internal/app/history_chat.go`.
- Problem:
  - The UI layer imports the SQLite adapter type.
  - The ADR 0008 coverage policy (when a gap is fatal, how cursors resume) is application logic sitting in a CLI file, so the TUI history source and `twi consume --follow` cannot share it.
  - Neither can run against an in-memory store, which PLAN §9 requires ("SQLite and a behaviorally equivalent in-memory test store").
- Recommendation:
  1. Define `history.Reader`/`history.CoverageReader` (DATA-001 step 3).
  2. In `internal/app`, declare the narrow consumer port `type historyFeed interface { TailBoundary(context.Context, history.Query) (history.TailSelection, error); ReadThrough(context.Context, history.Query, int64, int64, int) ([]automation.Record, int64, error); ReadAfter(context.Context, history.Query, int64, int) ([]automation.Record, int64, error); Refresh(context.Context, automation.Record, bool) (automation.Record, bool, error); Close() error }`. Change `NewHistoryChatSource` to receive an opener `func(path string) (historyFeed, error)` from CLI composition (`internal/cli/cli.go`), so `internal/app` stops importing the constructor.
  3. Create a replay service, `internal/history/replay` (or `internal/chat/history.go` per PLAN.md:672; coordinate with the app/cli lanes), with `type Replayer struct{ r history.Reader; cov history.CoverageReader; now func() time.Time }` and methods `Snapshot(ctx, history.Query, resume int64) (Iterator, error)` and `Follow(ctx, history.Query, from int64, emit func(automation.Record) error) error`. Move the policy from `consume_history.go:115-303` there. The CLI keeps flag parsing, checkpoint I/O, output encoding and the exit-code mapping.
  4. Add `internal/history/historytest/memory.go`, an in-memory `Reader`+`Writer`+`CoverageReader`. Add a shared contract suite `historytest.RunReaderContract(t *testing.T, open func(t *testing.T) (history.Reader, history.Writer))` and run it against the fake and against the SQLite store.
  5. Add `internal/app/boundary_test.go`, asserting that `internal/app` non-test files do not import `internal/history/sqlite` (and, after step 2, do not call `history.Open`).
  6. Pin first: the existing `consume_history_test.go` and `history_chat_test.go` must pass unchanged through steps 2-3.
- Target: `internal/history/ports.go`, `internal/history/replay` (or `internal/chat/history.go`), `internal/history/historytest`
- Depends on: DATA-001 step 3
- Skills: architecture, code-complete, api-and-interface-design
- Initial-review ref: PLAN.md §9 Ports table (PLAN.md:708-709), dependency direction diagram

### DATA-023 — Private-file and atomic-write policy implemented five times with diverging rules

- Severity: high
- Category: duplication
- Effort: M
- Locations: `internal/history/files.go:9-58`, `internal/history/lock_unix.go:33-39`, `internal/history/retention.go:172-233`, `internal/config/config.go:268-292`, `internal/storage/credentials.go:649-799`, `internal/cli/debug.go:76-113`, `internal/storage/filesystem.go:29-49`
- Evidence (actual rule per caller):
  - history `checkFile`: `Lstat`, regular file, `owned(info)` uid check, `perm&0077 == 0` (mask) (`files.go:9-27`). `validateDirectory` rejects a symlink in every ancestor up to `/`, checks the owner, mask 0077 (`files.go:34-58`).
  - history `WriteCheckpoint`: CreateTemp, Chmod 0600, Sync, Rename, directory fsync (`retention.go:194-233`). `ReadCheckpoint` calls `checkFile` and then `os.ReadFile`, which follows symlinks: a TOCTOU window (`retention.go:172-193`).
  - storage: exact `0700`/`0600` with no setuid/setgid/sticky bits (`credentials.go:186-210`). Only the leaf directory is checked (`validateCredentialDirectory`, `credentials.go:649-655`). No owner check (`validateCredentialFileInfo`, `credentials.go:706-715`). Atomic write with temp revalidation and directory fsync (`credentials.go:717-799`).
  - config `writeFilePrivate`: `MkdirAll(0o700)` with no validation of an existing directory, CreateTemp (0600), Sync, Rename, no directory fsync (`config.go:268-292`).
  - debug log: leaf `Lstat`, regular file, mask 0o077, no owner check (`cli/debug.go:76-113`).
  - doctor probe: `MkdirAll(dir, CredentialDirectoryMode)` plus a temp write (`storage/filesystem.go:29-49`).
- Problem: duplicate code on a security boundary. The rule "private regular file owned by the user, no symlink, atomic durable replace" has a different strength per caller. PLAN A18 asked to reuse these protections; they were re-implemented instead.
- Recommendation:
  1. Pin. Create `internal/privatefs/privatefs_test.go` with a contract table covering: symlink file, symlink leaf directory, symlink ancestor, group-readable file, directory-at-path, missing optional file, foreign owner (skip unless root), and an atomic replace that preserves 0600 and leaves no temp file. Keep the existing storage `credentials_test.go`, history `store_test.go:155-170` and config write tests green.
  2. Create `internal/privatefs` with an explicit policy, so each migration is behavior-preserving:
     ```go
     type Policy struct {
         ExactFileMode, ExactDirMode fs.FileMode // 0 = use mask check (perm&0o077==0)
         RequireOwner                bool
         CheckAncestors              bool        // reject symlinks in every ancestor
     }
     func (p Policy) CheckFile(path string, required bool) error
     func (p Policy) CheckDir(path string) error
     func (p Policy) EnsureDir(path string) error
     func (p Policy) WriteAtomic(ctx context.Context, path string, data []byte) error // temp in same dir, chmod, write, sync, revalidate temp, rename, dir fsync
     func OpenNoFollow(path string, flag int, perm fs.FileMode) (*os.File, error) // unix + other build files
     func ReadFileNoFollow(path string, max int64) ([]byte, error)
     ```
     Predeclare `CredentialPolicy` (exact modes, no owner, leaf only: today's storage rules) and `HistoryPolicy` (mask, owner, ancestors: today's history rules).
  3. Migrate one caller per commit:
     - storage first, with `CredentialPolicy` (identical behavior);
     - then history `checkFile`/`validateDirectory`/`WriteCheckpoint` with `HistoryPolicy`, plus `ReadCheckpoint` via `ReadFileNoFollow`, which closes the TOCTOU;
     - then `config.writeFilePrivate` via `WriteAtomic`. It gains directory fsync; call this out as a behavior tightening in the commit message;
     - then `cli/debug.go`, then the doctor probe (see DATA-030).
  4. Make the remaining policy differences explicit decisions, not drift: owner check for credentials (needs-check for container use where uid is expected to match), and ancestor checks (see DATA-035). Record them in `docs/architecture.md` "Debug Flow"/storage section.
  5. Verify with `go test -race ./internal/privatefs/... ./internal/storage/... ./internal/history/... ./internal/config/... ./internal/cli/...`.
- Target: `internal/privatefs/{policy.go,atomic.go,nofollow_unix.go,nofollow_other.go}`
- Depends on: none
- Skills: code-perfection, architecture, code-complete, security-and-hardening
- Initial-review ref: PLAN.md §10 A18; §8 "Extend existing filesystem defenses without coupling the chat log to the credential-store implementation"

### DATA-002 — Store.open is a 149-line routine driven by a writer/existing boolean flag pair

- Severity: medium
- Category: smell
- Effort: M
- Locations: `internal/history/store.go:58-69`, `internal/history/store.go:70-218`
- Evidence:
  - The signature is `func open(parent context.Context, path string, writer, existing bool)`. The combination `(writer=false, existing=true)` is unused and meaningless.
  - The single routine does, in order:
    - path defaulting (77-86);
    - directory policy (87-96);
    - file checks for main, `-wal`, `-shm` and `.lock` (97-104);
    - writer lock and file creation (111-127);
    - DSN building (128-137);
    - ping with a 10 s timeout (143-147);
    - version gate (148-158);
    - initialize (159-166);
    - v1→v5 migrations (167-186);
    - v6/v7 (187-194);
    - WAL pragmas (196-198);
    - crash recovery `UPDATE capture_intervals SET ended=heartbeat, clean=0 WHERE ended IS NULL` (199);
    - identity load (203-209);
    - chmod (210-216).
  - Mode logic is spread as `writer && !existing` (87), `!writer || existing` (92, 97, 160) and `!writer`/`existing` branches (117, 130-133).
- Problem: Long Method plus Flag Argument. Adding a mode (for example read-only maintenance) means editing every branch. Crash recovery and migrations are hidden inside a constructor.
- Recommendation:
  1. Pin. Keep `TestProcessKillRecoveryAndInterruptedMigration` (`acceptance_test.go:114`) and `cli/history_upgrade_test.go` green. Add `TestOpenModesTable` covering {Open, OpenWriter, OpenExistingWriter} × {missing file, schema 0, schema 5, schema 8}. Assert today's exact errors: `"history schema missing"`, `"unsupported newer history schema 8"`, and `"history schema 5 requires writer upgrade; ..."`.
  2. Introduce `type openMode uint8` with `modeReader`, `modeWriterCreate` and `modeWriterExisting`, plus methods `writes() bool`, `mayCreate() bool` and `sqliteMode() string` (returning `"ro"`, `""` or `"rw"`). Change `open(ctx, path string, mode openMode)` and the three public constructors.
  3. Extract `resolvePath(path string) (string, error)` (77-86), `prepareFiles(path string, m openMode) error` (87-104), `acquireWriter(path string, m openMode) (*os.File, error)` (111-127) and `sqliteDSN(path string, m openMode) string` (128-137).
  4. Move the version gate and migrations into `(s *Store) migrate(ctx, from int, m openMode) error` from DATA-003.
  5. Extract `(s *Store) recoverUncleanCaptures(ctx) error` (199), with a doc comment naming the rule "an interval left open by a dead writer ends at its last heartbeat and is unclean". Extract `(s *Store) loadIdentity(ctx) error` (203-209) and `tightenFileModes(path string) error` (210-216).
  6. `open` becomes a sequence of about 12 calls. The deferred `s.Close()` on error (106-110) stays at the top.
- Target: `internal/history/open.go` (later `internal/history/sqlite/open.go`)
- Depends on: DATA-003
- Skills: code-complete, code-perfection, refactoring-guru
- Initial-review ref: PLAN.md §8 "Schema migrations are versioned and transactional"; §9 coding standards (avoid bool-argument puzzles)

### DATA-003 — Schema migrations are scattered, with magic version numbers and two transaction styles

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/history/store.go:153-194`, `internal/history/store.go:219-246`, `internal/history/search.go:14-38`, `internal/history/redaction_migration.go:34-65`, `internal/history/redaction_migration.go:78-90`, `internal/history/query.go:176`
- Evidence:
  - v2-v5 are multi-statement strings that embed their own `BEGIN IMMEDIATE; ... PRAGMA user_version=N; COMMIT;` (`store.go:168,173,178,183`).
  - v6 (`search.go:14-38`) and v7 (`redaction_migration.go:34-65`) use `db.BeginTx` and each re-reads `PRAGMA user_version`.
  - `initialize` creates the schema at `user_version=5` (`store.go:241`), so every fresh store then runs the v6 and v7 migrations.
  - Magic numbers: `version > 7` (`store.go:153`), `version < 6` (`store.go:156`), `s.schema >= 7` (`redaction_migration.go:79,86`), `s.schema < 7` (`query.go:176`).
  - The policy default `604800000000000,1073741824` is duplicated (`store.go:183,240`).
  - The uuid is concatenated into SQL: `"INSERT INTO store_metadata(singleton,uuid) VALUES(1,'"+id+"')` (`store.go:241`). It is hex-safe today, but the pattern is bad.
- Problem: there is no single schema timeline, so a v8 needs edits in `open`, the max-version gate, the reader gate and every `schema >= 7` site. Fresh and upgraded stores take different paths. Mid-string failure in a v2-v5 string: this review first said `open` defers `s.Close()` on error, so the connection closes and SQLite rolls back. That was false until T-182 (`a9baf4d`). `open` named its result `s`, so every `return nil, err` set `s` to nil before the deferred `Close` ran, and each refused open leaked the connection and the writer lock. A retry in the same process got `ErrWriterBusy`. T-182 builds the store in a local, so the defer now closes it. `TestProcessKillRecoveryAndInterruptedMigration` covers the interrupted-DDL case. The divergence is therefore maintainability, not a confirmed defect.
- Recommendation:
  1. Pin. Add `TestMigrationsFromEveryVersion`. It builds fixture databases at `user_version` 1-6 from the historical DDL: copy today's strings verbatim into `internal/history/testdata_migrations_test.go`; the v1 DDL is `store.go:227-237` minus the later tables. Open each fixture with `OpenExistingWriter` and assert:
     - `user_version == 7`;
     - sequences unchanged;
     - store uuid unchanged;
     - the `sqlite_master` names/sql equal a fresh store's, after normalizing whitespace.
  2. Create `internal/history/migrate.go` with `const (schemaCurrent = 7; schemaMinReadable = 6; schemaRedactionPersisted = 7)`, `type migration struct{ to int; name string; apply func(ctx context.Context, tx *sql.Tx) error }`, and `var migrations = []migration{{2,"moderation_boundaries",...},{3,"tombstone_deleted_at",...},{4,"retention_state",...},{5,"store_policy",...},{6,"fts_search",createSearchTx},{7,"redaction_reconcile",reconcileRedactionTx}}`.
  3. Add `func (s *Store) migrate(ctx context.Context, from int) error`. Each step runs `BeginTx`, `apply`, `PRAGMA user_version=N` and `Commit`. Strip `BEGIN`/`COMMIT` from the strings. Convert `ensureSearch`/`ensureRedaction` into `createSearchTx(ctx, tx)` and `reconcileRedactionTx(ctx, tx)`, which no longer read `user_version`.
  4. Make `initialize` create the v1 schema plus metadata only, then call `migrate(ctx, 1)`, so fresh and upgraded stores share one path. Alternatively keep a v7 fast path but assert in the test that the two produce identical `sqlite_master`. Keep `PRAGMA auto_vacuum=INCREMENTAL` before the first table is created.
  5. Insert the uuid with a bound parameter: `tx.ExecContext(ctx, "INSERT INTO store_metadata(singleton,uuid) VALUES(1,?)", id)`.
  6. Name the policy defaults: `defaultRetentionAge = 7 * 24 * time.Hour` and `defaultMaxBytes int64 = 1 << 30`, bound as parameters in the v5 migration.
  7. Replace every literal 5/6/7 with the named constants.
- Target: `internal/history/migrate.go` (later `internal/history/sqlite/migrate.go` plus an optional `migrations/` embed)
- Depends on: none
- Skills: code-complete, code-perfection, architecture
- Initial-review ref: PLAN.md §8 "Schema migrations are versioned and transactional where possible... test an interrupted migration"; §9 target `migrate.go` and `migrations/`

### DATA-034 — Every moderation record triggers channel-wide UPDATE scans inside the writer transaction; unmeasured (new)

- Severity: medium
- Category: performance
- Effort: M
- Locations: `internal/history/store.go:471-511`, `internal/history/store.go:342-358`, `internal/history/benchmark_test.go:13`, `internal/history/workload_test.go:18`
- Evidence:
  - For user-scoped moderation, `moderate` uses a predicate on `json_extract(payload,'$.author.id')=?` or `'$.author.login'` (`store.go:484,490`). The only usable index is `event_channel_seq(channel,seq)`, so `INSERT OR IGNORE INTO tombstones ... SELECT ... FROM events WHERE predicate` (502) and `UPDATE events SET deleted=1,payload=json_set(...) WHERE predicate` (505) each scan every message/user_notice row of the channel and parse its JSON.
  - Then, for every moderation kind including single-message deletion, `UPDATE events SET payload=json_set(payload,'$.reply.text','') WHERE channel=? AND kind IN (...) AND json_type(payload,'$.reply')='object' AND (deleted=1 OR json_extract(payload,'$.reply.parent_id') IN (SELECT message_id FROM tombstones WHERE channel=?))` (509) scans the whole channel again. It also re-writes rows that are already redacted.
  - All of this runs inside the `AppendBatch` transaction while `s.mu` and the single connection are held (`store.go:320-329`, `SetMaxOpenConns(1)` at 142).
  - Neither `BenchmarkRecordedWorkload` nor `TestSlowConsumerWorkload` contains a moderation record (`grep user_banned|message_deleted|chat_cleared` in both files: no hits). `docs/history-performance.md` measures message-only ingestion.
- Problem: cost grows with retained channel size (up to the 1 GiB default budget) for every ban, timeout or delete. Busy channels emit many of these. The recorder batch latency, and through `Attachment`'s 100-slot queue the overflow risk, are unbounded and unmeasured. Severity is "needs-check" until measured.
- Recommendation:
  1. Measure first (PLAN A20). Add `BenchmarkModerationOnLargeChannel` in `internal/history/benchmark_test.go`: 200k messages in one channel (half with replies), then 100 `user_banned` and 100 `message_deleted` records in batches. Report ns/op and the p99 `AppendBatch` latency. Record the baseline in `docs/history-performance.md`.
  2. If it is slow, narrow the reply UPDATE to the rows the current moderation affected. For a message deletion, use `json_extract(payload,'$.reply.parent_id')=?` with the target id. For user moderation, use `... IN (SELECT message_id FROM events WHERE <predicate>)`. Also add `AND json_extract(payload,'$.reply.text')<>''` to skip rows already cleared. Keep the redaction acceptance tests (`redaction_migration_test.go`, `store_test.go` moderation cases) green.
  3. If user-scoped scans dominate, add a schema v8 migration (via DATA-003) with generated columns `author_id TEXT GENERATED ALWAYS AS (json_extract(payload,'$.author.id')) VIRTUAL`, `author_login ...` and `reply_parent_id ...`, plus indexes `(channel, author_id)`, `(channel, author_login)` and `(channel, reply_parent_id)`. Use the columns in `moderate`, `effectiveDeletedSQL` and the reply checks in `appendRecord` (`store.go:404`).
  4. Re-run the benchmark and `TestSlowConsumerWorkload`, and update `docs/history-performance.md`.
- Target: `internal/history/store.go` (`moderate`), `internal/history/migrate.go` (v8, optional)
- Depends on: DATA-003 (only for the optional v8 index)
- Skills: performance-engineering, performance-optimization, code-complete
- Initial-review ref: PLAN.md §10 A20 (measure before optimizing); §8 Moderation

### DATA-006 — appendRecord is a 94-line routine mixing normalization, moderation lookups, nested SQL and serialization

- Severity: medium
- Category: smell
- Effort: M
- Locations: `internal/history/store.go:366-459`, `internal/history/store.go:403-424`, `internal/history/store.go:331-359`
- Evidence:
  - Lines 370-384 normalize the record (`SchemaVersion`, `ReceivedAt` default, `TimeSource`, `Source="history"`).
  - Lines 386-428 run up to six `SELECT count(*)` lookups (tombstone, boundary, legacy notice, three reply checks) in an if/else chain four levels deep (403-424).
  - Lines 434-458 marshal and insert. The size check runs before the marshal error check: `if len(payload) > 1024*1024` (435) comes before `if e != nil` (438).
  - `AppendBatch` sets `hasModeration = true` for any `record.Type != "message"` (333), which includes `user_notice` and `notice`. It then re-reads every inserted payload in the batch (342-358).
- Problem: Long Method plus Arrow Code. The domain rule "a record observed after moderation is born redacted" cannot be read or unit-tested apart from SQL. The name `hasModeration` misleads: notices trigger a full re-read (extra queries, not a correctness bug).
- Recommendation:
  1. Pin. Add `TestAppendRecordRedactionOutcomes`, a table over: tombstoned id, boundary `before_at`, legacy notice, deleted reply parent, unknown parent with boundaries present, clean record. Assert `Deleted`, `Text` and `Reply.Text`.
  2. Extract the pure function `normalizeObserved(r automation.Record, now time.Time) (automation.Record, error)` from 367-384 into `internal/history/record.go` (domain).
  3. Extract `type moderationLookup struct{ tx *sql.Tx }` with methods `isTombstoned(ctx, channel, id string) (bool, error)`, `predatesBoundary(ctx, channel string, at time.Time, authorID, authorLogin string) (bool, error)`, `legacyNoticeErased(ctx, channel string, at time.Time, authorID, authorLogin string) (bool, error)` and `replyParentRedacted(ctx, channel, parentID string) (bool, error)`. `replyParentRedacted` collapses 403-424 into three early returns.
  4. Extract `insertEvent(ctx, tx *sql.Tx, r automation.Record) (seq int64, inserted bool, err error)` from 434-458. It checks the marshal error first, then `len(payload) > maxPayloadBytes` with `const maxPayloadBytes = 1 << 20`.
  5. Rename `hasModeration` to `needsRefresh` and set it only when `isModerationKind(record.Type)` (DATA-007). Needs-check: confirm that no non-moderation kind can change earlier rows in the same batch. Only `moderate` mutates other rows today (`store.go:429-433`).
  6. Benchmark with `BenchmarkRecordedWorkload` (`benchmark_test.go:13`) before and after, compared with `benchstat`.
- Target: `internal/history/record.go` (pure), `internal/history/append.go` (later `sqlite/append.go`)
- Depends on: DATA-007
- Skills: code-complete, code-perfection, refactoring-guru
- Initial-review ref: PLAN.md §8 Moderation; §10 A20

### DATA-007 — Record kinds are stringly typed in history, including dead "delete"/"clear" kinds

- Severity: medium
- Category: smell
- Effort: S
- Locations: `internal/history/store.go:333`, `internal/history/store.go:367`, `internal/history/store.go:386`, `internal/history/store.go:429`, `internal/history/store.go:474`, `internal/history/store.go:486`, `internal/history/store.go:493-495`, `internal/history/query.go:32-34`
- Evidence:
  - `if r.Type == "delete" || r.Type == "clear" || r.Type == "message_deleted" || r.Type == "chat_cleared" || r.Type == "user_banned" || r.Type == "user_timed_out" || r.Type == "user_messages_cleared"` (`store.go:429`).
  - Typed constants already exist: `twitch.ModerationMessageDeleted` and the rest (`internal/twitch/client.go:156-161`).
  - `output.FromEvent` sets `r.Type = string(m.Type)` from `twitch.ModerationType` (`internal/output/encode.go:126`), so `"delete"`/`"clear"` are never produced. The only `"delete"`/`"clear"` strings elsewhere are EventSub wire actions mapped before normalization (`internal/twitch/eventsub/moderation_data.go:127-129`).
  - The triple `user_banned || user_timed_out || user_messages_cleared` repeats at `store.go:486` and `495`.
- Problem: Primitive Obsession, Dead Code and Shotgun Surgery. A new moderation kind must be added to 4 chains. The dead kinds look like a supported contract.
- Recommendation:
  1. Pin. Add one append test per `twitch.ModerationType` handled today (`message_deleted`, `chat_cleared`, `user_banned`, `user_timed_out`, `user_messages_cleared`), asserting that earlier messages are redacted.
  2. Add `internal/history/kinds.go` with `const kindMessage = "message"` and `kindUserNotice = "user_notice"`, and the functions `isModerationKind(k string) bool`, `isMessageDeletion(k string) bool` and `isUserScopedModeration(k string) bool`, built from `string(twitch.ModerationXxx)`.
  3. Replace the chains at `store.go:333` (with DATA-006), 386, 429, 474, 486, 493 and 495.
  4. Remove `"delete"` and `"clear"`. Needs-check: confirm no pre-1.0 release wrote these kinds into stores (search `git log -S'"delete"' -- internal/output internal/history`). If any did, keep them only inside `isModerationKind` behind a `// legacy stored kinds` comment, with a test.
- Target: `internal/history/kinds.go`
- Depends on: none
- Skills: code-perfection, code-complete
- Initial-review ref: new

### DATA-008 — Persisted payload is the public output DTO; SQL json paths are coupled to public JSON tags

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/history/store.go:434`, `internal/history/store.go:460-468`, `internal/history/store.go:484-509`, `internal/history/redaction_migration.go:13-30`, `internal/history/search.go:29-32`, `internal/automation/records.go:32-69`
- Evidence:
  - `payload, e := json.Marshal(r)` where `r` is `automation.Record`, the public schema-v1 DTO (`store.go:434`).
  - SQL hard-codes its tags: `'$.author.id'`, `'$.author.login'`, `'$.reply.parent_id'`, `'$.target_user_id'`, `'$.text'`, `'$.reason'`, and `json_set(... '$.fragments' ... '$.system_text' ... '$.notice_parameters')` (`store.go:484-509`, `redaction_migration.go:13-30,47-58`, `search.go:29-32`).
  - `redact()` (`store.go:460-468`) and the `json_set` list (`store.go:505`, `redaction_migration.go:54`) are two copies of the "redactable fields" rule.
- Problem: the storage format is the published output contract. Renaming or versioning a public JSON field silently breaks moderation predicates, FTS indexing and stored-row redaction.
- Recommendation:
  1. Pin. Add `TestStoredPayloadJSONPathsExist`: marshal a fully populated `automation.Record` and assert, with SQLite `json_extract` on that blob, that every path in a table of the paths used by history SQL resolves non-NULL. The test fails if a tag changes.
  2. Centralize the paths in `internal/history/jsonpaths.go`: `const (pathAuthorID = "$.author.id"; pathAuthorLogin = "$.author.login"; pathReplyParent = "$.reply.parent_id"; pathReplyText = "$.reply.text"; pathTargetUserID = "$.target_user_id"; pathText = "$.text"; pathReason = "$.reason")`. Build SQL fragments from them.
  3. Define `var redactedFields = []struct{ path, sqlValue string }{{"$.text","''"},{"$.fragments","json('null')"},{"$.system_text","''"},{"$.notice_parameters","json('null')"}}` and `func redactionJSONSet() string`. Use it at `store.go:505` and `redaction_migration.go:54`. Add a test asserting that `redact()` clears exactly the Go fields that correspond to the table.
  4. Later, behind a new ADR that references ADR 0007/0008: introduce `type storedEvent struct` as the persisted schema with its own version, mapped to and from `automation.Record` in `history/sqlite/codec.go`. This lands together with a schema migration (DATA-003).
- Target: `internal/history/jsonpaths.go`; later `internal/history/sqlite/codec.go`
- Depends on: none (step 4 depends on DATA-003)
- Skills: architecture, code-complete
- Initial-review ref: PLAN.md §9 "Domain values contain no ... SQL"; ADR 0007 output contract

### DATA-009 — Row decoding, IN-list building and high-water SQL are each duplicated

- Severity: medium
- Category: duplication
- Effort: S
- Locations: `internal/history/query.go:133-152`, `internal/history/query.go:186-197`, `internal/history/search.go:65-82`, `internal/history/store.go:342-358`, `internal/history/query.go:91-98`, `internal/history/search.go:50-55`, `internal/history/store.go:283`, `internal/history/store.go:293`, `internal/history/coverage.go:87`
- Evidence:
  - The sequence "Unmarshal payload; restore Sequence; `Source="history"`; `protectDecoded`; Cursor" has four copies: `read` (`query.go:136-151`), `Refresh` (`query.go:186-194`), `Search` (`search.go:72-80`) and `AppendBatch` (`store.go:348-357`; this copy skips `protectDecoded` and `Source`).
  - `Refresh` calls `redact(&r)` again (`query.go:195-197`) after `protectDecoded`, which already redacts when `deleted` (`redaction_migration.go:68-76`).
  - The IN-clause builder `marks[i] = "?"` is copied (`query.go:92-97`, `search.go:50-55`).
  - `COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0)` appears 3 times (`store.go:283,293`, `coverage.go:87`).
- Problem: a change to the decoding contract (for example a newly protected field) needs four edits. The redundant redact hides which call is authoritative.
- Recommendation:
  1. Pin with the existing Refresh/Search/read tests in `store_test.go` and `redaction_migration_test.go`.
  2. Add `internal/history/rows.go` with `func (s *Store) decodeEvent(seq int64, payload []byte, deleted, replyDeleted bool) (automation.Record, error)`. Use it in `read`, `Refresh` and `Search`. In `AppendBatch`, use it with `deleted` taken from the stored row: change that query to `SELECT payload, deleted FROM events WHERE seq=?`. This is the one behavioral nuance; assert it with the redaction test. Then delete `query.go:195-197`.
  3. Add `func inList(column string, values []string) (string, []any)` and use it in `read` and `Search`.
  4. Add `const highWaterExpr = "COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0)"` and `func (s *Store) waterMarks(ctx) (low, high int64, err error)`. Use them in `ParseCursor`, `HighWater` and `Status`.
- Target: `internal/history/rows.go`
- Depends on: none
- Skills: code-perfection
- Initial-review ref: new

### DATA-010 — Cursor codec (ADR 0008) is bound to a live Store; checkpoint file I/O is misplaced in retention.go

- Severity: medium
- Category: ddd
- Effort: S
- Locations: `internal/history/store.go:266-290`, `internal/history/retention.go:162-233`, `internal/cli/consume_history.go:86-113`, `internal/cli/consume_history.go:283`
- Evidence:
  - `Store.Cursor` base64-encodes `s.uuid + ":" + seq` (`store.go:266-268`).
  - `ParseCursor` decodes and validates, then queries the low/high water marks (`store.go:269-290`).
  - Callers validate a position by round-tripping through a string: `store.ParseCursor(ctx, store.Cursor(cp.Position))` (`consume_history.go:91`) and `store.ParseCursor(ctx, store.Cursor(position))` (`consume_history.go:283`).
  - `Checkpoint`, `ReadCheckpoint` and `WriteCheckpoint` (`retention.go:162-233`) implement the CLI `--cursor-file` format. Only `consume_history.go:86,113` call them.
- Problem: the opaque cursor is a domain value (ADR 0008: store UUID and sequence, not portable), yet it is reachable only through a live `*Store`, so it cannot be unit-tested or reused by a fake. Checkpoint persistence has nothing to do with retention.
- Recommendation:
  1. Pin. Add a golden test for `Cursor` output (uuid of zeros, seq 42) plus `ParseCursor` rejection cases: bad base64, wrong uuid, negative seq, seq > high, seq <= low_water.
  2. Create `internal/history/cursor.go` with `type Position struct{ Store string; Seq int64 }`, `func (p Position) String() string` (identical encoding) and `func DecodeCursor(s, store string) (Position, error)`, which returns `ErrCursorExpired`. Both are pure.
  3. Add `(s *Store) ValidatePosition(ctx, seq int64) error` for the low/high check, and replace the two round-trips in `consume_history.go` with it. Keep `Store.Cursor`/`ParseCursor` as thin wrappers.
  4. Move `Checkpoint`, `ReadCheckpoint` and `WriteCheckpoint` to `internal/history/checkpoint.go`, or to `internal/cli/cursor_file.go` if no other consumer appears. Implement them with `privatefs` (DATA-023), which also fixes the `ReadCheckpoint` symlink TOCTOU.
- Target: `internal/history/cursor.go`, `internal/history/checkpoint.go`
- Depends on: DATA-023 (step 4 only)
- Skills: code-complete, architecture
- Initial-review ref: ADR 0008; PLAN.md §5 Coverage and replay-follow

### DATA-012 — Query is a flag-laden stringly struct; TimeField is validated inconsistently; ChannelStarts with empty Channels builds invalid SQL

- Severity: medium
- Category: smell
- Effort: S
- Locations: `internal/history/store.go:38-45`, `internal/history/query.go:83-88`, `internal/history/query.go:99-106`, `internal/history/coverage.go:248-251`
- Evidence:
  - `TimeField string` accepts `""`, `"event"` or `"received"`. `read` rejects anything else (`query.go:84-88`). `CheckRetention` maps any non-`"received"` value to `event_at` without an error (`coverage.go:248-251`).
  - `AllEvents, AllowPartial bool` are flag fields. `ChannelStarts map[string]int64` is internal resume state exported on the public selection type.
  - When `len(q.ChannelStarts) > 0` and `q.Channels` is empty, `read` appends `"(" + "" + ")"`, which is a SQL syntax error (`query.go:99-106`). Today's only setter, `app/history_chat.go:55-56`, always passes channels.
- Problem: Primitive Obsession and inconsistent boundary validation. A latent invalid-SQL path is reachable by any new caller.
- Recommendation:
  1. Pin. Add one test asserting that `read` with `ChannelStarts` set and `Channels` empty returns a validation error (not a SQLite syntax error), and one asserting that `CheckRetention` with `TimeField: "bogus"` errors.
  2. Introduce `type TimeField uint8` with `TimeEvent` (zero value) and `TimeReceived`, `func ParseTimeField(string) (TimeField, error)` called at the CLI boundary (`internal/cli/data_options.go`), and an unexported `func (f TimeField) column() string`.
  3. Add `func (q Query) Validate() error` and call it at the top of `read`, `TailBoundary` and `CheckRetention`. It rejects `ChannelStarts` without `Channels`, `Last < 0`, and `Until` before `Since`.
  4. Optional follow-up: split the type into `Selection{Channels, Since, Until, Field}` and `ReadPolicy{AllEvents, AllowPartial}`, and set `ChannelStarts` only through `q.WithStarts(map[string]int64) Query`.
- Target: `internal/history/query.go` (domain)
- Depends on: none
- Skills: code-complete, code-perfection
- Initial-review ref: PLAN.md §9 "Use typed options and validate at boundaries"

### DATA-013 — Hidden global clock and repeated magic time/size constants across history

- Severity: medium
- Category: smell
- Effort: S
- Locations: `internal/history/coverage.go:11`, `internal/history/coverage.go:109`, `internal/history/coverage.go:152`, `internal/history/coverage.go:182`, `internal/history/attachment.go:103-106`, `internal/history/lock_unix.go:46`, `internal/history/store.go:196`, `internal/history/retention.go:97-110`, `internal/history/query.go:165`, `internal/history/store.go:143`
- Evidence:
  - `func nowUTC() time.Time { return time.Now().UTC() }` (`coverage.go:11`) is used by `Snapshot`, `TailBoundary`, `Status`, `CheckCoverage` and `Prune`.
  - The heartbeat freshness window `15*time.Second` is written 3 times (`coverage.go:109,152,182`).
  - The 4 MiB reserve is written 3 times: `4*1024*1024` (`lock_unix.go:46`), `journal_size_limit=4194304` (`store.go:196`) and `bytes-r.MaxBytes <= 4*1024*1024` (`retention.go:106`).
  - Unnamed literals: `pass < 64` and `LIMIT 1024` (`retention.go:97,110`), page limit `1024` (`query.go:165`), open timeout `10*time.Second` (`store.go:143`). `time.Unix(0, x).UTC()` repeats about 10 times.
- Problem: there is no Clock seam (PLAN §9 lists `Clock` as a port), so coverage tests depend on wall time. The constants are coupled but the code does not say so: freshness must exceed the heartbeat interval, and the WAL limit must equal the reserve.
- Recommendation:
  1. Add `internal/history/policy.go` with `const (HeartbeatInterval = 2 * time.Second; HeartbeatFreshness = 15 * time.Second; MaintenanceReserveBytes = 4 << 20; reclaimPassLimit = 64; reclaimPageRows = 1024; MaxPageSize = 1024; openTimeout = 10 * time.Second)`. Add a test asserting `HeartbeatFreshness >= 3*HeartbeatInterval`.
  2. Add a `now func() time.Time` field on `Store`, defaulting to `func() time.Time { return time.Now().UTC() }` and set through an unexported test helper. Replace `nowUTC()` everywhere. Introduce a `Clock` interface only when a second consumer needs one (YAGNI).
  3. Add `func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }` and use it at every conversion.
  4. Build the pragma with `fmt.Sprintf("PRAGMA journal_size_limit=%d;", MaintenanceReserveBytes)`.
- Target: `internal/history/policy.go`
- Depends on: none
- Skills: code-complete, code-perfection, legacy-seams
- Initial-review ref: PLAN.md §9 Ports table (`Clock`, PLAN.md:711)

### DATA-014 — Prune is a 104-line routine combining planning, policy update, row deletion and space reclamation

- Severity: medium
- Category: smell
- Effort: M
- Locations: `internal/history/retention.go:28-131`, `internal/history/retention.go:132-148`
- Evidence:
  - Planning queries run outside the writer mutex (29-60).
  - The dry-run return follows (61-63), then the writer check and a transaction with 5 statements (64-95), then a 64-pass checkpoint/vacuum/delete loop with its own transactions (97-130).
  - `UPDATE store_policy` (74) persists the policy as a side effect of pruning.
  - `twi record` calls `Prune` every 5 s (`internal/cli/record.go:163`).
- Problem: one Long Method with three responsibilities (retention planning, transactional apply, SQLite physical reclamation) and a hidden policy write. The plan is computed before the lock, so `Through` can be stale when applied. Needs-check: this is probably benign, because seq is monotonic and a stale plan only under-deletes.
- Recommendation:
  1. Pin with the existing prune tests, plus a test that `Prune(dry=true)` output is identical before and after the refactor for a fixed store.
  2. Extract `func (s *Store) planPrune(ctx, r Retention) (PruneResult, int64 /*cutoff*/, error)` (29-60), `func (s *Store) applyRetention(ctx, r Retention, cutoff, through int64) error` (68-95) and `func (s *Store) reclaimSpace(ctx, maxBytes int64, out *PruneResult) error` (96-130).
  3. Move `UPDATE store_policy` into `func (s *Store) SetPolicy(ctx context.Context, tx *sql.Tx, r Retention) error`, still called from `applyRetention`, so behavior is unchanged.
  4. `Prune` then reads: validate → plan → dry? return → lock → apply → reclaim.
- Target: `internal/history/retention.go` (later `sqlite/retention.go`)
- Depends on: DATA-013
- Skills: code-complete, code-perfection, refactoring-guru
- Initial-review ref: PLAN.md §8 retention/max-bytes

### DATA-015 — Output DTOs (history_status, history_prune) are defined in the store package; Status is an 85-line mixed routine

- Severity: medium
- Category: boundary
- Effort: S
- Locations: `internal/history/coverage.go:30-46`, `internal/history/coverage.go:64-148`, `internal/history/retention.go:19-26`, `internal/cli/history.go:79`
- Evidence:
  - `type Status struct{ Type string \`json:"type"\`; SchemaVersion int \`json:"schema_version"\` ... }`, built as `Status{SchemaVersion: 1, Type: "history_status", ...}` (`coverage.go:30-46,65`).
  - `PruneResult{SchemaVersion: 1, Type: "history_prune"}` (`retention.go:19-26,29`).
  - `Status` checks file privacy (66-73), reads the policy (74-81), sizes files (82-86), reads water marks (87-90), scans 1024 captures (91-116), scans 1024 gaps (117-140) and counts both tables (141-146).
  - Row cleanup is inconsistent: manual `rows.Close()` at 100 and 113, then `defer rows.Close()` at 121 plus an extra `rows.Close()` at 140.
- Problem: the public JSON contract lives inside the persistence package, against PLAN §9's `internal/output/schema_v1.go`. `Status` is a Long Method with inconsistent cleanup.
- Recommendation:
  1. Pin. Add a golden JSON test of `twi history status --json` output in `internal/cli`, unless one exists (needs-check: `grep -n history_status internal/cli/*_test.go`).
  2. In `history`, rename the domain types to `StoreStatus` (no JSON tags, `RetentionAge time.Duration`) and `PruneReport`.
  3. Add `internal/output/history_status.go` with `HistoryStatusV1` and `HistoryPruneV1` carrying today's tags, plus `FromStoreStatus` and `FromPruneReport` mappers. Update `internal/cli/history.go` to encode the output types.
  4. Split `Status` into `privateFilesOK() bool`, `policy(ctx)`, `listCaptures(ctx, limit int) ([]Capture, bool, error)` and `listGaps(ctx, limit int) ([]Gap, bool, error)`. Each uses `defer rows.Close()` and computes truncation with `LIMIT limit+1`, replacing the separate count query.
- Target: `internal/output/history_status.go`, `internal/history/status.go`
- Depends on: none (can land before DATA-001 step 4)
- Skills: architecture, code-perfection
- Initial-review ref: PLAN.md §9 `internal/output/schema_v1.go`

### DATA-016 — Attachment holds its mutex across SQLite I/O, called synchronously from the chat ingestion goroutine

- Severity: medium
- Category: concurrency
- Effort: M
- Locations: `internal/history/attachment.go:64-86`, `internal/history/attachment.go:99`, `internal/history/attachment.go:210-285`, `internal/history/attachment.go:310-327`, `internal/app/service_chat.go:241,258,281,292,360`, `internal/app/live_chat.go:526,1176,1184`
- Evidence:
  - `Ready`, `AddGap`, `Lost`, `Loss` and `ChannelLost` each run `a.mu.Lock(); defer a.mu.Unlock()` and then call `store.BeginCapture`/`AddGap`/`EndCapture`/`EndChannelCapture`. These are SQLite writes on a `SetMaxOpenConns(1)` pool (`store.go:142`) shared with the run goroutine's `AppendBatch` transaction. `database/sql` blocks the caller until the single connection is free.
  - The callers are the chat event handlers (`service_chat.go:241` `Ready`, `:258` `Loss`, `:281` `Submit`, `:292` `Ready`, `:360` `ChannelLost`; `live_chat.go:1176,1184`). Ingestion therefore waits on disk I/O whenever a batch commit (with its moderation scans, DATA-034) is in flight.
  - `Submit`'s overflow path does a blocking `a.errors <- ErrAttachmentOverflow` while holding `a.mu` (`attachment.go:82`). Every other sender uses select/default (`attachment.go:182-185,301-304`). It is deadlock-free only by an unstated invariant: with `closed == false`, nothing has sent yet (run's defer sets `closed` under the lock before it sends) and the buffer has capacity 1.
  - `run(ctx, store *Store, session string)` duplicates the fields `a.store` and `a.session` (`attachment.go:58,99`).
- Problem: lock scope covers I/O, and capture-control writes run on the ingestion goroutine. PLAN §8 says a full recorder queue cannot block that loop. Control writes currently can.
- Recommendation:
  1. Pin. After DATA-001 step 3, add a `-race` test with a fake `history.Writer` whose `BeginCapture` blocks on a channel. Call `Ready` in one goroutine, then assert that `Submit` from another goroutine returns within 10 ms. It fails today.
  2. Route all store access through the run goroutine. Add `control chan func(history.Writer) error` (buffered, for example 16). `Ready`/`Lost`/`Loss`/`ChannelLost`/`AddGap` validate under `a.mu`, enqueue a closure with select/default, and on a full control queue fail the attachment the same way as on overflow. This makes the store single-owner, matching PLAN §8's independent health/control path. Fold this into the Recorder from DATA-004.
  3. Replace `attachment.go:82` with `select { case a.errors <- ErrAttachmentOverflow: default: }`.
  4. Drop the redundant `run` parameters and use `a.store` and `a.session`.
  5. Document goroutine ownership on `Attachment`: `run` owns the store and closes `errors` and `done`; `Close` is idempotent and waits for `done`.
- Target: recorder package from DATA-004 (`attachment.go` moves with it)
- Depends on: DATA-004, DATA-001 step 3
- Skills: performance-engineering, code-complete, golang-concurrency
- Initial-review ref: PLAN.md §8 "A full recorder queue cannot block that loop"; §9 resource ownership

### DATA-036 — The app's ChatRecorder port hides three optional capabilities behind anonymous interface assertions (new)

- Severity: medium
- Category: boundary
- Effort: S
- Locations: `internal/app/recording.go:13-18`, `internal/app/service_chat.go:230`, `internal/app/service_chat.go:255-258`, `internal/app/service_chat.go:357-360`, `internal/app/live_chat.go:523-526`, `internal/app/live_chat.go:1201`, `internal/history/attachment.go:263-306`
- Evidence:
  - `ChatRecorder` declares only `Submit`, `Errors`, `Ready` and `Lost` (`recording.go:13-18`).
  - The app discovers the rest at runtime: `c.recorder.(interface{ Fail(error) })` (`service_chat.go:230`, `live_chat.go:1201`), `c.recorder.(interface{ Loss(context.Context, time.Time, time.Time, uint64) error })` (`service_chat.go:255`, `live_chat.go:523`) and `c.recorder.(interface{ ChannelLost(context.Context, string, time.Time) error })` (`service_chat.go:357`).
  - The fallbacks change coverage semantics. Without `ChannelLost`, disabling one channel ends capture for all channels (`service_chat.go:363-365`). Without `Loss`, `captureLost` runs instead (`live_chat.go:530`).
- Problem: the writer-side contract is implicit. A renamed method on `*history.Attachment` compiles fine and silently switches the app to the coarser fallback, which changes recorded coverage. Liskov substitution for fakes is not checked.
- Recommendation:
  1. Pin. Add `var _ ChatRecorder = (*history.Attachment)(nil)` in a test file in `internal/app`, and table tests asserting that `ChannelLost` is called (not `Lost`) when one channel is disabled.
  2. Extend `ChatRecorder` with `Loss(ctx context.Context, start, end time.Time, lost uint64) error`, `ChannelLost(ctx context.Context, channel string, at time.Time) error` and `Fail(err error)`. All real implementations already have them (`attachment.go:265,289,310`). Update the test fakes in `internal/app/*_test.go` to implement them.
  3. Delete the 5 anonymous assertions and the fallback branches, or keep a fallback only where a fake genuinely lacks the method.
  4. When DATA-004 lands, make the recorder type satisfy `app.ChatRecorder` with a compile-time assertion in the composition package (`internal/cli`).
- Target: `internal/app/recording.go`, `internal/app/service_chat.go`, `internal/app/live_chat.go`
- Depends on: none
- Skills: api-and-interface-design, code-perfection
- Initial-review ref: PLAN.md §9 Ports, Liskov substitution

### DATA-019 — config/config.go mixes seven responsibilities in one 620-line file

- Severity: medium
- Category: god-file
- Effort: M
- Locations: `internal/config/config.go:1-620`
- Evidence:
  - Types and defaults: 31-102, 143-165.
  - Load pipeline: 104-141.
  - Paths: 167-181.
  - Writer: 183-292.
  - Display redaction: 294-331, 553-620.
  - Flat-file lexer: 333-395, 457-531.
  - Env and overrides: 397-455.
  - Scalar parsers: 533-551.
- Problem: Large File and Divergent Change. A lexer fix, a redaction-marker change and a new path all touch one file.
- Recommendation: behavior-preserving moves within package `config`, with no API change. Run `go test ./internal/config` after each move.
  1. `types.go`: `Config`, `TwitchConfig`, `FeatureConfig`, `DebugConfig`, `Overrides`, `Default`, `DefaultScrollbackLimit`, `AvatarModes`, `StreamStatusModes`, `EmoteAutocompleteModes`, `ResolveTheme` (moves out later, DATA-020).
  2. `load.go`: `Load`, `LoadEnvOnly`, `load`, `applyOverrides`, `applyKey`.
  3. `env.go`: `legacyEnvAliases`, `applyEnv`.
  4. `parse.go`: `applyFile`, `stripInlineComment`, `trimValue`, `trimQuotePair`, `splitList`, `splitListItems`, `parseInt`, `parseBool`, `normalizeChannels`, `quote`.
  5. `write.go`: `WriteNonSecretFile`, `writeFlatConfigUpdates`, `configLineKey`, `writeFilePrivate` (later `privatefs`, DATA-023), `keyValueSeparator`.
  6. `redact.go`: `redacted`, `redact`, `RedactDisplayValue`, `redactUnsafe`, `secretMarkers`, `containsSecretMarker`, `containsURLUserInfo`, `RedactedString`.
  7. `paths.go`: `DefaultPath`, `DefaultCacheDir` (later `internal/paths`, DATA-024).
  8. Split `config_test.go` to mirror these files (`parse_test.go`, `write_test.go`, `redact_test.go`, `load_test.go`), one move per commit.
- Target: `internal/config/{types,load,env,parse,write,redact,paths}.go`
- Depends on: none
- Skills: code-perfection, code-complete
- Initial-review ref: PLAN.md §10 A12

### DATA-020 — Config aggregate mixes credentials, shared runtime settings and UI-only preferences; config imports theme

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/config/config.go:13`, `internal/config/config.go:33-48`, `internal/config/config.go:50-89`, `internal/config/settings.go:107-151`, `internal/doctor/doctor.go:81`
- Evidence:
  - `TwitchConfig` carries `OAuthToken`, `RefreshToken` and `ClientSecret` (`config.go:41-48`) alongside UI fields `ThemeCustom theme.Palette`, `SidebarWidth` and `MessageLayout` (`config.go:50-82`).
  - `import "github.com/worxbend/twi/internal/theme"` (`config.go:13`). `func (c Config) ResolveTheme() theme.Palette` (`config.go:86-89`) is called from `internal/app/shell.go:515` and `internal/cli/cli.go:874`.
  - `theme.Palette` is 9 plain string fields (`internal/theme/palette.go:11-21`), so a config-local copy is trivial.
  - `config.Config` is passed whole into `doctor.RunWithOptions` (`doctor.go:81`).
  - PLAN A12 ("UI imports in shared config") is open.
- Problem: one aggregate spans three bounded contexts: Identity/Auth (secrets), Chat runtime (channels, scrollback, debug) and Presentation (theme, layout). Headless commands receive secrets and UI settings they never use, and the shared config package depends on a presentation package.
- Recommendation:
  1. Pin with `TestLoadPrecedence` (`config_test.go:16`), `TestEverySettingRoundTripsThroughAFile` and `TestEverySettingReadsItsEnvironmentVariable` (`settings_test.go:59,95`).
  2. Move `ResolveTheme` to `internal/theme` as `func Resolve(name string, custom Palette) Palette` (it wraps `theme.ResolvePalette`). Update the 2 callers.
  3. Replace `ThemeCustom theme.Palette` with a config-local `type ThemeColors struct{ Background, Foreground, Accent, Muted, Border, Surface, Warning, Error, Success string }`, converted at the UI boundary by `theme.Palette(cfg.Features.ThemeCustom)`. That is a struct conversion, valid because the fields are identical. Drop the `theme` import from config: `theme.DefaultThemeName` in `Default()` becomes a config const, plus a test asserting it equals `theme.DefaultThemeName`. Add `internal/config/boundary_test.go` asserting that config imports neither `internal/theme` nor `internal/render`.
  4. Group the fields in one mechanical commit: `Config{ Path; Twitch TwitchConfig; Chat ChatSettings{DefaultChannels, ScrollbackLimit}; UI UISettings{EnableMouse, AvatarMode, AnimationMode, ThemeName, ThemeCustom, StreamStatusMode, EmoteAutocompleteMode, MessageLayout, BadgeMode, HighlightEmotes, FullUsername, SidebarWidth, ActivityWidth}; Debug DebugConfig }`. The settings-table closures absorb most edits. Use `gopls rename` and run the whole repo's tests.
  5. Optional, needs-check: split secrets into `TwitchSecrets{OAuthToken, RefreshToken, ClientSecret}` typed `auth.Secret`, so fmt and JSON redact by default. Check the impact on `applyCredentialRecord` (`internal/cli/cli.go:1163`) and every `cfg.Twitch.OAuthToken` consumer first.
- Target: `internal/config/types.go`, `internal/theme/resolve.go`
- Depends on: DATA-019
- Skills: architecture, code-complete, strategic-ddd
- Initial-review ref: PLAN.md §10 A12; §9 Operational principles

### DATA-021 — Feature modes are untyped strings with silent parse fallback; validation is deferred to doctor

- Severity: medium
- Category: error-handling
- Effort: M
- Locations: `internal/config/config.go:27-29`, `internal/config/config.go:533-547`, `internal/config/settings.go:88-101`, `internal/config/settings.go:184-203`, `internal/doctor/doctor.go:426-477`
- Evidence:
  - `parseInt` and `parseBool` return the fallback on error with no diagnostic (`config.go:533-547`). `enable_mouse = ture` silently keeps the default.
  - Mode settings accept any string: `apply: func(cfg *Config, v string) { cfg.Features.AvatarMode = v }` (`settings.go:94`).
  - The only validation is `doctor.unknownFeatureModes` (`doctor.go:453-477`), which runs only on `twi doctor`.
  - Malformed lines fail the load (`expected key = value`, `config.go:360`). Malformed values never do.
  - Import graph: `render` and `animation` do not import `config`, so config could import them, but that would deepen the UI dependency DATA-020 removes.
- Problem: a swallowed error plus Primitive Obsession. Invalid configuration surfaces nowhere at runtime. Validation belongs at the trust boundary (file and env), not in a diagnostics command.
- Recommendation:
  1. Pin. Add tests for `enable_mouse = ture`, `sidebar_width = abc` and `avatar_mode = bogus` asserting today's effective values (the fallback is kept).
  2. Add `type Diagnostic struct{ Key, Source, Value, Problem string }`, where Source is `"file:LINE"` or `"env:NAME"`. Change `setting.apply` to `func(cfg *Config, v string) error`: parse failures return an error and the fallback is still applied. `applyFile` and `applyEnv` collect diagnostics.
  3. Expose them additively as `func LoadWithDiagnostics(environ []string, o Overrides) (Config, []Diagnostic, error)`, and keep `Load` as a wrapper that drops the diagnostics.
  4. Validate modes without importing UI packages. Add a `validate func(string) error` field on `setting` for config-owned sets (`AvatarModes`, `StreamStatusModes`, `EmoteAutocompleteModes`). For UI-owned sets (layout, badge, animation, theme), add `func ValidateModes(cfg Config, legal map[string][]string) []Diagnostic`, called from composition (`internal/cli`) with `render.LayoutModes()` and the others.
  5. `doctor.featureModesCheck` consumes these diagnostics instead of `unknownFeatureModes` (DATA-031). Interactive startup prints one stderr warning line per diagnostic.
- Target: `internal/config/settings.go`, `internal/config/diagnostics.go`
- Depends on: DATA-019
- Skills: code-complete, code-perfection, clean-code-guard
- Initial-review ref: PLAN.md §10 A12 "validate new headless settings strictly"

### DATA-025 — storage/credentials.go is a 912-line god file spanning port, DTO, plan, file format, store, filesystem guard, error sanitizer and fakes

- Severity: medium
- Category: god-file
- Effort: M
- Locations: `internal/storage/credentials.go:1-912`
- Evidence:
  - `CredentialStore` port and `CredentialRecord` DTO: 47-103.
  - `CredentialFilePlan`/`CredentialMigration`: 105-213.
  - File format (`MarshalCredentialFile`, `ParseCredentialFile`, `credentialFileRecord`, time codecs): 212-240, 552-630.
  - `CredentialFileStore`: 244-413 plus `checkCredentialFile` at 632-647.
  - `MemoryCredentialStore` and `FailingCredentialStore` fakes: 415-550.
  - Filesystem guards and the atomic writer: 649-799.
  - Error type and sanitizer: 801-873.
  - Platform policy: 875-894.
  - Clone helpers: 896-912.
- Problem: Large File and Divergent Change. Fakes compile into the production binary.
- Recommendation: moves within package `storage`. Run `go test ./internal/storage ./internal/cli` after each.
  1. `record.go`: `CredentialStore`, `CredentialRecord`, `CredentialRecordFromLoginResult`, `Redactor`, `Clone`, `cloneCredentialScopes`, `cloneCredentialRecords`.
  2. `plan.go`: `CredentialFilePlan`, `CredentialMigration`, constants, `NewCredentialFilePlan`, `Validate`, `validateError`, `ValidateCredentialDirectoryMode`, `ValidateCredentialFileMode`, `credentialSpecialModeBits`, `DefaultCredentialFilePath`.
  3. `fileformat.go`: `credentialFileRecord`, `credentialFileTwitch`, `MarshalCredentialFile`, `ParseCredentialFile`, `credentialFileFromRecord`, `toRecord`, `formatCredentialTime`, `parseCredentialTime`, `maxCredentialFileBytes`.
  4. `filestore.go`: `CredentialFileStore`, the `New*` constructors, `Plan`, `Path`, `StoreLabel`, `StoreLocation`, `LoadCredentials`, `SaveCredentials`, `DeleteCredentials`, `checkCredentialFile`.
  5. `fsguard.go`: `validateCredentialDirectory`, `ensureCredentialDirectory`, `validateCredentialDirectoryInfo`, `validateCredentialReplacementTarget`, `validateCredentialFileInfo`, `writeCredentialFileAtomically`, `validateCredentialTempFile`, `syncCredentialDirectory`. These later collapse into `privatefs` calls (DATA-023).
  6. `errors.go`: the `Err*` vars, `credentialStoreError`, `credentialOperationError`, `credentialMalformedPayloadError`, `sanitizedCredentialMessage`, `credentialErrorMatches`.
  7. `platform.go`: `credentialFilePlatform` and `validate`.
  8. Fakes go to `storagetest` (DATA-026). Split `credentials_test.go` along the same lines.
- Target: `internal/storage/{record,plan,fileformat,filestore,fsguard,errors,platform}.go`
- Depends on: none
- Skills: code-perfection
- Initial-review ref: new

### DATA-029 — doctor.go holds all 16 checks, token formatting and redaction in one 664-line file with a hard-coded check list

- Severity: medium
- Category: god-file
- Effort: M
- Locations: `internal/doctor/doctor.go:81-114`, `internal/doctor/doctor.go:187-273`, `internal/doctor/doctor.go:1-664`
- Evidence:
  - `RunWithOptions` builds a literal slice of 16 calls with different parameter shapes, from `configPathCheck(cfg.Path, opts.ConfigLoadError)` to `streamStatusCheck(cfg)` (`doctor.go:90-107`).
  - `tokenValidationCheck` is 87 lines with closures (`warn` at 190 plus the capability/summary closures) and a status switch (187-273).
  - The same file holds:
    - token helpers (500-615);
    - terminal checks (286-321);
    - cache checks (323-407);
    - redaction (617-641).
- Problem: Large File. The check list is an implicit registry, and the token check's closures are hard to test per state.
- Recommendation:
  1. Pin. Keep `doctor_test.go` green. Add `TestReportCheckOrder`, asserting the ordered list of `Check.Name` values so that the registry refactor preserves output order.
  2. Add `doctor/registry.go` with `type checkEnv struct{ ctx context.Context; cfg config.Config; opts Options; vars map[string]string }`, `type checker func(checkEnv) Check` and an ordered `var checks = []checker{...}` of 16 adapters. `RunWithOptions` iterates over it and redacts.
  3. Split the files:
     - `doctor.go`: `Report`, `Check`, `Status`, `Options`, `Run`, `RunWithOptions`.
     - `checks_config.go`: `configPathCheck`, `usernameCheck`, `credentialCheck`, `channelsCheck`, `clientSecretCheck`, `featureModesCheck`, `unknownFeatureModes`, `streamStatusCheck`.
     - `checks_token.go`: `tokenValidationCheck` plus `token*` helpers, `refreshAvailabilityDetail`, `staleUsernameDetail`, `tokenCredentialsFromConfig`.
     - `checks_terminal.go`: `terminalCheck`, `colorCheck`, `mouseCheck`, `envMap`.
     - `checks_cache.go`: `cacheCheck`, `legacyAssetCacheCheck`, `directorySize`, `legacyAssetCacheDir`.
     - `checks_network.go`: `reachabilityCheck`, `ProbeTwitchIRCReachability`, `twitchIRCAddress`.
     - `redact.go`: `sensitiveRedactor`, `sensitiveValues`, `redactedMarker`.
  4. In `checks_token.go`, replace the closures with `type tokenReport struct{ v twitch.TokenValidationResult; cfg config.TwitchConfig }` and methods `identity()`, `capabilities()` and `detailed(lead string)`. Map each status to a small function.
- Target: `internal/doctor/{doctor,registry,checks_config,checks_token,checks_terminal,checks_cache,checks_network,redact}.go`
- Depends on: none
- Skills: code-perfection, code-complete
- Initial-review ref: new

### DATA-011 — SQL table aliases rewritten by strings.ReplaceAll on SQL fragments

- Severity: low
- Category: correctness
- Effort: S
- Locations: `internal/history/redaction_migration.go:13-30`
- Evidence:
  - `strings.ReplaceAll(effectiveDeletedSQL(), "e.", "parent.")` (line 27).
  - `strings.ReplaceAll(legacyNoticeIdentity, "e.", "erased.")` and `strings.ReplaceAll(effectiveDeletedSQL(), "e.", "erased.")` (line 28).
  - Verified today: none of the identifiers or literals in `effectiveDeletedSQL`/`legacyNoticeIdentity` (lines 13-21) contains the substring `e.` other than the alias. Aliases `t.`, `b.` and `cleared.` end in other letters, and JSON paths `$.author.id`, `$.target_user_id` and `$.reason` contain no `e.`. The output is correct, but only by coincidence.
  - Used by the v7 migration (`redaction_migration.go:54,58`) and legacy schema-6 reads (`protectedPayloadColumns`, `visibleMessageSQL`, `Refresh`).
- Problem: fragile textual metaprogramming on privacy-redaction SQL. A future alias such as `type.`, or a column ending in `e` before a dot, would be silently corrupted. Severity is low because the fragment serves only legacy schema 6 and the frozen v7 migration.
- Recommendation:
  1. Pin. Add a golden test asserting the exact strings returned by `replyRedactionSQL()` and `effectiveDeletedSQL()` today, so the refactor is byte-identical.
  2. Change the signatures to `effectiveDeletedSQL(alias string) string`, `legacyNoticeIdentitySQL(alias string) string` and `replyRedactionSQL(alias string) string`, built with `strings.NewReplacer("{a}", alias)` over templates that use an explicit `{a}.` placeholder, or with `fmt.Sprintf`.
  3. Replace the three `ReplaceAll` calls with direct calls (`"parent"`, `"erased"`), and pass `"e"` everywhere else.
  4. Move the fragments into `internal/history/redaction_sql.go`, separate from the v7 migration function.
- Target: `internal/history/redaction_sql.go`
- Depends on: none
- Skills: code-complete, code-perfection
- Initial-review ref: new

### DATA-017 — Writer capability is implicit (lock != nil); capture mutators lack the writer precondition

- Severity: low
- Category: correctness
- Effort: S
- Locations: `internal/history/store.go:31-37`, `internal/history/store.go:247-264`, `internal/history/store.go:314-316`, `internal/history/retention.go:64-66`, `internal/history/coverage.go:48-63`, `internal/history/coverage.go:269-272`
- Evidence:
  - `AppendBatch` checks `if s.lock == nil { return nil, errors.New("history opened read-only") }` (`store.go:314`), and `Prune` checks `if s.lock == nil` (`retention.go:64`).
  - `BeginCapture`, `Heartbeat`, `EndCapture`, `AddGap` and `EndChannelCapture` have no such check. On a reader (`mode=ro`) they fail with a raw SQLite read-only error.
  - `Close` sets `s.db = nil` without the mutex (`store.go:252-255`). No concurrent `Close` is reachable today: `Attachment` serializes through `a.closed`/`a.mu` before `store.Close` runs (`attachment.go:128-130,102`).
- Problem: a read-only `Store` exposes write methods with weaker, inconsistent failure behavior. PLAN §9 wants `HistoryWriter` "separate from read-only access".
- Recommendation:
  1. Pin. Add a test that calls each mutator on a store from `Open()` and asserts `errors.Is(err, ErrReadOnly)`.
  2. Add `var ErrReadOnly = errors.New("history opened read-only")` and `func (s *Store) requireWriter() error`, and call it at the top of every mutator. Keep the message text identical to `store.go:315`.
  3. Medium term (with DATA-001 step 4): `OpenReader` returns a type that exposes only read methods, and `OpenWriter` returns a type that embeds it and adds the mutators.
  4. Document that methods after `Close` are invalid. Add an `ErrClosed` guard only if a caller needs it (YAGNI).
- Target: `internal/history/store.go`
- Depends on: none
- Skills: code-complete, api-and-interface-design
- Initial-review ref: PLAN.md §9 Ports table: "HistoryWriter ... separate from read-only access"

### DATA-018 — Snapshot is a production API used only by tests and re-implements tail selection in Go

- Severity: low
- Category: smell
- Effort: S
- Locations: `internal/history/query.go:13-74`, `internal/history/query.go:119-123`
- Evidence:
  - `Snapshot(` has 7 call sites, all in tests: 6 in `internal/history/store_test.go` and 1 in `internal/history/redaction_migration_test.go`. There are no production callers.
  - With `q.Last > 0`, `read()` already ranks per channel with `row_number() OVER (PARTITION BY channel ORDER BY seq DESC)` (`query.go:121`). `Snapshot` re-filters in Go (28-38) and scans `keep` once per channel (44-57).
  - Production uses `TailBoundary` + `ReadThrough` (`cli/consume_history.go:136,223`; `app/history_chat.go:51`).
  - Correction to the original reviewer: `Store.Append` is not dead in practice. It is the test convenience used across `internal/history`, `internal/cli` and `internal/app` tests (more than 20 call sites). Keep it, or move it to a `historytest` helper, rather than deleting it.
- Problem: Speculative Generality. 62 lines of non-production logic duplicate the index-based path, and tests that use `Snapshot` do not cover the code users run.
- Recommendation:
  1. Rewrite the 7 `Snapshot` assertions to use `TailBoundary` + `ReadThrough`, or the `Replayer` from DATA-005 once it exists.
  2. Delete `Snapshot`.
  3. Keep `Append`. Optionally move it, after DATA-005, to `historytest.AppendOne(t, w history.Writer, r automation.Record) automation.Record`.
- Target: n/a (removal)
- Depends on: none (DATA-005 optional)
- Skills: code-perfection, code-simplification
- Initial-review ref: new

### DATA-022 — Settings registry repeats near-identical entries (nine theme_* rows, many string rows)

- Severity: low
- Category: duplication
- Effort: S
- Locations: `internal/config/settings.go:48-215`, `internal/config/settings.go:107-151`
- Evidence:
  - Each of `theme_background` … `theme_success` is a 4-line literal that differs only by field (`settings.go:107-151`).
  - Every string setting repeats `apply: func(cfg *Config, v string) { cfg.X = v }, format: func(cfg Config) string { return quoteTrimmed(cfg.X) }`, and every bool setting repeats the `parseBool`/`FormatBool` pair.
  - The table is 168 lines for 31 settings.
- Problem: a copy-paste slip (apply to one field, format another) compiles. The round-trip tests (`settings_test.go:59,95`) are the safety net.
- Recommendation:
  1. Pin with `TestSettingsTableIsWellFormed`, `TestSettingsEnvNamesFollowConvention`, `TestEverySettingRoundTripsThroughAFile` and `TestEverySettingReadsItsEnvironmentVariable` (`settings_test.go:13-137`).
  2. Add constructors `stringSetting(key string, field func(*Config) *string, opts ...settingOpt) setting`, `boolSetting(key string, field func(*Config) *bool, opts ...settingOpt) setting` and `intSetting(key string, field func(*Config) *int, normalize func(int) int, opts ...settingOpt) setting`. Derive `env` as `"TWI_" + strings.ToUpper(key)` with an `envName("TWI_DEBUG_LOG")` override. Add the options `secret()` (no format, redacted display), `persisted()` and `display(func(Config) string)`.
  3. Rewrite the table, for example `stringSetting("theme_accent", func(c *Config) *string { return &c.Features.ThemeCustom.Accent }, persisted())`.
  4. Do this after DATA-021 if `apply` gains an error return, so the constructors are written once.
- Target: `internal/config/settings.go`
- Depends on: DATA-021 (ordering only)
- Skills: code-perfection
- Initial-review ref: PLAN.md §9 "Retain the settings registry"

### DATA-024 — Platform path resolution scattered across history, config and storage with different conventions

- Severity: low
- Category: boundary
- Effort: S
- Locations: `internal/history/store.go:47-57`, `internal/config/config.go:167-181`, `internal/storage/credentials.go:129-137`, `internal/storage/accounts.go:26-32`, `internal/cli/debug.go:51`
- Evidence:
  - `history.DefaultPath` reads `os.Getenv("XDG_STATE_HOME")` with a manual `~/.local/state` fallback (`store.go:47-57`).
  - `config.DefaultPath`/`DefaultCacheDir` use `os.UserConfigDir`/`os.UserCacheDir` (`config.go:167-181`).
  - `storage.DefaultCredentialFilePath` uses `os.UserConfigDir` again (`credentials.go:129-137`). `namedAccountDirectory` derives from the credential path (`accounts.go:26-32`).
  - `DefaultCacheDir` is consumed only by `cli/debug.go:51` and doctor (`doctor.go:326,402`).
- Problem: Shotgun Surgery for any layout change (for example a `TWI_HOME` override for containers, PLAN A22), and the env conventions are inconsistent.
- Recommendation:
  1. Create `internal/paths` with `ConfigFile()`, `CacheDir()`, `StateDir()` (the XDG_STATE_HOME logic moved from history), `HistoryDB()`, `CredentialFile()` and `AccountsDir()`. Each is a pure function of a `type Env struct{ Getenv func(string) string; UserHomeDir, UserConfigDir, UserCacheDir func() (string, error) }`, with `paths.System()` as the default.
  2. Turn the old functions into one-line delegations and keep their names. Migrate callers (`doctor`, `cli/debug.go`, CLI history options) in later commits.
  3. Pin with tests that set `XDG_*` env vars, mirroring `TestDefaultCacheDirUsesPlatformCacheDir` (`config_test.go:465`).
- Target: `internal/paths/paths.go`
- Depends on: none
- Skills: code-complete
- Initial-review ref: PLAN.md §8 `$XDG_STATE_HOME/twi/history.sqlite3`

### DATA-026 — Test fakes MemoryCredentialStore and FailingCredentialStore are exported from a production file

- Severity: low
- Category: test
- Effort: S
- Locations: `internal/storage/credentials.go:415-550`
- Evidence:
  - `// MemoryCredentialStore is a stateful fake CredentialStore for tests.` (line 415).
  - The fakes are used only by `internal/storage/credentials_test.go`, `internal/cli/accounts_test.go`, `internal/cli/cli_test.go` and `internal/cli/login_device_test.go`.
- Problem: test-only code ships in the binary and widens the package API.
- Recommendation:
  1. Create `internal/storage/storagetest/memory.go`. Move `MemoryCredentialStore`, `NewMemoryCredentialStore`, `SetCredentials`, `SetErrors`, `SavedRecords`, `DeleteCount` and `FailingCredentialStore` there. They need `storage.CredentialRecord.Clone`, which is already exported.
  2. Update the imports in the 4 test files. `credentials_test.go` must become an external test package (`package storage_test`) for the parts that use the fake, to avoid an import cycle.
  3. Add `storagetest.RunCredentialStoreContract(t, factory func(t *testing.T) storage.CredentialStore)` and run it against `CredentialFileStore` (on `t.TempDir()` with a 0700 dir) and the memory fake.
- Target: `internal/storage/storagetest/memory.go`
- Depends on: DATA-025
- Skills: code-perfection, golang-testing
- Initial-review ref: PLAN.md §9 contract suites

### DATA-027 — CredentialFilePlan has single-valued fields and stale task-id comments; store description is exposed via ad-hoc assertions

- Severity: low
- Category: smell
- Effort: S
- Locations: `internal/storage/credentials.go:105-123`, `internal/storage/credentials.go:157-178`, `internal/storage/credentials.go:276-301`, `internal/cli/cli.go:1136-1161`
- Evidence:
  - `DirectoryMode`, `FileMode`, `FormatVersion` and `Migration` each admit exactly one value, because `Validate` rejects anything else (`credentials.go:159-178`). `CredentialMigrationExplicitOnly` is the only constant.
  - The comment `T009 defines explicit migration only; T010 owns any file I/O.` (line 116) refers to planning task ids.
  - The CLI discovers optional methods with anonymous assertions: `store.(interface{ Path() string })`, `interface{ StoreLabel() string }` and `interface{ StoreLocation() string }` (`cli.go:1137,1144,1154`).
- Problem: Speculative Generality, stale comments, and an implicit optional contract on the port.
- Recommendation:
  1. Reduce `CredentialFilePlan` to `{Path string}`. Keep the mode and version constants, validated by `ValidateCredentialDirectoryMode`/`ValidateCredentialFileMode` at use sites. Keep `Validate` for the path only.
  2. Delete `CredentialMigration` and the T009/T010 comment. State the explicit-only migration rule in the package doc (DATA-028).
  3. Declare `type CredentialStoreDescriber interface{ Path() string; StoreLabel() string; StoreLocation() string }` in the consumer (`internal/cli`), and replace the three anonymous assertions with one named assertion.
  4. Pin with the existing plan tests in `credentials_test.go`, adjusted to the reduced type.
- Target: `internal/storage/plan.go`, `internal/cli/cli.go`
- Depends on: DATA-025
- Skills: code-perfection
- Initial-review ref: new

### DATA-028 — storage package scope is muddled: stale asset-cache doc and doctor-only filesystem probes

- Severity: low
- Category: docs
- Effort: S
- Locations: `internal/storage/doc.go:1-8`, `internal/storage/filesystem.go:1-49`, `internal/doctor/doctor.go:137`, `internal/doctor/doctor.go:332`
- Evidence:
  - `doc.go` reads: `Package storage owns persistent cache and credential storage boundaries. Asset cache records use deterministic, URL-free paths ...`. No asset-cache code exists in `internal/storage`, and the image pipeline was removed (`doctor.go:338-345`, citing ADR 0003 as superseded).
  - `CheckReadableFile` and `ProbeWritableDir` (`filesystem.go:12-49`) are called only by doctor (`doctor.go:137,332`).
  - `ProbeWritableDir` reuses `CredentialDirectoryMode` for the cache directory (`filesystem.go:30`).
- Problem: the package's language is wrong. It is a credential store, but it claims to be a cache. Doctor probes leak into the credential context and borrow a credential constant.
- Recommendation:
  1. Rewrite `doc.go` to describe only credential persistence and named accounts, including the explicit-only migration rule (DATA-027).
  2. Move `CheckReadableFile` and `ProbeWritableDir` into `internal/doctor/probe.go` (unexported), or into `privatefs` (DATA-023), with an explicit `cacheDirMode fs.FileMode = 0o700`.
  3. Optional, needs agreement: rename the package to `internal/credstore` with a mechanical `gopls rename`.
- Target: `internal/storage/doc.go`, `internal/doctor/probe.go`
- Depends on: none
- Skills: architecture, code-perfection, documentation-and-adrs
- Initial-review ref: PLAN.md §10 A16

### DATA-030 — Doctor's documented read-only contract is broken by the cache write probe

- Severity: low
- Category: correctness
- Effort: S
- Locations: `internal/doctor/doctor.go:1-2`, `internal/doctor/doctor.go:323-336`, `internal/storage/filesystem.go:29-49`
- Evidence:
  - The package doc says `a read-only check of whether this machine is set up to run twi` (`doctor.go:1-2`). `legacyAssetCacheCheck` says deleting files "as a side effect of asking for a report would be a surprise" (`doctor.go:347-349`).
  - `cacheCheck` calls `storage.ProbeWritableDir`, which runs `os.MkdirAll(dir, CredentialDirectoryMode)` and creates and removes `.twi-doctor-write-test-*` (`filesystem.go:30-48`).
  - The only current writer to the cache dir is the default debug-log path (`cli/debug.go:51-55`).
- Problem: the side effect contradicts the stated contract. Doctor creates the cache directory tree even when nothing will ever use it.
- Recommendation:
  1. Pin. Add a test that runs `RunWithOptions` with `CacheDir` set to a non-existent subpath of `t.TempDir()` and asserts whether the directory exists afterwards. Assert today's behavior (it is created) first, then flip the assertion in the fix commit.
  2. Change `cacheCheck`:
     - If the directory is missing: report ok, "not created yet; created on first debug-log use", without creating it.
     - If it exists: check `unix.Access(dir, unix.W_OK)` (unix build file; on others, a mode/owner check), with no write.
  3. Alternatively keep the probe and change the package doc to "diagnostic; may create the cache directory". Pick one and make the code and docs agree.
- Target: `internal/doctor/checks_cache.go`
- Depends on: DATA-028
- Skills: code-complete
- Initial-review ref: new

### DATA-031 — Doctor duplicates knowledge owned by config: env var names, setting keys, env parsing, mode validation

- Severity: low
- Category: duplication
- Effort: S
- Locations: `internal/doctor/doctor.go:93-94`, `internal/doctor/doctor.go:488-495`, `internal/doctor/doctor.go:537`, `internal/doctor/doctor.go:643-652`, `internal/config/config.go:402-409`, `internal/config/config.go:418-425`
- Evidence:
  - Hard-coded strings in doctor:
    - `"live chat unavailable until TWI_TWITCH_OAUTH_TOKEN or TWITCH_ACCESS_TOKEN is set"` (93);
    - `TWI_TWITCH_REFRESH_TOKEN or TWITCH_REFRESH_TOKEN` (94);
    - `"twitch_client_id"`/`"twitch_oauth_token"` (489-492);
    - `Set TWI_TWITCH_CLIENT_SECRET` (537).
  - The owners: the settings table (`settings.go:50-79`) and `legacyEnvAliases` (`config.go:402-409`).
  - `envMap` (`doctor.go:643-652`) duplicates the env parsing loop in `applyEnv` (`config.go:419-425`), with different blank-value semantics: doctor keeps blanks, config skips them.
  - The duplicate `redactedMarker` (`doctor.go:43`) vs `redacted` (`config.go:17`) is documented as deliberate (`doctor.go:39-42`). It is not counted here.
- Problem: Shotgun Surgery. Renaming a setting or env var leaves stale advice in doctor output, and no test links the two.
- Recommendation:
  1. Export from config `func EnvNamesFor(key string) []string`, returning the modern name followed by the legacy alias. Add a reverse index from setting key to legacy alias next to `legacyEnvAliases`.
  2. Build the doctor details from it, for example `"live chat unavailable until " + strings.Join(config.EnvNamesFor("twitch_oauth_token"), " or ") + " is set"`.
  3. Add `TestDoctorNamesExistInConfig`, asserting that every key and env name doctor prints is known to config.
  4. Leave `envMap` alone (different semantics), but add a comment naming the difference.
  5. After DATA-021, `featureModesCheck` consumes config diagnostics instead of `unknownFeatureModes`.
- Target: `internal/config/env.go`, `internal/doctor/checks_config.go`
- Depends on: DATA-019
- Skills: code-perfection
- Initial-review ref: new

### DATA-032 — debuglog has a stale cross-reference and does not own its file-opening policy

- Severity: low
- Category: docs
- Effort: S
- Locations: `internal/debuglog/debuglog.go:223-232`, `internal/debuglog/doc.go:4`, `internal/config/config.go:599-603`, `internal/cli/debug.go:45-138`, `docs/architecture.md:63`
- Evidence:
  - The comment says "twi has three scanners of this shape -- this one, config.containsSecretMarker and storage.containsCredentialCacheMarker" (`debuglog.go:226-227`). `storage.containsCredentialCacheMarker` does not exist (grep across `internal`: no definition). `config.go:599` repeats the "three scanners" claim.
  - `debuglog/doc.go:4` lists "asset" diagnostics.
  - `docs/architecture.md:63` says "Debug-log files are opened through hardened helpers". Those helpers (`openDebugLogger`, `validateOpenedDebugLogFile`, `validateDebugLogPath`, `validateDebugLogFileInfo`, `debugLogOpenFileError`, `debugLogOperationError`, `safeDebugLogErrorDetail`) live in `internal/cli/debug.go:45-138`.
- Problem: stale docs mislead the "keep scanners separate" rationale (only two exist). The debug-log file policy sits in the CLI adapter, so any other entry point has to reach into `cli`.
- Recommendation:
  1. Fix both comments to name the two remaining scanners (`config.containsSecretMarker`, `debuglog.containsCredentialMarker`), and drop "asset" from `debuglog/doc.go`.
  2. Add `internal/debuglog/file.go` with `func OpenFile(path string) (io.WriteCloser, error)`, built on `privatefs` (DATA-023). Move the validate/error helpers from `cli/debug.go` there. `cli/debug.go` keeps flag wiring and the default-path choice. To avoid importing config, the redaction of paths in errors takes a `func(string) string` parameter, or keeps using `config.RedactDisplayValue` (debuglog may import config; check the import graph first).
  3. Pin by moving the CLI tests for symlink, group-readable and directory-path cases alongside the code.
- Target: `internal/debuglog/file.go`
- Depends on: DATA-023
- Skills: code-perfection, documentation-and-adrs
- Initial-review ref: PLAN.md §10 A16, A18

### DATA-035 — history.validateDirectory rejects a symlink in any ancestor directory, which may refuse legitimate paths (new, needs-check)

- Severity: low
- Category: correctness
- Effort: S
- Locations: `internal/history/files.go:34-58`, `internal/history/store.go:83-96`, `internal/history/coverage.go:66`, `scripts/release-dry-run.sh:25`, `.github/workflows/ci.yml:16`
- Evidence:
  - `for p := path; ; p = filepath.Dir(p) { i, e := os.Lstat(p) ... if i.Mode()&os.ModeSymlink != 0 || !i.IsDir() { return errors.New("history directory must not contain symlinks") } ... }` walks up to `/` (`files.go:35-46`).
  - The path is made absolute with `filepath.Abs` (`store.go:83`), which does not resolve symlinks.
  - Credential storage checks only the leaf directory (`credentials.go:649-655`).
  - Release targets include `darwin/amd64` and `darwin/arm64` (`scripts/release-dry-run.sh:25`). On macOS, `/var` and `/tmp` are symlinks to `/private/...`. CI runs only `ubuntu-latest` (`.github/workflows/ci.yml:16`), so this path is untested there.
  - Common user setups also symlink `~/.local` or `~/.local/state` through dotfile managers, and some immutable distros make `/home` a symlink.
- Problem: an ancestor symlink owned by root or by the user is not an attacker-controlled redirect. Rejecting it is stricter than the threat model needs and differs from the credential store. `twi history status` also reports `private_files=false` for such paths (`coverage.go:66`). Needs-check: reproduce with `XDG_STATE_HOME=/tmp/x twi record ...` on macOS, or with a symlinked `~/.local` on Linux.
- Recommendation:
  1. Pin. Add `TestOpenWriterThroughSymlinkedAncestor`: create `real/` and `link -> real` in `t.TempDir()`, then call `OpenWriter(link/sub/history.sqlite3)`. Assert today's rejection.
  2. Decide the policy in DATA-023's `privatefs.Policy.CheckAncestors`. Recommended: reject an ancestor symlink only when the symlink itself, or its parent directory, is writable by group/other or owned by a different non-root uid. Otherwise resolve with `filepath.EvalSymlinks` and validate the resolved leaf directory (owner, mode) plus the leaf file with `O_NOFOLLOW`.
  3. Flip the test to accept the benign case, and add a rejecting case for a symlink inside a group-writable directory.
  4. Document the rule in `docs/architecture.md` and ADR 0008 (storage section).
- Target: `internal/privatefs` (policy), `internal/history/files.go`
- Depends on: DATA-023
- Skills: security-and-hardening, code-complete
- Initial-review ref: PLAN.md §10 A18; §8 private storage

## Rejected

- DATA-033 — Taste with no maintenance gain. The config and debuglog marker lists are deliberately different. Each has a single consumer, and the comments explicitly say they must not be merged. The doctor comment cited as proof of auth ownership (`doctor.go:617-625`) is about the secret-value `auth.Redactor`, not marker scanners. Moving the literals into `internal/auth` adds a cross-package dependency without removing duplication. The only real defect, the stale "three scanners" comment, is covered by DATA-032.
