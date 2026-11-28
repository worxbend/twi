# Lane: cli

Scope: `cmd/twi`, `internal/cli`, `internal/runtimeapp`, `internal/runtimeauth`, `internal/producer`, `internal/chatservice`, `internal/automation`, `internal/output`.
Reviewed at commit `b7702a9` (branch `main`, clean tree). Adversarial verification pass over the first reviewer's findings: every kept finding was re-opened at the cited lines; wrong counts and line numbers are corrected below.

Gates run for this lane: `go vet` on every package in scope: clean. `go tool staticcheck` on every package in scope: clean. Tests were not run; this pass is read-only analysis. Everything below is structural or behavioral, not lint.

## Summary

1. Next action for an implementing agent: start with the pure moves (CLI-001 + CLI-029), then the exit-code type (CLI-004). They are behavior-preserving, unblock almost everything else, and are easy to verify with `go build ./... && go test ./internal/cli`.
2. `internal/cli` is a god package. It has 5394 non-test lines, 22 internal imports (`go list -f '{{.Imports}}' ./internal/cli`), and four jobs: (a) flag parsing and dispatch, (b) composition root (it constructs IRC, Helix and EventSub adapters directly), (c) application use cases (history replay `consumeHistory` 290 lines, capture recorder `runRecord` 198 lines, producer batch loop `runProduce` 218 lines, live consume loop `consumeLive` 147 lines), and (d) infrastructure adapters (debug-log secure file open, OAuth localhost callback server, browser launcher).
3. `cli.go` is 1394 lines with about 11 responsibilities. A `doc.go` with the package comment already exists, so after the split `cli.go` should be deleted, not kept as a docs file.
4. Main duplication: `runRecord` re-implements `history.Attachment`'s capture lifecycle and the TUI's chatservice-to-recorder mapping (`app/service_chat.go:236-285`), and the copies already disagree on gap semantics (CLI-009). Producer bootstrap duplicates Resolve/PermitRole/ack mapping (CLI-007). Channel-list parsing exists in four forms (CLI-032). The command list exists in four places, and the usage text omits `account` (CLI-016). There are five short-write writer wrappers (CLI-022).
5. Exit codes: about 200 numeric literals (grep heuristic), no type, four scattered classifiers (`dataErrorCode`, `historyCode`, `producer.AuthErrorCode`, `producerAuthErrorCode`). The PLAN section 7 / ADR 0007 table binds the automation commands (produce, consume, record, history). Interactive commands (chat, login, doctor, setup) are not formally bound, but the same `login` command returns different codes for the same failure depending on `--device` (CLI-004, CLI-021).
6. Correctness: (a) `chat --allow-send` on IRC with the default account resolves stored credentials twice, so the second resolution marks the saved token as "shadowed" and the acknowledged sender's `runtimeauth.Manager` gets no Reload/Persist (CLI-005, confirmed by code reading). (b) The legacy refresh-persist branch in `liveIRCConfig` cannot be reached because `RefreshOAuth` is always set (CLI-006). (c) NEW: `openBrowser` uses `exec.CommandContext` with the login context, so a real browser started through `$BROWSER` is killed when `twi login` returns (CLI-034).
7. Layering leaks: `producer` (domain) returns CLI exit codes and imports `runtimeauth` (CLI-013). `runtimeapp` ports return `helix` DTOs and the manager is finished through setters (CLI-025). `runtimeauth` holds its write lock across network I/O, borrows `sendquota`'s file lock, embeds CLI remediation text and imports `helix` for its default validator (CLI-026). `output.FromEvent` (the twitch-to-record anti-corruption mapping) lives in the encoder package and the TUI imports it (CLI-023). Gap reasons are untyped strings compared in three packages (`cli`, `app`, `history`) (CLI-015).
8. Runner: the per-invocation runner (A11) is done, but it is a 20-field service locator (17 function fields plus `account`, `setupInput`, `browserExitGracePeriod`) with a mutable `account` that is re-written from a TUI reconnect path (CLI-003).
9. Baseline status vs PLAN section 9/10: A11 per-invocation runner DONE (shape still a locator). A7 root context: mostly DONE; remaining gaps are `context.Background()` at `cli.go:805` and in every `logger.Log` call of browser login, plus `newLoginContext` built from `context.Background()` (`dependencies.go:100-102`) and re-tied with `context.AfterFunc` (`login.go:265-268`). A8 shared parse helpers: PARTIAL (three idioms, help on stdout in some commands and stderr in others; CLI-027). A1 headless reuse without the TUI: DONE via `chatservice`. A13 channel validation: PARTIAL (setup wizard still bypasses `twitch.ParseChannel`; CLI-032). NOT DONE: `internal/bootstrap`, `internal/chat` use cases, `run.go` command registry, split `output` encoders. PLAN explicitly says "do not move every file merely to match this tree", so the recommendations below extract only along real seams.
10. Tests: `cli_test.go` is 2678 lines with 67 tests, and 57 calls go through the test-only `Run` entry point. Split it in step with CLI-001 (CLI-029, CLI-030).
11. Recommended order: CLI-001 + CLI-029 (pure moves), CLI-033 and CLI-028 (mechanical hygiene), CLI-004 (exit-code type), CLI-005 / CLI-006 / CLI-034 (correctness and dead code), CLI-008 / CLI-007 / CLI-032 (dedup), CLI-003, CLI-016, CLI-027, CLI-020, CLI-002 (bootstrap), then CLI-009 / CLI-010 / CLI-011 / CLI-014 (extract use cases), then the remaining items as each area is touched.

## Findings

### CLI-001 — cli.go is a 1394-line god file with about 11 unrelated responsibilities

- Severity: high
- Category: god-file
- Effort: M
- Locations: `internal/cli/cli.go:32-80`, `internal/cli/cli.go:82-129`, `internal/cli/cli.go:131-284`, `internal/cli/cli.go:286-358`, `internal/cli/cli.go:360-480`, `internal/cli/cli.go:482-712`, `internal/cli/cli.go:714-814`, `internal/cli/cli.go:816-992`, `internal/cli/cli.go:994-1058`, `internal/cli/cli.go:1060-1277`, `internal/cli/cli.go:1279-1323`, `internal/cli/cli.go:1325-1394`, `internal/cli/login.go:433-602`, `internal/cli/doc.go:1-7`
- Evidence: One file holds: the usage text (32-80); IRC transport and refresh wiring `liveIRCTransportFactory`/`liveIRCConfig` (82-129); Helix timeouts, `twitchAPIConfigured`, `newHelixAdapter` and 10 Helix factories (140-284); `credentialLoadStatus` and `Run`/`RunContext` dispatch (286-358); chat flags, config load and mock chat (360-480); live chat session, identity and token validation (482-712); config flag helpers and `runConfig` (714-814); theme commands `runProfile*` and `validHexColor` (816-992); doctor (994-1058); credential resolution, refresh persistence and the doctor credential check (1060-1277); `channelFlags` (1279-1323); history and EventSub chat launch (1325-1394). It imports 13 internal packages (lines 17-29). `login.go` (602 lines) additionally mixes the login command with two infrastructure adapters: the localhost OAuth callback HTTP server `localLoginCallbackWaiter` (433-536) and the browser launcher `openBrowser` (544-593). `internal/cli/doc.go` already carries the package comment.
- Problem: Several stakeholders (auth, TUI launch, theming, diagnostics, Helix features) change this one file. Reviews and merges collide, and each concern can only be located by scrolling. The companion `cli_test.go` grew to 2678 lines for the same reason.
- Recommendation (pure moves inside package `cli`; no renames, no signature changes; run `go build ./... && go test ./internal/cli` after every step; commit per step):
  1. `commands.go`: `usage` const (32-80), `runner.Run` and `runner.RunContext` (297-358).
  2. `flags.go`: `configFlagUsage`, `addConfigFlag`, `parseConfigPathFlag`, `loadConfigOrReport`, `reportLoadConfigError` (714-755); `channelFlags` and `channelKeys` (1279-1323). Also move here `stringList`/`csvChannels` from `data_options.go:17-33`, `optionalTextFlag`/`optionalBoolFlag`/`enumFlag`/`newEnumFlag` from `setup.go:404-472`, and `rejectPositionalArgs` from `login.go:352-359`.
  3. `config_cmd.go`: `runConfig` (757-814).
  4. `profile_cmd.go`: `customProfileName`, `runProfile`, `runProfileList`, `runProfileShow`, `runProfileSet`, `validHexColor` (816-992).
  5. `doctor_cmd.go`: `runDoctorContext`, `printDoctorCheck`, `credentialLoadStatus.reportable`, `credentialFileDoctorCheck` (994-1058, 1245-1277).
  6. `credentials.go`: `credentialLoadStatus` (286-295), `applyStoredCredentials`, `refreshCapabilityWarning`, `credentialPrecedenceHint`, `credentialStorePath`/`Label`/`Location`, `applyCredentialRecord`, `credentialStoreUnavailableMsg` (1060-1184). Also `credentialStore` and `selectAccount` from `accounts.go:14-29`.
  7. `chat_cmd.go`: `chatOptions`, `parseChatFlags`, `chatConfig`, `runChatContext`, `runMockChatContext` (360-480).
  8. `chat_live.go`: `runLiveChatSessionContext`, `resolveLiveChatIdentityContext`, `validateLiveChatConfig`, `validateLiveChatToken`, `staleUsernameWarning`, `newTwitchSecretRedactor`, `liveTokenValidationError`, `liveTokenValidationDetail` (482-712).
  9. `chat_sources.go`: `runHistoryChat`, `runServiceChat` (1325-1394), plus `acknowledgedSender`, `newAcknowledgedSender`, `historySendingSource`, `serviceSendingSource`, `ircSendingSource` from `producer_bootstrap.go:100-153`.
  10. `irc_refresh.go`: `liveIRCTransportFactory`, `liveIRCConfig` (82-129), plus all of `runtime_auth.go`. `persistRefreshedIRCCredentials` and `refreshedCredentialRecord` (1186-1243) go here until CLI-006 deletes them.
  11. `helix_wiring.go`: Helix timeout consts, `twitchAPIConfigured`, `newHelixAdapter`, all `new*Lookup`/`new*Manager`/`newEmoteIndex`/`newStreamStatusResolver` (140-284), plus the body of the `newLiveClientOptionsWithHolder` closure from `dependencies.go:55-69` as a named `func newLiveClientOptions(cfg config.Config, holder *credentialHolder) app.ClientOptions`, assigned in `newRunner`. Move the orphaned doc comment at `cli.go:131-138` onto that function.
  12. `login_callback.go`: `loginCallbackWaiter` interface, `localLoginCallbackWaiter`, `newLocalLoginCallbackWaiter`, `Wait`, `Close`, `validateLocalLoginRedirectURI` (`login.go:76-80`, `433-536`). `login_browser.go`: `openBrowser` (`login.go:538-593`).
  13. Delete the now-empty `cli.go`. Target: no non-test file in `internal/cli` above about 300 lines, except `produce.go` and `consume_history.go` until CLI-010/CLI-011 land.
- Target: `internal/cli/{commands,flags,config_cmd,profile_cmd,doctor_cmd,credentials,chat_cmd,chat_live,chat_sources,irc_refresh,helix_wiring,login_callback,login_browser}.go`
- Depends on: none
- Skills: code-perfection, refactoring-guru, clean-code-guard
- Initial-review ref: PLAN.md section 9 target structure (run.go, chat.go, config.go); section 10 A10/A11

### CLI-002 — internal/cli is a god package: CLI adapter, composition root, use cases and adapters in one

- Severity: high
- Category: god-package
- Effort: L
- Locations: `internal/cli/live_data.go:18-61`, `internal/cli/eventsub_data.go:17-35`, `internal/cli/producer_bootstrap.go:23-202`, `internal/cli/dependencies.go:22-110`, `internal/cli/record.go:38-235`, `internal/cli/consume_history.go:26-315`, `internal/cli/cli.go:140-284`, `cmd/twi/main.go:40`
- Evidence: `go list -f '{{.Imports}}' ./internal/cli` lists 22 internal imports, including the concrete adapters `twitch/irc`, `twitch/helix`, `twitch/eventsub`, plus `app` (TUI), `history`, `producer`, `runtimeauth`, `runtimeapp`, `sendquota`, `theme`. Concrete construction happens here: `irc.NewClient` (`live_data.go:45`, `cli.go:91`), `eventsub.NewClient` (`eventsub_data.go:33`), `helix.NewSendChatClient`/`NewUsersClient`/`NewModeratedChannelsClient` (`producer_bootstrap.go:44-45`, `167`, `177`), `helix.NewAppTokenClient` (`producer_bootstrap.go:156`). Whole use cases live here too: history replay (`consume_history.go`), the capture recorder (`record.go`), the producer batch loop (`produce.go:213-430`). PLAN section 9 planned `internal/bootstrap` for construction and `internal/chat` for use cases, with CLI only parsing and dispatching. Neither exists. A model for an import-boundary test already exists: `internal/chatservice/boundary_test.go` (`TestRuntimeHasNoUIImports`).
- Problem: Dependency direction is inverted: the outermost adapter (CLI) owns orchestration and infrastructure. Use cases cannot be reused (for example by the TUI) or tested without CLI flag structs, every adapter change ripples into `cli`, and it is why the runner needs 20 seams (CLI-003).
- Recommendation (after CLI-001 and CLI-003):
  1. In `internal/cli/deps.go`, define the consumer-owned port struct `type Dependencies struct { OpenReader func(context.Context, ReaderRequest) (*chatservice.Service, error); OpenDelivery func(context.Context, DeliverySettings, ResolvedCredentials) (*producer.Service, error); CredentialStores credentialDeps; Login loginDeps; Doctor doctorDeps; Chat chatDeps }`. `ReaderRequest`/`DeliverySettings` come from CLI-020 and carry no flag types.
  2. Create `internal/bootstrap` with `func Dependencies() cli.Dependencies`. Move into it, one commit each: `helix_wiring.go` (as `bootstrap/helix.go`), `irc_refresh.go` + `runtime_auth.go` (as `bootstrap/irc.go`), `makeDataReader` + `headlessIRCConfig` + `eventsub_data.go` (as `bootstrap/reader.go`), `newProducerDelivery` + `newAppProducerDelivery` (as `bootstrap/producer.go`). `bootstrap` may import `cli`; `cli` must never import `bootstrap` (PLAN section 9 diagram: Main -> Boot, Main -> CLI).
  3. `cmd/twi/main.go:40` becomes `cli.New(bootstrap.Dependencies()).RunContext(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)`. Keep `cli.RunContext` as a thin wrapper for one commit if tests depend on it.
  4. Move the use cases out separately: CLI-009 (recorder), CLI-010 (history replay), CLI-011 (producer batch).
  5. Add `internal/cli/boundary_test.go` modeled on `internal/chatservice/boundary_test.go`: fail when any non-test file in `internal/cli` imports `/internal/twitch/irc`, `/internal/twitch/helix`, `/internal/twitch/eventsub`. Enable the assertion per adapter as each move lands.
  6. Pin first: `dependencies_test.go`, `send_transports_test.go`, `live_data_test.go`, `eventsub_data_test.go` must pass unchanged at every step (adjust only import paths).
- Target: `internal/bootstrap/{helix,irc,reader,producer}.go`; `internal/cli/deps.go`; `internal/cli/boundary_test.go`
- Depends on: CLI-001, CLI-003, CLI-020
- Skills: architecture, clean-code-guard, refactoring-guru
- Initial-review ref: PLAN.md section 9 Dependency direction and target structure (`internal/bootstrap`, `internal/chat`)

### CLI-009 — `twi record` re-implements the capture lifecycle that history.Attachment and the TUI already have, and the copies disagree

- Severity: high
- Category: ddd
- Effort: L
- Locations: `internal/cli/record.go:38-235`, `internal/cli/record.go:98-148`, `internal/cli/record.go:190-220`, `internal/history/attachment.go:35-60`, `internal/history/attachment.go:99-206`, `internal/history/attachment.go:245-285`, `internal/app/service_chat.go:236-285`, `internal/cli/cli.go:514-531`, `internal/cli/cli.go:1350-1368`
- Evidence: `runRecord` (198 lines; closure state `pending`, `ready`, `lastDurable`, `selected`) batches records (cap 100, 100ms ticker; `record.go:102`, `132`), heartbeats every 2s (98), writes `recorder_storage_failure` gaps (104-120), runs a 3s final flush and `EndCapture` (90-97, 134-141), and maps chatservice Ready/Gap/Failed/Received events onto store calls (173-231). `history.Attachment` (used by `chat --record-history`) implements the same lifecycle with the same constants: 100ms ticker, 2s heartbeat, batch cap 100, 3s end context (`attachment.go:103-107`, `125`, `131`). The TUI EventSub source already contains the chatservice-event-to-recorder mapping: Ready -> `recorder.Ready`, overflow Gap -> `Loss`, other Gap -> `Lost`, Received -> `output.FromEvent` + `Submit` (`app/service_chat.go:236-285`). The copies already diverge: (a) on a non-overflow gap, `record.go:197-210` writes an explicit `history.Gap` row for every selected channel with `Cause: e.Reason`, while the TUI path calls `Attachment.Lost` (`attachment.go:247-261`), which only ends the capture interval and writes no gap row; (b) on storage failure, `record.go:114` writes gaps only for ready channels, `attachment.go:167` for all selected channels; (c) upstream-overflow gaps: `record.go:197` iterates all `o.channels`, `Attachment.Loss` iterates only ready channels (`attachment.go:274`). `runRecord` adds only periodic `Prune` (161-164) and the startup prune (80-83). Separately, `runLiveChatSessionContext` (`cli.go:514-531`) and `runServiceChat` (`cli.go:1350-1368`) duplicate the "open attachment, defer close with exit 7, convert nil pointer to nil interface" block.
- Problem: ADR 0008 coverage rules exist three times in two layers and already produce different gap records for the same event depending on whether capture runs under `twi record` or `twi chat --record-history`. A coverage fix in one place does not reach the others, and the CLI owns a domain workflow it should only parse flags for.
- Recommendation:
  1. Pin first: characterization tests for `runRecord` using a fake `recordReader` (the seam exists: `dependencies.go:24`) emitting Ready, Received, Gap(`upstream_overflow`), Gap(`disconnected`), Failed, against a temp history DB; assert captures, gap rows and exit codes. Start from `container_recorder_test.go` and `history_crash_test.go`. Add the same event script against `app.ServiceChatSource` + `Attachment` and record today's (different) gap rows.
  2. Decide the canonical gap semantics with the history lane (needs-check against ADR 0008: whether a disconnect is represented by an explicit gap row, by a capture-interval end, or both). Write the decision into ADR 0008.
  3. Create `internal/capture` with `type Sink interface { Ready(ctx, channel string, at time.Time) error; Lost(ctx, at time.Time) error; Loss(ctx, start, end time.Time, lost uint64) error; Submit(automation.Record) error }` and `func Apply(ctx context.Context, sink Sink, transport string, e chatservice.Event, selected func(string) bool) error`. Move the switch from `app/service_chat.go:236-285` into it (state emission stays in `app`). `capture` imports `chatservice`, `history` stays free of `chatservice`.
  4. Give `history.Attachment` the missing recorder options: `type AttachmentOptions struct { Retention history.Retention; MaintenanceInterval time.Duration; SessionPrefix string }` and `OpenAttachmentWithOptions(ctx, path, channels, transport, opts)`, running `Prune` on the maintenance ticker inside `run`.
  5. Reduce `runRecord` to: parse flags, open reader, open attachment, `for e := range events { capture.Apply(...) }` plus terminal event handling, then map the error to an exit code (CLI-004). Delete the duplicated batching, heartbeat and gap code from `record.go`.
  6. Extract `openChatRecorder(ctx, path string, channels []string, transport string) (app.ChatRecorder, func() error, error)` in `chat_sources.go` and use it from both chat launch paths.
- Target: `internal/capture/apply.go`; `internal/history/attachment.go`; `internal/cli/record.go`
- Depends on: CLI-004, CLI-015
- Skills: architecture, refactoring-guru, clean-code-guard
- Initial-review ref: PLAN.md section 9 target `internal/chat/recorder.go`; ADR 0008

### CLI-010 — consumeHistory is a 290-line history-replay use case inside the CLI adapter

- Severity: high
- Category: god-type
- Effort: L
- Locations: `internal/cli/consume_history.go:26-315`, `internal/cli/consume_history.go:62-75`, `internal/cli/consume_history.go:78-114`, `internal/cli/consume_history.go:120-217`, `internal/cli/consume_history.go:243-314`, `internal/cli/consume_history.go:20-25`
- Evidence: One function with 5 params and closures `fail`, `checkpoint`, `emit` capturing `q`, `position`, `emitted`, `lastOutput` does all of: time-bound parsing (36-56), store open (57), selection fingerprint and selector key (62-75), cursor and checkpoint resume (78-108), retention and coverage checks (115-176), snapshot pagination (218-237), and a follow loop with an until boundary and health checks (243-314). Nesting reaches 5 levels in the follow loop. The two `json.Marshal` calls at 68 and 71 ignore errors; for these structs of strings and ints `json.Marshal` cannot fail, so this is acceptable, but the logic (fingerprint/selector key) is a domain rule of cursor validity (ADR 0008) hidden in an adapter.
- Problem: Coverage and cursor semantics live in an adapter function testable only through CLI flags. It exceeds every size and complexity ceiling (about 20-line target, cyclomatic complexity of 10 or less), and the TUI's `chat --history` cannot reuse it.
- Recommendation:
  1. Pin first: existing `consume_history_test.go`, plus table cases for resume-from-cursor-file, `--offset end`, `--last N` with tail warnings, future `--until` without `--follow` (exit 2), follow-then-until boundary, checkpoint fingerprint mismatch (exit 6).
  2. Move the fingerprint and selector key into `internal/history/cursor_key.go`: `func SelectionFingerprint(channels []string, timeField, events string) string` (sorts a copy, marshals, sha256 hex) and `func SelectorKey(since, until, offset string, last int) string`. Keep the exact JSON shapes so existing checkpoint files stay valid; add a test asserting the fingerprint of a fixed input equals today's value.
  3. Introduce in `internal/cli/history_replay.go`: `type historyReplay struct { store *history.Store; q history.Query; position, snapshotEnd int64; checkpoint func(int64) error; sink func(automation.Record) (exitCode, bool); opts replayOptions }` with methods `resolveStart(ctx) error`, `verifyCoverage(ctx, warn func(error)) error`, `replaySnapshot(ctx) (done bool, err error)`, `follow(ctx) error`. `replayOptions` holds only `follow, exit bool; until time.Time; count int; quiet bool`.
  4. Reduce `consumeHistory` to: parse time bounds, build the replay, run it, map the error to an exit code via CLI-004's classifier (absorbing `historyCode`).
  5. Once `historyReplay` no longer touches `dataOptions`/`consumeOptions`, move it to `internal/history/replay` (or `internal/chat/history.go` if CLI-002 creates `internal/chat`).
- Target: `internal/history/cursor_key.go`; `internal/cli/history_replay.go`, later `internal/history/replay`
- Depends on: CLI-004
- Skills: code-complete, refactoring-guru, code-perfection
- Initial-review ref: PLAN.md section 9 `internal/chat/history.go`; section 5 Coverage and replay-follow; ADR 0008

### CLI-014 — chatservice.Service.run is a 261-line god function with nested reconnect closures

- Severity: high
- Category: god-type
- Effort: L
- Locations: `internal/chatservice/service.go:132-392`, `internal/chatservice/service.go:154-167`, `internal/chatservice/service.go:184-197`, `internal/chatservice/service.go:199-268`, `internal/chatservice/service.go:269-391`, `internal/chatservice/service.go:155`, `internal/chatservice/service.go:308`
- Evidence: `run` (132-392) has 5 params and holds `ready`, `excluded`, `initialComplete`, `observed`, `retries`, `previous`, `lastLossCheck`, `deadline`, `client`, `session`, `upstream` as locals mutated by four closures: `emit`, `reportUnavailable` (154-167), `reportLoss` (184-197) and a 70-line `reconnect` (199-268). The main select (269-391) handles the deadline, validation, the loss ticker and upstream events with per-kind branches at nesting depth 6. Optional capabilities are discovered by anonymous interface assertions inline: `client.(interface{ UnavailableChannels() []string })` (155) and `client.(interface{ TerminalError() error })` (308).
- Problem: This is the most safety-critical loop in the headless runtime (readiness, gaps, reconnect budget, auth failure) and it cannot be unit-tested piecewise. Small edits risk regressions in coverage semantics both the CLI and the TUI rely on.
- Recommendation:
  1. Pin first: existing `service_test.go`, `session_test.go`, `live_validation_test.go`. Add table tests driving a fake `Reader` through connect, ready, disconnect, reconnect, auth failure, deadline-partial and overflow, asserting the exact emitted `Event` sequence (kind, channel, reason, lost).
  2. `internal/chatservice/run_state.go`: `type runState struct { ready, excluded map[string]bool; initialComplete, observed bool; retries int; loss lossCounter }` with `markReady(channel string) []Event`, `excludeUnready(reason string) []Event`, `resetForReconnect()`.
  3. `type lossCounter struct { previous uint64; lastCheck time.Time }` with `check(client Reader, now time.Time) (Event, bool)` replacing `reportLoss`.
  4. `internal/chatservice/reconnect.go`: `func (s *Service) reconnect(ctx context.Context, st *runState, deadline *time.Timer, initialDeadline time.Time) (*Session, bool)`.
  5. `func (s *Service) handleUpstream(st *runState, e twitch.Event) ([]Event, loopAction)` with `type loopAction int` (continue, reconnect, stop); `run` becomes a thin select loop of 40 lines or fewer.
  6. `internal/chatservice/capabilities.go`: named `unavailableReporter` and `terminalErrorReporter` interfaces replacing the anonymous assertions.
- Target: `internal/chatservice/{service.go,run_state.go,reconnect.go,capabilities.go}`
- Depends on: none
- Skills: code-complete, refactoring-guru, code-perfection
- Initial-review ref: PLAN.md section 10 A15; ADR 0010

### CLI-003 — runner is a 20-field service locator with mutable account state

- Severity: medium
- Category: god-type
- Effort: M
- Locations: `internal/cli/dependencies.go:22-43`, `internal/cli/dependencies.go:45-110`, `internal/cli/accounts.go:14-29`, `internal/cli/live_data.go:23`, `internal/cli/producer_bootstrap.go:126-136`, `internal/cli/cli.go:1369-1371`, `internal/cli/consume.go:36`, `internal/app/service_chat.go:98-104`, `internal/app/service_chat.go:175-194`
- Evidence: `runner` has 20 fields: 17 function-valued seams (`producerDelivery`, `recordReader`, `newNamedCredentialStore`, `newLiveChatClient`, `newLiveClientOptionsWithHolder`, `runLiveChat`, `newDoctorTokenValidator`, `newLiveTokenValidator`, `doctorReachabilityProbe`, `doctorCacheDir`, `buildDoctorReport`, `newCredentialStore`, `newLoginFlow`, `newDeviceLoginFlow`, `newLoginContext`, `newLoginCallbackWaiter`, `openLoginBrowser`) plus `account string`, `setupInput io.Reader`, `browserExitGracePeriod`. `selectAccount` mutates `r.account` (`accounts.go:21-29`); `credentialStore` and `applyStoredCredentials` read it implicitly (`accounts.go:14-19`, `cli.go:1071-1096`). `makeDataReader` calls `selectAccount` again (`live_data.go:23`). Seams are bypassed: `newAcknowledgedSender` calls `newProducerDelivery` directly instead of `r.producerDelivery` (`producer_bootstrap.go:131`); `runServiceChat` (`cli.go:1370`) and `runConsume` (`consume.go:36`) call `r.makeDataReader` instead of `r.recordReader`. The `runServiceChat` factory closure is invoked again on TUI reconnect (`app/service_chat.go:175-194` -> `start` -> `c.factory` at 104), so `r.account` is re-written from the TUI's goroutine while the process runs (same value; data race with any concurrent reader is needs-check under `go test -race`).
- Problem: A service locator (each command can reach every dependency) is the opposite of DIP. Temporal coupling: `applyStoredCredentials` returns different results depending on whether `selectAccount` ran earlier. Bypassed seams hide paths from tests (CLI-005 is one).
- Recommendation:
  1. Pin first: a test that runs `chat --allow-send --history <tmpdb>` with a fake delivery seam and asserts the seam is called. It fails today because `newAcknowledgedSender` bypasses `r.producerDelivery`.
  2. Split into per-command dependency structs in `internal/cli/deps.go`: `loginDeps{newFlow, newDeviceFlow, newContext, newCallbackWaiter, openBrowser, browserExitGracePeriod}`, `doctorDeps{tokenValidator, reachabilityProbe, cacheDir, buildReport}`, `chatDeps{newLiveChatClient, newLiveClientOptions, runTUI, liveTokenValidator}`, `dataDeps{openReader, openDelivery}`, `credentialDeps{defaultStore, namedStore}`. Embed them in `runner` during migration so call sites change one at a time.
  3. Replace mutable `r.account` with an explicit value: add `func (d credentialDeps) store(account string) (storage.CredentialStore, error)` and give `applyStoredCredentials` an `account string` parameter. `chatOptions`, `dataOptions`, `loginOptions` already carry the account. Keep `selectAccount` only as `validateAccount(name string) error` wrapping `storage.ValidateAccountName`. Delete the `runner.account` field.
  4. Route `newAcknowledgedSender` through `dataDeps.openDelivery`, and `runServiceChat`/`runConsume` through `dataDeps.openReader`; delete `recordReader` once all three use `openReader`.
- Target: `internal/cli/deps.go` (later `internal/bootstrap`)
- Depends on: CLI-001
- Skills: clean-code-guard, code-complete, refactoring-guru
- Initial-review ref: PLAN.md section 10 A11 (done: per-invocation runner; open: service-locator shape)

### CLI-004 — Exit codes are about 200 magic integers with scattered classifiers and inconsistent mappings

- Severity: medium
- Category: error-handling
- Effort: M
- Locations: `internal/cli/cli.go:443-446`, `internal/cli/cli.go:501-503`, `internal/cli/cli.go:556-560`, `internal/cli/cli.go:1342-1345`, `internal/cli/cli.go:1389-1392`, `internal/cli/produce.go:245-258`, `internal/cli/produce.go:487`, `internal/cli/live_data.go:82-95`, `internal/cli/consume_history.go:20-25`, `internal/producer/service.go:198-206`, `internal/cli/login.go:249-256`, `internal/cli/login_device.go:21-25`
- Evidence: A grep for numeric `return N`, `code = N`, `result = N`, `exit(N)`, `fail(N` finds about 230 hits across `internal/cli` (`cli.go` 69), of which roughly 200 are exit codes. No exit-code type or constants exist. Classifiers: `dataErrorCode` (`live_data.go:85`), `historyCode` (`consume_history.go:20`), `producer.AuthErrorCode` (`producer/service.go:198`), `producerAuthErrorCode` (`produce.go:487`, a one-line alias), `isAuthDataError` (`live_data.go:62`). The PLAN section 7 table and ADR 0007 bind the automation commands; for them the mapping is mostly consistent (config load failure -> 7 in produce `produce.go:248` and consume via `dataLocalError` `live_data.go:28`). Inconsistencies that matter: within `login`, an unavailable credential store gives 1 for browser login (`login.go:255`) and 7 for `--device` (`login_device.go:24`); a TUI run failure gives 1 on IRC (`cli.go:559`) but 7 on EventSub (`cli.go:1391`) and history (`cli.go:1344`); chat credential/token failures give 2 (`cli.go:501-503`), where the contract's meaning is 3; config load failure gives 1 in chat/doctor/login/setup (`cli.go:445`, `cli.go:1025`, `login.go:167`, `setup.go:134`) and 7 in data commands.
- Problem: The exit contract cannot be audited by reading code; each new branch picks a number by memory. Equivalent failures exit differently by flag or transport, so scripts branching on status (including `twi login --device` in provisioning scripts) cannot rely on it.
- Recommendation:
  1. Pin first: a table test over `RunContext` covering each failure class per command, asserting today's code (including the inconsistent ones). Update expected values only in step 5's behavior commit.
  2. Create `internal/cli/exitcode.go`: `type exitCode int` with `exitOK=0, exitInternal=1, exitUsage=2, exitAuth=3, exitUnavailable=4, exitRejected=5, exitCoverage=6, exitLocalIO=7, exitPartialBatch=8`; doc comments quote PLAN section 7. Runner methods keep returning `int` at the `RunContext` boundary (`int(code)`).
  3. Add `func classifyError(err error) exitCode`: `twitch.ErrAuthFailed` -> 3; `runtimeauth.ErrCredentialStore`, `dataLocalError`, `*os.PathError` -> 7; `history.ErrIncomplete`, `history.ErrCursorExpired`, `os.ErrNotExist` (history context) -> 6; else 4. Because `historyCode` maps unknown errors to 7 while `dataErrorCode` maps them to 4, keep two entry points: `classifyDataError` and `classifyHistoryError`, both in `exitcode.go`. Make the old functions one-line delegates, then inline them.
  4. Replace literals mechanically with the constants (same values, behavior-preserving commit).
  5. Separate behavior commit with a CHANGELOG entry: credential store unavailable -> 7 in both login flows; TUI run failure -> one code for all transports (recommend 1 = internal, since it is a UI failure, or document why 7); chat credential/token failure -> 3. Leave config-load-in-interactive-commands at 1 unless the owner decides otherwise; document the choice in `docs/automation.md`.
- Target: `internal/cli/exitcode.go`
- Depends on: none
- Skills: clean-code-guard, code-complete, code-perfection
- Initial-review ref: PLAN.md section 7 Exit status and signals; ADR 0007

### CLI-005 — `chat --allow-send` on IRC resolves stored credentials twice, so the sender loses refresh Reload/Persist

- Severity: medium
- Category: correctness
- Effort: S
- Locations: `internal/cli/cli.go:487`, `internal/cli/cli.go:538-544`, `internal/cli/producer_bootstrap.go:126-136`, `internal/cli/cli.go:1092-1105`, `internal/cli/runtime_auth.go:17-20`
- Evidence: `runLiveChatSessionContext` calls `r.applyStoredCredentials(ctx, &cfg)` (`cli.go:487`), which fills `cfg.Twitch.OAuthToken` from the saved record (`applyCredentialRecord`, `cli.go:1170-1172`). It then calls `r.newAcknowledgedSender(ctx, cfg)` (`cli.go:539`), which calls `applyStoredCredentials` again on that already-filled copy (`producer_bootstrap.go:127`). With the default store (`r.account == ""`) the clearing branch at `cli.go:1096-1101` is skipped, so `status.AccessTokenShadowed = record.AccessToken.Present() && strings.TrimSpace(cfg.Twitch.OAuthToken) != ""` (`cli.go:1103`) is true because the token came from the same record. `configureStoredRuntimeAuth` then returns early (`if status.Store == nil || !status.Present || status.AccessTokenShadowed { return }`, `runtime_auth.go:18`), so the sender's `runtimeauth.Manager` has no `Reload` or `Persist`. Named accounts are not affected (fields are cleared first), and `runHistoryChat`/`runServiceChat` pass a not-yet-resolved `cfg`, so they are not affected either. Verified by code reading; not reproduced at runtime.
- Problem: After a 401 the acknowledged sender refreshes without first reloading tokens the IRC side may have rotated, and never persists its own rotation. Whether this breaks a session depends on Twitch's refresh-token rotation for the client type (needs-check); at minimum the saved record and the sender diverge, and the shadowing flag is semantically wrong.
- Recommendation:
  1. Pin first (executable today): a unit test with a fake `newCredentialStore` returning a record with an access token; call `r.applyStoredCredentials(ctx, &cfg)` twice on the same `cfg` and assert the second status has `AccessTokenShadowed == false`. It fails today.
  2. Fix: change the signature to `newAcknowledgedSender(ctx context.Context, cfg config.Config, status credentialLoadStatus)`. `runLiveChatSessionContext` passes the status from its first resolution. `runHistoryChat` and `runServiceChat` call `applyStoredCredentials` themselves before calling it.
  3. Longer term (CLI-017): compute shadowing from the pre-resolution source (env/config values) instead of the mutated `cfg`, which makes resolution idempotent.
  4. Verify: `go test ./internal/cli -run 'AllowSend|StoredCredentials'`.
- Target: `internal/cli/chat_sources.go`, `internal/cli/chat_live.go`, `internal/cli/credentials.go`
- Depends on: none
- Skills: clean-code-guard, code-complete, doubt-driven-development
- Initial-review ref: new (relates to PLAN section 9 Authentication seam, A6)

### CLI-006 — Unreachable legacy refresh-persist path and two diverging credential persistence rules

- Severity: medium
- Category: smell
- Effort: S
- Locations: `internal/cli/cli.go:97-129`, `internal/cli/cli.go:1186-1243`, `internal/cli/runtime_auth.go:46-84`, `internal/cli/credential_holder.go:60-68`, `internal/twitch/irc/client.go:512`, `internal/twitch/irc/client.go:530`, `internal/twitch/irc/client.go:717-721`, `internal/twitch/irc/client.go:845-848`
- Evidence: `liveIRCConfig` always sets `RefreshOAuth` (`cli.go:103-109`), and so does `headlessIRCConfig` (`live_data.go:72`); these are the only two `irc.Config` constructions in production (`grep -rn "RefreshOAuth:" internal`). `oauthRefreshConfig.refresh` calls `RefreshOAuth` whenever it is set (`irc/client.go:846`), and `onOAuthRefresh` is called only from `persistOAuthRefresh` (`client.go:717-721`), which runs only after a successful refresh (`client.go:512`, `530`). So `refreshedByManager` is always true when `OnOAuthRefresh` runs, and the else branch (`cli.go:122-126`: `holder.applyRefresh` + `persistRefreshedIRCCredentials`) cannot run. `persistRefreshedIRCCredentials` and `refreshedCredentialRecord` (`cli.go:1186-1243`) are referenced only from that branch and from `cli_test.go:1538`, `1611`; `credentialHolder.configWithCurrentCredentials` (`credential_holder.go:60-68`) is referenced only from that branch. The live path (`configureStoredRuntimeAuth.Persist`, `runtime_auth.go:31-42`) saves only `AccessToken` and `RefreshToken`; the dead path also updated `Scopes`, `TokenType`, `ExpiresAt`, `UpdatedAt` and login/user-ID reconciliation. `sharedIRCRefresh` also calls `holder.applyRefresh` three times per refresh (Persist wrapper line 55, refresh line 72, callback line 76 of `runtime_auth.go`). The irc package's built-in HTTP refresh (`client.go:849-905`) is likewise unused in production.
- Problem: About 60 lines that look authoritative never run, the stateful `refreshedByManager` bool shared between two closures misleads readers, and the two persistence rules disagree about which record fields change on refresh (the saved `UpdatedAt` never moves today).
- Recommendation:
  1. Pin: `go test ./internal/cli ./internal/twitch/irc` green before and after; no new test is needed for deleting unreachable code.
  2. In `liveIRCConfig`, delete `refreshedByManager`, pass `refresh` directly as `RefreshOAuth` and `sharedCallback` as `OnOAuthRefresh`.
  3. Delete `persistRefreshedIRCCredentials`, `refreshedCredentialRecord`, `credentialHolder.configWithCurrentCredentials`, and tests `TestPersistRefreshedIRCCredentials*` in `cli_test.go`.
  4. In `sharedIRCRefresh`, keep a single `holder.applyRefresh` (in the Persist wrapper, which runs inside the account lock) and drop the two redundant calls; keep the persistence-error hand-off.
  5. Behavior decision, separate commit: whether runtime refresh should also stamp `UpdatedAt`/`ExpiresAt`. If yes, add `func (r CredentialRecord) WithRefreshedTokens(access, refresh auth.Secret, at time.Time) CredentialRecord` to `internal/storage` and use it in `configureStoredRuntimeAuth.Persist`.
  6. Cross-lane (irc lane): once both call sites keep supplying `RefreshOAuth`, delete the irc built-in HTTP refresh or make `RefreshOAuth` required.
- Target: `internal/cli/irc_refresh.go`; optionally `internal/storage/credential_record.go`
- Depends on: CLI-001
- Skills: clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 10 A6 (refresh ownership moved to runtimeauth; leftovers remain)

### CLI-034 — openBrowser kills a browser started via $BROWSER when twi login returns (NEW)

- Severity: medium
- Category: correctness
- Effort: S
- Locations: `internal/cli/login.go:544-593`, `internal/cli/login.go:565-582`, `internal/cli/login.go:265-268`, `internal/cli/login.go:288`
- Evidence: `openBrowser` starts the candidate with `exec.CommandContext(ctx, path, candidate[1:]...)` (`login.go:565`) using the login context (`r.openLoginBrowser(ctx, ...)`, `login.go:288`; `ctx` from `r.newLoginContext` with `defer cancel()` at `login.go:265-268`). When the process is still running after `browserExitGracePeriod`, the code returns nil with the comment "Still running: it is a real browser holding the window open" (`login.go:577-579`). `exec.CommandContext` kills the process when the context is done (standard library contract, default `Cmd.Cancel` is `Process.Kill`), and the context is cancelled when `loginAndSaveCredentialsContext` returns. So with `BROWSER=firefox` (or chromium) and no running instance, the browser window the user just authorized in is SIGKILLed when login completes, times out or fails. For `xdg-open`/`open` it depends on whether the launcher exits immediately (needs-check per desktop environment).
- Problem: User-visible data loss risk (other tabs in a freshly started browser profile die with it) and a contradiction between the code comment and the behavior. Also a resource-ownership defect: the CLI kills a process it deliberately handed off.
- Recommendation:
  1. Pin first: a test with `BROWSER` pointing to a temp script that sleeps 5s and writes its PID; call `r.openBrowser(ctx, url)` with a short `browserExitGracePeriod`, cancel `ctx`, then assert the PID is still alive (`syscall.Kill(pid, 0) == nil`) and clean it up. Unix-only build tag.
  2. Fix: use `exec.Command` (no context) and start the browser in its own process group on Unix (`cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}` in a `login_browser_unix.go` file; no-op on other platforms). Keep the grace-period wait for early failure; after the grace period call `cmd.Process.Release()` instead of leaving a `Wait` goroutine.
  3. Keep honoring `ctx.Done()` only for the wait (stop waiting, do not kill).
- Target: `internal/cli/login_browser.go`, `internal/cli/login_browser_unix.go`
- Depends on: none (CLI-001 step 12 moves the file)
- Skills: clean-code-guard, code-complete, rust-linux-apps (resource ownership principle applied to Go)
- Initial-review ref: new

### CLI-007 — User and app producer bootstraps duplicate the Resolve, PermitRole, Send-ack and RetryPolicy code

- Severity: medium
- Category: duplication
- Effort: S
- Locations: `internal/cli/producer_bootstrap.go:40-43`, `internal/cli/producer_bootstrap.go:66-78`, `internal/cli/producer_bootstrap.go:90-95`, `internal/cli/producer_bootstrap.go:163-166`, `internal/cli/producer_bootstrap.go:180-200`
- Evidence: `newProducerDelivery` (23-98) and `newAppProducerDelivery` (155-202) both build `helix.ClientConfig{ClientID, OAuthTokenSource, RequestTimeout}` and set `RetryPolicy{Wait:false}` when `o.rate == "fail"` (40-43, 163-166). They have identical Resolve closures (`users.GetUsers`, `len != 1` -> "channel unavailable"; 66-75 and 180-189), identical PermitRole closures calling `sendquota.AcquireForRole` (76-78, 190-192), and the same `helix.SendChat` result -> `producer.Acknowledgement`/`DropReason` mapping (90-95, 193-199).
- Problem: One rule written twice: a fix to channel resolution, retry policy or drop-reason mapping must be applied in two places.
- Recommendation:
  1. Pin first: existing `produce_test.go` and `send_transports_test.go`; add a unit test for the drop-reason mapping helper from step 2.
  2. In `producer_bootstrap.go` (later `internal/bootstrap/producer.go`) extract: `func helixSendConfig(clientID string, token func() string, o producerOptions) helix.ClientConfig`; `func resolveBroadcasterID(users *helix.UsersClient) func(context.Context, string) (string, error)`; `func rolePermit(o producerOptions) func(context.Context, string, string, sendquota.Role) error`; `func helixAcknowledgement(result <helix send result type>) producer.Acknowledgement`. Read the exact return type of `(*helix.SendChatClient).Send` before writing the signature.
  3. Replace both call sites, then split the IRC branch of the user Send closure (80-89) into `func ircSend(sender *irc.Producer, timeout time.Duration) func(context.Context, producer.Request) (producer.Acknowledgement, int, error)`.
  4. After CLI-020 lands, switch the `producerOptions` parameter to `DeliverySettings`.
- Target: `internal/cli/producer_bootstrap.go` -> `internal/bootstrap/producer.go`
- Depends on: none
- Skills: clean-code-guard, refactoring-guru
- Initial-review ref: new

### CLI-011 — runProduce is a 218-line closure-driven batch loop with a synthetic-record hack

- Severity: medium
- Category: smell
- Effort: M
- Locations: `internal/cli/produce.go:213-430`, `internal/cli/produce.go:268-351`, `internal/cli/produce.go:363-428`, `internal/cli/produce.go:415-423`
- Evidence: `runProduce` does account selection, deadline, TTY check, pre-validation, config/credential load (245-258), batch state (`successes`, `firstFailure`, `index`, `outputOrStorageFailure`) with closure `exit` (270-284), per-record closure `process` (285-351) that builds receipts, renders JSONL or text and applies `--on-error`, and the file/stdin reader loop with a goroutine (363-428). An oversized record is reported by `process(make([]byte, maxProduceRecord+1))` (417): a synthetic 64 KiB+1 buffer of NUL bytes is fed through validation so a receipt gets emitted; the receipt then carries whatever `validateProducerInput` says about NUL bytes (or "invalid JSONL record" in jsonl mode), not "record exceeds 64 KiB", and line 419 bypasses `exit` precedence. File close is repeated at 387-389, 402-404, 409-414.
- Problem: Long method plus temporal coupling through four mutable counters shared by closures makes the PLAN section 7 precedence rule (7 > 8 > first failure) hard to verify, and the receipt for an oversized record reports the wrong reason.
- Recommendation:
  1. Pin first: table tests over `--message` and `--file` inputs asserting exit precedence (all ok 0, mixed 8, output failure 7, cancelled ctx 4, oversized line 2) and the oversized receipt's `drop_reason.code`/`message`, using a fake `producerDelivery` (scaffolding in `send_transports_test.go`, `produce_test.go`).
  2. `internal/cli/produce_batch.go`: `type produceBatch struct { successes, index int; firstFailure exitCode; localIOFailure bool }` with `func (b *produceBatch) record(outcome exitCode, onError string) (continueBatch bool)` and `func (b *produceBatch) exitCode(terminal exitCode) exitCode` implementing PLAN section 7 precedence in one place.
  3. `type receiptWriter struct { out io.Writer; format string }` with `func (w receiptWriter) write(index int, channel string, r automation.SendResult) error`.
  4. `func forEachProducerRecord(ctx context.Context, inputs []string, stdin io.Reader, delimiter string, fn func([]byte) bool) error`, owning open/close with a single `defer`.
  5. Replace the line-417 hack with `batch.recordInvalid(index+1, errors.New("input record exceeds 64 KiB"))`, which writes the invalid receipt directly. This changes the receipt message: behavior commit with CHANGELOG note.
- Target: `internal/cli/produce.go`, `internal/cli/produce_batch.go`
- Depends on: CLI-004
- Skills: code-complete, code-perfection, refactoring-guru
- Initial-review ref: PLAN.md section 6 Producer contract; section 7 precedence

### CLI-012 — Producer input validation duplicates producer.Service rules as bare magic numbers

- Severity: medium
- Category: duplication
- Effort: S
- Locations: `internal/cli/produce.go:170-183`, `internal/producer/service.go:82-93`, `internal/cli/produce.go:192-207`
- Evidence: The CLI checks `input.Action && utf8.RuneCountInString(input.Text) > 491`, `len(value) > 512 || textsafe.NeedsSanitizing(value)` and `producer.ValidateText` (`produce.go:173-182`). `producer.DeliverAction` repeats the 491, 512, `NeedsSanitizing` and `ValidateText` checks with different messages (`service.go:85-93`: "IRC action exceeds 491-character framed limit" vs CLI "IRC action exceeds 491 characters including required framing"). To parse one JSONL channel, the CLI builds a throwaway `dataOptions{..., connectTimeout: time.Second}` and calls `validateDataOptions` (192-196), then searches the allowlist with a manual loop that keeps iterating after a match (197-207).
- Problem: The same domain limits live in two layers as bare numbers with drifting messages; a change to the Twitch limit must be made twice.
- Recommendation:
  1. Pin first: `produce_test.go` cases for action length, reply length, control characters, allowlist miss; record today's messages.
  2. In `internal/producer/validate.go`: `const MaxActionRunes = 491`, `const MaxIdentifierBytes = 512`, `func ValidateMessage(text, reply string, action bool) error` (returns the producer's current error texts). `DeliverAction` calls it.
  3. `validateProducerInput` calls `producer.ValidateMessage`, and checks `ClientID` with `len(v) > producer.MaxIdentifierBytes || textsafe.NeedsSanitizing(v)`. If CLI messages change, do it in a behavior commit.
  4. Replace the `dataOptions` hack with `twitch.ParseChannel(input.Channel)` + `slices.Contains(channels, parsed.String())` (see CLI-032 for the shared channel helper).
- Target: `internal/producer/validate.go`; `internal/cli/produce.go`
- Depends on: none
- Skills: clean-code-guard, code-perfection
- Initial-review ref: new

### CLI-013 — producer domain service returns CLI exit codes, depends on runtimeauth and keeps a dead Permit port

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/producer/service.go:36-48`, `internal/producer/service.go:56-58`, `internal/producer/service.go:69-75`, `internal/producer/service.go:75-197`, `internal/producer/service.go:198-206`, `internal/cli/producer_bootstrap.go:111-124`
- Evidence: `Deliver`/`DeliverAction` return `(automation.SendResult, int)` where `int` is the CLI exit class (2, 3, 4, 5, 7), assembled inline (`fail(2, "invalid_input", ...)` at 83-92, `return receipt, 5` at 194). The doc comment says so: "a CLI-compatible outcome category" (69). `AuthErrorCode` imports `runtimeauth` only to map `ErrCredentialStore` to 7 (198-206). `Config` carries both `Permit` and `PermitRole` (45-46); production sets only `PermitRole` (`producer_bootstrap.go:76`, `190`); `Permit` is set only in tests (`producer/service_test.go:36`, `59`, `76`; `cli/send_transports_test.go:31`). `DeliverAction(..., action bool)` is a flag argument, `Deliver` wraps it with `false`. `DeliverAction` is 123 lines. The TUI adapter `acknowledgedSender.Send` interprets the CLI ints (`producer_bootstrap.go:111-124`).
- Problem: The domain speaks the CLI's language (process exit codes) instead of its own outcomes; the producer package depends on an application-layer package for one sentinel; two quota ports give two ways to do one thing (YAGNI).
- Recommendation:
  1. Pin: `producer/service_test.go` must pass at every step.
  2. `internal/producer/outcome.go`: `type Outcome int` with `OutcomeSent, OutcomeUnconfirmed, OutcomeInvalid, OutcomeAuthFailed, OutcomeUnavailable, OutcomeRejected, OutcomeLocalFailure` and `func (o Outcome) Failed() bool`. Return `(automation.SendResult, Outcome)`.
  3. Map `Outcome` -> `exitCode` in `internal/cli/exitcode.go` (CLI-004). `acknowledgedSender.Send` switches on `Outcome`.
  4. Replace `AuthErrorCode` with `func ClassifyAuthError(err error) Outcome` that checks only `twitch.ErrAuthFailed`; move the `runtimeauth.ErrCredentialStore` -> 7 rule into `cli.classifyError`. This removes `producer`'s import of `runtimeauth`. (Alternatively move `ErrCredentialStore` to a neutral package; prefer the classifier move.)
  5. Delete `Config.Permit`; migrate the 4 test call sites to `PermitRole`; simplify the `New` precondition (57).
  6. Replace the flag argument: `type Message struct { Channel, Text, Reply string; Action bool }` and `Deliver(ctx, Message)`; keep `DeliverAction` as a delegate for one commit.
  7. Split `DeliverAction` into `validate`, `resolveBroadcaster`, `authorizeDestination`, `selectRole`, `permit`, `sendWithOneRefresh`, `classify`, each 25 lines or fewer.
- Target: `internal/producer/{outcome.go,service.go}`
- Depends on: CLI-004
- Skills: architecture, clean-code-guard, code-perfection
- Initial-review ref: ADR 0010 (producer owns outcome classification); PLAN section 9 ports

### CLI-015 — Readiness bookkeeping is re-derived by each chatservice consumer, and gap reasons are untyped strings

- Severity: medium
- Category: ddd
- Effort: S
- Locations: `internal/chatservice/service.go:193`, `internal/chatservice/service.go:294`, `internal/chatservice/service.go:314`, `internal/chatservice/service.go:342`, `internal/chatservice/service.go:354`, `internal/cli/consume.go:56-60`, `internal/cli/consume.go:128-146`, `internal/cli/consume.go:174-180`, `internal/cli/record.go:85-89`, `internal/cli/record.go:211-219`, `internal/app/service_chat.go:247-270`, `internal/history/attachment.go:275`
- Evidence: Gap reasons are bare literals at the source: `"upstream_overflow"` (`service.go:193`), `"authorization_failed"` (294), `"disconnected"` (314, 342), `"reconnecting"` (354). Three consumers compare them: `consume.go:135` (`== "authorization_failed"`), `consume.go:141` and `record.go:211` (`"upstream_overflow"`), and the TUI `app/service_chat.go:247`, `254`, `269`. `history/attachment.go:275` writes `"upstream_overflow"` as a stored gap cause. Each consumer re-implements "non-overflow gap invalidates readiness": `consume.go:141-143`, `record.go:211-219`, `app/service_chat.go:247-251`. `consumeLive` keeps its own `ready`/`excluded`/`wanted` (`consume.go:56-60`), `runRecord` its own `ready`/`selected` (`record.go:85-89`), and chatservice tracks the same internally (`service.go:152-153`). `consumeLive` filters channels with a linear loop per record (174-180).
- Problem: The ubiquitous language (gap kinds, readiness) is untyped; a renamed reason string silently breaks CLI exit logic, TUI status and stored history causes, and three components encode the same state machine.
- Recommendation:
  1. `internal/chatservice/gap.go`: `type GapReason string` with `GapUpstreamOverflow = "upstream_overflow"`, `GapAuthorizationFailed = "authorization_failed"`, `GapDisconnected = "disconnected"`, `GapReconnecting = "reconnecting"`. Change `Event.Reason`'s type to `GapReason` only for gap events, or add a typed `Event.Gap GapReason` field if `Reason` is also used for unavailability text (it is: `consume.go:150` prints `e.Reason` for `EventUnavailable`, so add the new field). String values must stay identical because history stores them.
  2. `func (r GapReason) InvalidatesReadiness() bool { return r != GapUpstreamOverflow }`; use it in the three consumers.
  3. Optional: `chatservice.Readiness` helper (`Apply(Event) bool`, `AllReady() bool`, `Excluded(string) bool`) used by `consumeLive` and the capture adapter from CLI-009.
  4. Replace the linear channel loop in `consumeLive` with a `map[string]bool` built once from `o.channels`.
- Target: `internal/chatservice/gap.go`
- Depends on: none (coordinate with CLI-014 if both are in flight)
- Skills: architecture, clean-code-guard, code-perfection
- Initial-review ref: new (ubiquitous language)

### CLI-016 — The command list is duplicated four times, and the usage text omits `account`

- Severity: medium
- Category: duplication
- Effort: S
- Locations: `internal/cli/cli.go:32-48`, `internal/cli/cli.go:313-323`, `internal/cli/cli.go:324-357`, `internal/cli/discovery.go:47`
- Evidence: Command names appear in: the usage text (`cli.go:35-47`), which has no `twi account` line although `account` dispatches (`cli.go:328-329`); the stream-tracking switch `case "account", "config", "doctor", "login", "profile", "setup", "version", "completion"` (`cli.go:314`); the dispatch switch (324-357); and the completion string (`discovery.go:47`). `discovery.go` holds only `version` and `completion`, so its name says nothing about its content.
- Problem: Adding or renaming a command means editing four places; help output is already wrong (account missing) and completion/dispatch can drift. Shotgun surgery; PLAN section 9 planned a `run.go` registry.
- Recommendation:
  1. Pin first: a test asserting every dispatchable command name appears in `usage` and in each completion script (bash, zsh, fish). It fails today for `account` in usage.
  2. In `commands.go`: `type command struct { names []string; synopsis string; trackedStreams bool; run func(r *runner, ctx context.Context, inv invocation) int }` with `type invocation struct { args []string; stdin io.Reader; stdout, stderr io.Writer }` (also used by CLI-020), and `func (r *runner) commands() []command` returning the about 13-row table.
  3. `RunContext` looks up by name, wraps streams when `trackedStreams`, dispatches. Generate the usage command lines and the completion word list from the table; keep the Environment block as a constant.
  4. Rename `discovery.go` into `version_cmd.go` and `completion_cmd.go`.
  Keep it a table, not a framework; PLAN rejects a generic command bus.
- Target: `internal/cli/commands.go`
- Depends on: CLI-001
- Skills: clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 9 run.go command registry; section 10 A8

### CLI-017 — Credential resolution is an unnamed bounded context, and credentialLoadStatus mixes display, policy and live handles

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/cli/cli.go:286-295`, `internal/cli/cli.go:1060-1107`, `internal/cli/cli.go:1136-1179`, `internal/cli/runtime_auth.go:17-43`, `internal/cli/accounts.go:14-29`
- Evidence: `credentialLoadStatus` has 8 fields mixing display (`Path`, `Label`, `Location`), policy (`Present`, `AccessTokenShadowed`, `Err`) and live handles (`Store`, `Record`). `applyStoredCredentials` (48 lines) mutates `*config.Config` and returns that status, branching on the hidden `r.account` (1071, 1077, 1086, 1092, 1096). Store identity uses anonymous interface probing: `store.(interface{ Path() string })`, `StoreLabel()`, `StoreLocation()` (1137-1161). The status is threaded into doctor, the IRC refresh, the producer and runtimeauth Reload/Persist.
- Problem: Credential precedence (env > config > saved; named account overrides) is a core rule of ADR 0010 but has no type or package. Expressing it as `cfg` mutation plus a status bag caused CLI-005 and makes precedence hard to test.
- Recommendation:
  1. After CLI-001 step 6, in `internal/cli/credentials.go`: `type credentialSource struct { Store storage.CredentialStore; Record storage.CredentialRecord; Present bool }`, `type storeIdentity struct { Path, Label, Location string }` built once by `describeStore(store)`, and `type credentialResolution struct { Source credentialSource; Identity storeIdentity; AccessTokenShadowed bool; LoadErr error }`.
  2. `func resolveCredentials(ctx context.Context, store storage.CredentialStore, account string, base config.TwitchConfig) (config.TwitchConfig, credentialResolution, error)`: pure apart from store I/O, returns a new `TwitchConfig`, computes shadowing from `base`.
  3. Move the precedence tests to `credentials_test.go` as a table (env token present/absent x saved record present/absent x named/default account).
  4. Later, if `internal/bootstrap` needs it (CLI-002), promote to `internal/credentials` depending only on `storage` and `config`.
  5. Ask the storage lane for an explicit optional interface `storage.Describer { Describe() StoreIdentity }` to replace the three anonymous probes.
- Target: `internal/cli/credentials.go` (later `internal/credentials`)
- Depends on: CLI-001, CLI-003, CLI-005
- Skills: architecture, code-complete, clean-code-guard
- Initial-review ref: PLAN.md section 9 Authentication seam; ADR 0010

### CLI-020 — Long parameter lists, and CLI option structs reused as application configuration

- Severity: medium
- Category: smell
- Effort: M
- Locations: `internal/cli/login.go:225`, `internal/cli/cli.go:1325`, `internal/cli/cli.go:486`, `internal/cli/eventsub_data.go:17`, `internal/cli/produce.go:27-35`, `internal/cli/producer_bootstrap.go:131`, `internal/cli/cli.go:1370`, `internal/cli/consume_options.go:13-20`
- Evidence: `loginAndSaveCredentialsContext` takes 7 params (`login.go:225`). `runHistoryChat` takes 6. `eventSubFactory`, `resolveLiveChatIdentityContext`, `runServiceChat`, `runSetupContext`, `RunContext` take 5. Almost every command passes `(ctx, args, stdin, stdout, stderr)`. `producerOptions` declares 19 fields in grouped lines plus an embedded `dataOptions` (`produce.go:27-35`). `newAcknowledgedSender` fabricates a CLI option struct: `producerOptions{dataOptions: dataOptions{connectTimeout: 30 * time.Second}, timeout: 15 * time.Second, rate: "wait"}` (`producer_bootstrap.go:131`); it leaves `transport` and `authMode` empty, so Helix user-auth delivery is selected only because `"" != "irc"` and `"" != "app"` in `newProducerDelivery` (24, 28). `runServiceChat` builds `dataOptions{account, channels, configPath, connectTimeout: 30*time.Second}` to call `makeDataReader` (`cli.go:1370`). `consumeOptions` packs 18 fields in 5 grouped lines.
- Problem: Flag structs leak into composition and use cases, so the TUI path impersonates CLI flags and silently depends on zero values; a new flag can change behavior in non-CLI callers.
- Recommendation:
  1. `internal/cli/requests.go`: `type ReaderRequest struct { Account string; Channels []string; ConfigPath, Transport string; ConnectTimeout time.Duration; AllowPartial bool }` and `type DeliverySettings struct { Transport, Auth, SenderLogin, SharedChat, Rate string; MinInterval, RequestTimeout, ConnectTimeout time.Duration }`, plus `func (o producerOptions) deliverySettings() DeliverySettings` and `func (o dataOptions) readerRequest(transport string, partial bool) ReaderRequest`.
  2. `newProducerDelivery`/`newAppProducerDelivery` take `DeliverySettings`; `makeDataReader` takes `ReaderRequest` (this also removes the variadic `partial`, CLI-019).
  3. `newAcknowledgedSender` builds `DeliverySettings{Transport: "helix", Auth: "user", Rate: "wait", ConnectTimeout: defaultConnectTimeout, RequestTimeout: defaultSendRequestTimeout}` explicitly (constants from CLI-028).
  4. Use `invocation` (CLI-016) or `type streams struct { in io.Reader; out, err io.Writer }` instead of three stream params.
  5. Split `loginAndSaveCredentialsContext` into `type browserLogin struct { request auth.LoginRequest; redactor auth.Redactor; logger debuglog.Logger; out streams }` with `begin`, `awaitCallback`, `complete`, `save` methods (coordinate with CLI-021).
- Target: `internal/cli/requests.go`
- Depends on: CLI-016 (for `invocation`; optional)
- Skills: code-perfection, clean-code-guard, code-complete
- Initial-review ref: PLAN.md section 9 "Use typed options and validate at boundaries"

### CLI-021 — Browser and device login diverge on exit codes, logging, error detail and context handling

- Severity: medium
- Category: error-handling
- Effort: S
- Locations: `internal/cli/login.go:249-256`, `internal/cli/login.go:265-268`, `internal/cli/login.go:195-208`, `internal/cli/login.go:241`, `internal/cli/login.go:320-323`, `internal/cli/login_device.go:15-53`, `internal/cli/dependencies.go:100-102`
- Evidence: Unavailable credential store: exit 1 for browser (`login.go:255`) vs 7 for device (`login_device.go:21-25`); save failure: 1 for browser (`login.go:322`) vs 7 for device (`login_device.go:48-49`). Device login drops the store error entirely (`if err != nil || store == nil { fmt.Fprintln(stderr, "device login: private credential storage unavailable") }`, `login_device.go:22-23`), while browser login prints it redacted. Device login takes no logger and writes no `cli.login.*` events; the device dry-run returns before logging `cli.login.complete` (`login.go:201-205`). Browser login builds its deadline from `context.Background()` via `r.newLoginContext` (`dependencies.go:100-102`) and re-ties it to the parent with `context.AfterFunc` (`login.go:265-268`); device login uses `context.WithTimeout(parent, ...)` directly (`login_device.go:26`). Every browser-login debug event uses `context.Background()` instead of `ctx` (`login.go:195`, `207`, `241`, `277`, `292`, `300`, `312`, `324`, `326`). Missing client ID is validated by `validateLoginConfig` for browser and by an ad hoc message for device.
- Problem: Two implementations of one use case (obtain and save tokens) differ in observable contract and diagnostics; the device path hides the actual storage error from the user.
- Recommendation:
  1. Pin first: tests asserting exit code and stderr for unavailable store and save failure in both flows (record today's values).
  2. Extract shared steps in `login.go`: `func (r *runner) prepareLoginStore(account string) (storage.CredentialStore, error)`, `func saveLoginResult(ctx context.Context, store storage.CredentialStore, result auth.LoginResult, clientID string) error`, and one `reportLoginFailure(stderr, logger, redactor, event, action string, err error)`. Both flows use them. In the behavior commit pick 7 for local store failures (CLI-004).
  3. Pass the logger to `deviceLoginAndSave`; log the same event names with `slog.String("flow", "device")`.
  4. Change `newLoginContext` to `func(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc)` returning `context.WithTimeout(parent, timeout)`; delete the `AfterFunc`. Update `resetLoginTestHooks` in `cli_test.go`.
  5. Pass `ctx` to every `logger.Log` call.
- Target: `internal/cli/login.go`, `internal/cli/login_device.go`
- Depends on: CLI-004
- Skills: clean-code-guard, code-complete
- Initial-review ref: PLAN.md section 10 A7 (background startup contexts)

### CLI-023 — output mixes the twitch-to-record mapping with encoding, and the TUI imports it

- Severity: medium
- Category: boundary
- Effort: S
- Locations: `internal/output/encode.go:51-159`, `internal/output/encode.go:75-81`, `internal/output/encode.go:117-123`, `internal/output/encode.go:147-153`, `internal/output/encode.go:85-87`, `internal/output/encode.go:109-111`, `internal/output/encode.go:165`, `internal/app/service_chat.go:280`, `internal/app/live_chat.go:1183`, `internal/cli/consume.go:170`, `internal/cli/record.go:222`
- Evidence: `FromEvent` (108 lines) translates `twitch.Event` into `automation.Record`: an anti-corruption mapping living beside the JSONL/text encoders. `internal/app` imports `output` only to call `FromEvent` for capture (`service_chat.go:280`, `live_chat.go:1183`). The timestamp/TimeSource block (`"irc_server"` or `"eventsub_envelope"`) is copied 3 times (75-81, 117-123, 147-153) and the fragment mapping twice (85-87, 109-111). `cloneParameters` declares a local named `copy`, shadowing the builtin (165). `internal/automation` currently has zero internal imports (it is the leaf public-DTO package), so the mapping should not be moved into it.
- Problem: Layer leak (UI depends on an output encoder package) and duplicated mapping rules: a new event kind must remember the time-source rule in each branch.
- Recommendation:
  1. Pin: `output/encode_test.go` plus history golden records.
  2. Create `internal/automation/fromtwitch` (imports `automation` and `twitch`; keeps `automation` a leaf) with `func Record(e twitch.Event, received time.Time, transport string) (automation.Record, bool)`; move `FromEvent`, `cloneParameters`, `publicBadges` there. Keep `output.FromEvent` as a one-line deprecated delegate for one commit, then update the 4 callers (2 in `app`, 2 in `cli`) and delete it.
  3. Extract `func eventTime(ts, received time.Time, transport string) (time.Time, string)` and `func publicFragments(fs []twitch.Fragment) []automation.Fragment` (read the exact fragment type name in `internal/twitch` first); each switch branch becomes field mapping only.
  4. Rename the `copy` local to `cloned` (or use `maps.Clone`, which returns nil for nil input, matching current behavior).
  5. Do not split `encode.go` into an `Encoder` interface until a second consumer exists (YAGNI).
- Target: `internal/automation/fromtwitch/record.go`; `internal/output/encode.go`
- Depends on: none
- Skills: architecture, clean-code-guard, refactoring-guru
- Initial-review ref: PLAN.md section 9 `internal/output` schema_v1/jsonl/text

### CLI-025 — runtimeapp: manager finished through setters, ports returning adapter types, duplicated scope helpers and literals

- Severity: medium
- Category: ddd
- Effort: M
- Locations: `internal/runtimeapp/manager.go:13`, `internal/runtimeapp/manager.go:20-28`, `internal/runtimeapp/manager.go:37`, `internal/runtimeapp/manager.go:44-54`, `internal/runtimeapp/manager.go:91-93`, `internal/runtimeapp/manager.go:107-113`, `internal/runtimeapp/manager.go:136-143`, `internal/cli/producer_bootstrap.go:155-176`, `internal/cli/producer_bootstrap.go:60`, `internal/cli/eventsub_data.go:61-68`, `internal/cli/eventsub_data.go:73`, `internal/cli/live_data.go:39`, `internal/auth/scope.go:146-152`
- Evidence: `GrantLookup.GetGrants(...) ([]helix.AuthorizationGrant, error)` puts an adapter DTO in an application port, so `runtimeapp` imports `twitch/helix` (13, 20-22). `newAppProducerDelivery` builds the manager with only `Tokens` (`producer_bootstrap.go:157`), validates, then mutates it with `SetSender` (175) and `SetAuthority` (176); `AuthorizeDestination` fails at runtime when `lookup == nil` (`manager.go:91-93`). Scope literals instead of constants: `runtimeapp/manager.go:107` (`"user:write:chat"`, though `auth.ScopeUserWriteChat` exists, and `"user:bot"`), 111 (`"channel:bot"`), 113 (`"user:read:moderated_channels"`); `producer_bootstrap.go:60`; `eventsub_data.go:73`; `auth/scope.go:146-152`; `live_data.go:39` writes `auth.Scope("user:read:chat")` although `auth.ScopeUserReadChat` exists (`auth/scope.go:12`). Two identical scope-contains helpers: `runtimeapp.has` (136-143) and `cli.hasGrantedScope` (`eventsub_data.go:61-68`).
- Problem: Temporal coupling (the object is valid only after the right setter sequence), DIP violation (application code depends on HTTP adapter DTOs), primitive obsession (scope strings with no single source of truth).
- Recommendation:
  1. Add to `internal/auth/scope.go`: `ScopeUserReadModeratedChannels`, `ScopeUserBot`, `ScopeChannelBot`. Replace every literal listed above, and `auth.Scope("user:read:chat")` with `auth.ScopeUserReadChat`.
  2. Delete `runtimeapp.has` and `cli.hasGrantedScope`; use `slices.Contains(scopes, auth.ScopeX)` (`Scope` is a string type, so it works directly).
  3. Define `type Grant struct { UserID string; Authorized bool; Scopes []auth.Scope }` in `runtimeapp`; change `GrantLookup` to return `[]Grant`; adapt `helix.AuthorizationGrant` in the bootstrap (a small adapter type in `producer_bootstrap.go`). `runtimeapp` no longer imports `helix`.
  4. Two-step construction without setters: `tokens := runtimeapp.NewTokens(provider)`; validate; resolve the sender with `tokens.Token`; then `runtimeapp.New(Config{Tokens: tokens, Sender: identity, Grants: g, Moderators: m}) (*Manager, error)` returning an error when `Sender.UserID` or `Grants` is missing. Delete `SetSender`/`SetAuthority`.
  5. Pin: `runtimeapp/manager_test.go` and the app-auth cases in `send_transports_test.go`.
- Target: `internal/runtimeapp/manager.go`; `internal/auth/scope.go`
- Depends on: none
- Skills: architecture, clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 9 Ports ("consuming application package owns its port"); A6 capability scopes

### CLI-026 — runtimeauth holds its write lock across network I/O, borrows the quota file lock, imports helix, and loses error causes

- Severity: medium
- Category: concurrency
- Effort: M
- Locations: `internal/runtimeauth/manager.go:42-53`, `internal/runtimeauth/manager.go:54-58`, `internal/runtimeauth/manager.go:64-78`, `internal/runtimeauth/manager.go:97-100`, `internal/runtimeauth/manager.go:121-128`, `internal/runtimeauth/manager.go:129-182`, `internal/runtimeauth/manager.go:134-153`, `internal/runtimeauth/manager.go:166-167`, `internal/cli/eventsub_data.go:33`, `internal/sendquota/quota.go:232`
- Evidence: `Validate` takes `m.mu.Lock()` and then calls `Validator.ValidateToken` over the network, possibly followed by `refreshLocked`: a cross-process account lock, an HTTP POST to the token endpoint and a second validation (64-78, 129-182). `Refresh` does the same (121-128). `Token()` takes `RLock` (54-58), so every concurrent token read (EventSub `Token: manager.Token`, `eventsub_data.go:33`; Helix `OAuthTokenSource: manager.Token`, `producer_bootstrap.go:40`) blocks for the whole round trip, bounded by the 15s HTTP client timeout (47). The cross-process lock is `sendquota.WithAccountLock(ctx, "auth-lock", ...)` (134; defined at `sendquota/quota.go:232`), so auth depends on the quota package for file locking; separate lock-file implementations also exist in `internal/history/lock_unix.go` and `internal/sendquota/lock_unix.go`. `New` defaults `Validator` to `helix.NewOAuthTokenValidator` (43-45), so the application-layer package imports the HTTP adapter. Error text embeds CLI remediation: "run twi login --capability chat-read, chat-send, or eventsub-read" (100). Causes are discarded: Reload error replaced by a bare sentinel (137-138), request construction (147-148), transport error (152-153) and decode error (166-167) all become fixed strings without `%w` of the cause. The refresh-grant HTTP code (145-173) is a third copy of the protocol (also `irc/client.go:849-905` and the `auth` login flows).
- Problem: Lock convoying: a slow validation or refresh stalls unrelated token readers (latency spike, not deadlock; needs-check for user impact on the EventSub path). Boundaries are confused (auth uses a quota lock, application layer imports an adapter and speaks CLI UX), and discarded causes make refresh failures undiagnosable in debug logs.
- Recommendation:
  1. Pin first: a test with a blocking fake `Validator`: start `Validate` in a goroutine, then assert `Token()` returns within 10ms. It fails today.
  2. Restructure: snapshot credentials under `RLock`; run network validation/refresh without holding `m.mu`, serialized by a separate `refreshMu sync.Mutex` (or `golang.org/x/sync/singleflight` only if already a dependency; otherwise the mutex); take `m.mu.Lock()` only to install results. Preserve the read-before-refresh (`Reload`) semantics inside the account lock.
  3. Move the file-lock primitive out of `sendquota` into a neutral `internal/lockfile` package (`lockfile.WithLock(ctx, dir, name string, fn func() error) error`) used by `sendquota` and `runtimeauth`; ask the history lane whether `history/lock_unix.go` can share it.
  4. Make `Config.Validator` required (or inject the default in `internal/bootstrap`), removing the `helix` import from `runtimeauth`.
  5. Return typed errors (`type ScopeMissingError struct { Missing []auth.Scope }` wrapping `twitch.ErrAuthFailed`) and render the `twi login --capability ...` hint in `cli`.
  6. Wrap causes with `%w` where they cannot carry secrets (transport and decode errors are safe after redaction; keep the Reload error behind the sentinel but join it: `errors.Join(ErrCredentialStore, err)`), after confirming with the auth lane that no token can appear in them.
  7. Cross-lane: extract the refresh-grant call into `auth.RefreshTokens(ctx, client *http.Client, tokenURL string, creds twitch.TokenCredentials) (Tokens, error)`; use it from `runtimeauth`; delete the irc copy after CLI-006 step 6.
- Target: `internal/runtimeauth/manager.go`; `internal/lockfile` (new); `internal/auth/refresh.go`
- Depends on: CLI-006
- Skills: clean-code-guard, architecture, code-complete, security-and-hardening
- Initial-review ref: PLAN.md section 9 Authentication seam (singleflight/mutex coordination)

### CLI-029 — Test god file cli_test.go: 2678 lines and 67 tests across about 10 concerns

- Severity: medium
- Category: test
- Effort: S
- Locations: `internal/cli/cli_test.go:1-2678`, `internal/cli/cli_test.go:2328-2523`
- Evidence: `grep -c '^func Test' internal/cli/cli_test.go` gives 67. Test names group into Help/Main; DebugLog*; Setup*; Login*/LocalLoginCallbackWaiter*/OpenBrowser*; MockChat*/LiveChat*; PersistRefreshed*; Profile*; ConfigShow*; Doctor*; ChatChannelFlags*/RefreshCapabilityWarning*/HelixFactories*. Shared helpers sit at 2328-2523 (`doctorCheck`, `fakeLoginCallbackWaiter`, `resetLoginTestHooks`, `freeLocalPort`, `assertOutputDoesNotContain`, `clearTwitchCredentialEnv`, `clearTWIEnv`, `writeStoredCredentialFixture`, `writeRawStoredCredentialFile`, `installValidLiveTokenValidator`, `saveFailCredentialStore`); tests resume at 2524 (`TestChatChannelFlagsAccumulateAndSplitCommas`).
- Problem: Mirrors the god file it tests: merge conflicts, slow navigation, no locality between a command and its tests.
- Recommendation (pure moves within package `cli`, alongside CLI-001; `go test ./internal/cli` after each):
  1. `helpers_test.go`: lines 2328-2523.
  2. `setup_cmd_test.go`: `TestSetup*`.
  3. `login_test.go`: `TestLogin*`, `TestLocalLoginCallbackWaiter*`, `TestOpenBrowser*` (split further into `login_callback_test.go`/`login_browser_test.go` if CLI-001 step 12 lands).
  4. `chat_live_test.go`: `TestLiveChat*`, `TestMockChat*`, `TestChatChannelFlags*`, `TestChatWithoutChannels*`.
  5. `profile_cmd_test.go`: `TestProfile*`. 6. `config_cmd_test.go`: `TestConfigShow*`. 7. `doctor_cmd_test.go`: `TestDoctor*`, `TestDefaultDoctorReport*`. 8. `debug_test.go`: `TestDebugLog*`, `TestChatDebugLogFlag*`. 9. `credentials_test.go`: `TestRefreshCapabilityWarning*` (and `TestPersistRefreshed*` until CLI-006 deletes them). 10. `helix_wiring_test.go`: `TestHelixFactories*`.
  11. Keep `TestMain` and Help tests in `commands_test.go`. Each new file 500 lines or fewer.
- Target: `internal/cli/*_test.go`
- Depends on: CLI-001
- Skills: code-perfection, refactoring-guru
- Initial-review ref: PLAN.md section 10 A19

### CLI-032 — Channel-list parsing exists in four forms with different validation (NEW, absorbs part of CLI-031)

- Severity: medium
- Category: duplication
- Effort: S
- Locations: `internal/cli/cli.go:1279-1315`, `internal/cli/data_options.go:17-33`, `internal/cli/data_options.go:44-46`, `internal/cli/data_options.go:65-71`, `internal/cli/setup.go:393-402`, `internal/cli/produce.go:192-196`, `internal/config/config.go:530`
- Evidence: (1) `channelFlags.Set` (`cli.go:1288-1315`, used by `chat`) splits commas, normalizes, validates with `twitch.ParseChannel` and de-duplicates at flag-parse time. (2) `stringList` + `csvChannels` (`data_options.go:17-33`, registered at 44-46 for data commands) accept anything and validate later in `validateDataOptions` with `twitch.ParseChannels` (65-71). (3) The setup wizard's `normalizeSetupChannels` (`setup.go:393-402`) only trims `#` and whitespace: no validation, no de-duplication, so `twi setup` can write invalid or duplicate channels to config; `config.Load` only normalizes (`config.go:530`, `twitch.NormalizeChannels`), so the error surfaces later at `twi chat` via `validateLiveChatConfig`. (4) `validateProducerInput` validates one JSONL channel by constructing a throwaway `dataOptions` (`produce.go:192-196`). The two flag registrations also disagree on the `--config` help text (`addDataFlags` "config path" vs `configFlagUsage` "config file path").
- Problem: One domain rule (what a valid channel list is) is encoded four times with different strictness; PLAN A13 asked for one dedicated channel validation.
- Recommendation:
  1. Pin first: a table test feeding `"a,b"`, `"#A"`, `" b "`, duplicates, `"bad name!"`, `""` through each path (chat flags, consume flags, setup wizard, JSONL producer channel) recording today's results.
  2. In `flags.go` (CLI-001 step 2): one `type channelListFlag struct{ dst *[]string }` implementing `flag.Value` with `channelFlags.Set` semantics; replace `channelFlags` and `stringList`/`csvChannels` channel uses with it (`stringList` stays for `--message`/`--file`). Behavior change for data commands: invalid channels now fail at parse time with exit 2 (same code as today via `validateDataOptions`).
  3. Add `func parseChannelList(values []string) ([]string, error)` (parse, normalize, dedup) used by the setup wizard (re-prompt on error) and by `validateProducerInput` (replacing the `dataOptions` hack).
  4. Use `addConfigFlag` in `addDataFlags` so `--config` help text is identical everywhere.
- Target: `internal/cli/flags.go`, `internal/cli/setup.go`, `internal/cli/produce.go`
- Depends on: CLI-001
- Skills: clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 10 A13 (channel validation)

### CLI-008 — twitch.TokenCredentials and runtimeauth setup are built by hand from config at 4 + 1 sites

- Severity: low
- Category: duplication
- Effort: S
- Locations: `internal/cli/cli.go:636-642`, `internal/cli/runtime_auth.go:29`, `internal/cli/runtime_auth.go:48-51`, `internal/cli/producer_bootstrap.go:31-33`, `internal/cli/live_data.go:41-43`, `internal/config/config.go:14`, `internal/config/config.go:41-48`
- Evidence: `twitch.TokenCredentials{Username, OAuthToken, RefreshToken, ClientID, ClientSecret}` is copied field by field from a `config.TwitchConfig` at `cli.go:636-642`, `runtime_auth.go:48` (from `holder.current()`), `producer_bootstrap.go:31`, `live_data.go:41`, and from a storage record at `runtime_auth.go:29`. The trio `runtimeauth.Config{...}` -> `configureStoredRuntimeAuth(&authConfig, cfg, status)` -> `runtimeauth.New(authConfig)` repeats at `runtime_auth.go:48-65`, `producer_bootstrap.go:31-33`, `live_data.go:41-43`. `internal/config` already imports `internal/twitch` (`config.go:14`), so a method adds no new dependency edge.
- Problem: Data clump and shotgun surgery: a new credential field must be added in 5 places, and a missed site silently drops it.
- Recommendation:
  1. `func (c TwitchConfig) TokenCredentials() twitch.TokenCredentials` in `internal/config/config.go`, with a unit test.
  2. `func tokenCredentialsFromRecord(r storage.CredentialRecord, clientSecret string) twitch.TokenCredentials` in `credentials.go` (the record holds no client secret).
  3. `func newRuntimeAuthConfig(creds twitch.TokenCredentials, cfg config.Config, status credentialLoadStatus, required ...auth.Scope) runtimeauth.Config` in `irc_refresh.go`; `sharedIRCRefresh` keeps wrapping `Persist` on the returned config before calling `runtimeauth.New`.
  4. Replace call sites; behavior unchanged. `go test ./internal/cli ./internal/config`.
- Target: `internal/config/config.go`; `internal/cli/credentials.go`, `internal/cli/irc_refresh.go`
- Depends on: none
- Skills: code-perfection, clean-code-guard
- Initial-review ref: new

### CLI-018 — Helix feature wiring is composition-root code in the CLI, and newEmoteIndex bypasses newHelixAdapter

- Severity: low
- Category: boundary
- Effort: S
- Locations: `internal/cli/cli.go:140-284`, `internal/cli/cli.go:261-274`, `internal/cli/dependencies.go:55-69`, `internal/cli/eventsub_data.go:18`, `internal/cli/eventsub_data.go:28`
- Evidence: Nine factories go through `newHelixAdapter`; `newEmoteIndex` (261-274) repeats the credential gate and client config by hand because `helix.NewChatAssetsClient` takes `helix.ChatAssetsClientConfig`. `eventsub_data.go` uses `helix.UsersClientConfig` (18) and `helix.ClientConfig` (28) for the same client family. Each factory carries a 3-5 line scope comment.
- Problem: Adapter construction details (HTTP timeouts, token sources) sit in the CLI; three Helix config types force the CLI to know which constructor takes which struct.
- Recommendation:
  1. Move to `helix_wiring.go` (CLI-001 step 11), later `internal/bootstrap/helix.go` (CLI-002).
  2. Inline the 10 one-line factories into `newLiveClientOptions(cfg, holder)`, one `newHelixAdapter` call per field, keeping the scope notes as one table comment above the function.
  3. Cross-lane (helix): accept `helix.ClientConfig` in `NewChatAssetsClient` and `NewUsersClient`, then route `newEmoteIndex` through `newHelixAdapter` and use one config type in `eventsub_data.go`.
  4. Pin: `TestHelixFactoriesReturnNilWithoutCredentials`, `TestHelixFactoriesBuildWithCredentials` in `cli_test.go`.
- Target: `internal/cli/helix_wiring.go` -> `internal/bootstrap/helix.go`
- Depends on: CLI-001
- Skills: clean-code-guard, refactoring-guru
- Initial-review ref: PLAN.md section 9 `internal/bootstrap`

### CLI-019 — Variadic parameters used as hidden optional or flag arguments

- Severity: low
- Category: smell
- Effort: S
- Locations: `internal/cli/cli.go:486`, `internal/cli/cli.go:510-513`, `internal/cli/cli.go:1325`, `internal/cli/cli.go:1333`, `internal/cli/live_data.go:18`, `internal/cli/live_data.go:22`, `internal/cli/login.go:378`, `internal/cli/login.go:399`, `internal/cli/login.go:595-602`
- Evidence: `runLiveChatSessionContext(..., settings ...chatOptions)` with `if len(settings) > 0 { opts = settings[0] }`; its single caller always passes it (`cli.go:456`). `runHistoryChat(..., allowSend ...bool)` with `len(allowSend) > 0 && allowSend[0]`; single caller (`cli.go:448`). `makeDataReader(..., partial ...bool)`. `printLoginDryRun(..., capability ...string)`, `printLoginSuccess(..., account ...string)`, `loginCapabilityScopes(capability ...string)` defaulting to `"tui"`.
- Problem: Boolean/optional flag arguments in disguise: signatures lie about arity, and a forgotten argument silently changes behavior (for example `partial=false`).
- Recommendation: Make each parameter explicit and required, compiler-guided: `runLiveChatSessionContext(ctx, cfg, opts chatOptions, stdout, stderr)`, `runHistoryChat(ctx, cfg, path string, allowSend bool, stdout, stderr)`, `makeDataReader(ctx, ReaderRequest)` (CLI-020), `loginCapabilityScopes(capability string)`, `printLoginDryRun(..., capability string)`, `printLoginSuccess(stdout, result, redactor, account string)`. Update tests. `go test ./internal/cli`.
- Target: `internal/cli/*.go`
- Depends on: none
- Skills: clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 9 coding standards ("Avoid bool-argument puzzles")

### CLI-022 — Five short-write writer wrappers, and a goroutine plus copy per write on the data path

- Severity: low
- Category: duplication
- Effort: S
- Locations: `internal/cli/produce.go:477-485`, `internal/cli/history.go:106-114`, `internal/cli/data_io.go:73-87`, `internal/cli/data_io.go:20-45`, `internal/output/encode.go:15-23`
- Evidence: Five places implement `n < len(p) && err == nil -> io.ErrShortWrite`: `producerCheckedWriter` (`produce.go:477`), `historyCheckedWriter` (`history.go:106`), `trackedWriter` (`data_io.go:73`), `output.checkedWriter` (`encode.go:15`), and inline in `contextWriter.Write` (`data_io.go:29-31`). `contextWriter.Write` allocates `owned := append([]byte(nil), p...)` and starts a goroutine per write (`data_io.go:26-38`); `dataStreams` wraps stdout and stderr for consume/record/produce and for the legacy commands (`cli.go:315`).
- Problem: Duplicated knowledge of the short-write contract, plus avoidable per-record allocation on the consume hot path (cost unmeasured).
- Recommendation:
  1. Export `output.CheckedWriter` (or `internal/cli/streams.go` `checkedWriter`) and delete `producerCheckedWriter`, `historyCheckedWriter`, the private `output.checkedWriter`; `trackedWriter` embeds it and keeps its first-error latch.
  2. Before optimizing `contextWriter`, add `BenchmarkContextWriter` (10k JSONL records to `io.Discard` and to an `os.Pipe`). Only if significant, replace the per-write goroutine with one long-lived writer goroutine per stream fed through a channel, keeping the cancellation semantics documented at `data_io.go:8-10`.
  3. Pin: `data_contract_test.go` short-writer cases (exit 7).
- Target: `internal/output/writer.go`; `internal/cli/data_io.go`
- Depends on: none
- Skills: clean-code-guard, code-perfection, performance-optimization
- Initial-review ref: new (PLAN section 7 "check every output error")

### CLI-024 — Debug-log secure file opening lives in cli, with test-only platform constants in production code

- Severity: low
- Category: boundary
- Effort: S
- Locations: `internal/cli/debug.go:45-146`, `internal/cli/debug.go:148-157`, `internal/cli/debug_open.go:1-53`, `internal/cli/debug_open_unix.go:10-13`, `internal/cli/debug_open_other.go:5-8`, `internal/cli/cli.go:553`
- Evidence: `openDebugLogger`, `validateOpenedDebugLogFile`, `validateDebugLogPath`, `validateDebugLogFileInfo`, `debugLogOpenFileError`, `debugLogOperationError`, `safeDebugLogErrorDetail`, `closeDebugLogFileWithError` (`debug.go`) plus `debug_open*.go` implement `O_NOFOLLOW`/private-mode file opening inside `cli`. `debugLogOpenUsesNoFollow` and `debugLogOpenPlatformNote` are referenced only by `debug_open_unix_test.go` and `debug_open_other_test.go`. `withDebugLogger` (148-157) is a setter used once (`cli.go:553`). `internal/debuglog` has only `debuglog.go` and `doc.go`.
- Problem: Secure file opening is an infrastructure concern of `internal/debuglog` (which already owns redaction); keeping it in `cli` inflates the god package, and test-only constants are dead production code.
- Recommendation:
  1. Move the open/validate helpers and platform files to `internal/debuglog/file.go`, `file_unix.go`, `file_other.go` as `func OpenFile(path string) (*os.File, error)` and `func Open(cfg Options, path string) (Logger, func(), error)` (match the existing `debuglog` constructor names); move their tests.
  2. Move the two platform-note constants into the platform `_test.go` files, or replace them with behavior assertions (symlink open fails with ELOOP on Unix).
  3. Inline `withDebugLogger` at `cli.go:553`.
  4. Keep only `openDebugLoggerOrReport` in `cli`.
- Target: `internal/debuglog/file*.go`
- Depends on: none
- Skills: clean-code-guard, refactoring-guru
- Initial-review ref: PLAN.md section 10 A18 (preserve symlink/file-mode protections)

### CLI-027 — Three flag-parse error idioms; help goes to stdout in some commands and stderr in others

- Severity: low
- Category: ux
- Effort: S
- Locations: `internal/cli/login.go:113-129`, `internal/cli/produce.go:68-84`, `internal/cli/setup.go:84-100`, `internal/cli/cli.go:376-394`, `internal/cli/cli.go:769-782`, `internal/cli/consume_options.go:22-53`, `internal/cli/history.go:45-55`, `internal/cli/record.go:40-51`, `internal/cli/history_search.go:17`
- Evidence: Pattern A (login, produce, setup) buffers parse output and prints help to stdout and errors to stderr. Pattern B (chat, doctor, config, profile, record, history search) uses `fs.SetOutput(stderr)`, so `--help` prints defaults to stderr with exit 0. Pattern C (`parseConsume`) returns `(opts, code, error)` with `flag.ErrHelp` as the error. `history status|prune` overrides `fs.Usage` to write to stdout (`history.go:45-49`), so on a parse error the error goes to stderr and the usage to stdout. `runConfig path` re-implements `parseConfigPathFlag` inline (`cli.go:769-782`). Parse helpers return `(opts, code int, ok bool)` (`parseChatFlags`, `parseLoginFlags`, `parseSetupFlags`) vs `(opts, int, error)` (`parseConsume`).
- Problem: Inconsistent help streams (`twi consume --help | less` shows nothing) and three idioms for one job; A8 is only partly done.
- Recommendation:
  1. Pin first: a table test over every command asserting `--help` exits 0, writes to stdout, leaves stderr empty. Behavior change: CHANGELOG entry.
  2. `func parseFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (help bool, err error)` in `flags.go` implementing pattern A once.
  3. Every command uses it and returns `exitUsage` on error; standardize parse helpers to `(opts T, err error)` with an `errHelp` sentinel mapped to 0 by the caller.
  4. Make `config path` use `parseConfigPathFlag`.
- Target: `internal/cli/flags.go`
- Depends on: CLI-001
- Skills: clean-code-guard, code-perfection
- Initial-review ref: PLAN.md section 10 A8 (partially done)

### CLI-028 — Default values duplicated as literals across commands

- Severity: low
- Category: smell
- Effort: S
- Locations: `internal/cli/record.go:43-44`, `internal/cli/history.go:37-38`, `internal/cli/data_options.go:54`, `internal/cli/history.go:31`, `internal/cli/cli.go:1370`, `internal/cli/producer_bootstrap.go:131`, `internal/cli/produce.go:66`, `internal/cli/consume.go:185`
- Evidence: Retention `168*time.Hour` and budget `"1GiB"` in `record.go:43-44` and `history.go:37-38`. `connectTimeout` `30*time.Second` in `data_options.go:54`, `history.go:31`, `cli.go:1370`, `producer_bootstrap.go:131`. Request timeout `15*time.Second` in `produce.go:66` and `producer_bootstrap.go:131`. Startup buffer `1024` bare at `consume.go:185`. Batch cap 100 in `record.go:102` and `history/attachment.go:107` (resolved by CLI-009).
- Problem: Changing a documented default means editing several files; the TUI acknowledged sender silently keeps old timeouts.
- Recommendation: `internal/cli/defaults.go` with `defaultRetention = 168 * time.Hour`, `defaultHistoryBudget = "1GiB"`, `defaultConnectTimeout = 30 * time.Second`, `defaultSendRequestTimeout = 15 * time.Second`, `liveStartupBufferLimit = 1024`; replace the literals. Check `docs/automation.md` states the same values. Mechanical; `go test ./internal/cli`.
- Target: `internal/cli/defaults.go`
- Depends on: none
- Skills: code-perfection, code-complete
- Initial-review ref: new

### CLI-030 — Exported Run and runner.Run are reachable only from tests and carry a setup-only stdin seam

- Severity: low
- Category: smell
- Effort: S
- Locations: `internal/cli/dependencies.go:111`, `internal/cli/cli.go:297-304`, `internal/cli/dependencies.go:41`, `internal/cli/dependencies.go:107`, `cmd/twi/main.go:40`, `cmd/twi/main.go:12-49`
- Evidence: `cmd/twi/main.go:40` calls only `cli.RunContext`. Package-level `func Run(args, stdout, stderr)` (`dependencies.go:111`) and `runner.Run` are used only by tests: 57 call sites in `cli_test.go`. `runner.Run` special-cases `args[0] == "setup"` to read `r.setupInput` instead of `os.Stdin` (`cli.go:299-302`); `setupInput` is overridden only in `cli_test.go:297-308`.
- Problem: A second entry point with different stdin semantics plus a command-specific branch in the generic dispatcher; dead production API.
- Recommendation:
  1. Rewrite the 57 test calls to `r.RunContext(context.Background(), args, stdin, &stdout, &stderr)` with `strings.NewReader` for setup tests (mechanical; a small helper `runForTest(r, args...)` in `helpers_test.go` keeps the diff small).
  2. Delete package `Run`, `runner.Run`, `runner.setupInput`.
  3. Optional: extract `main`'s signal choreography (`main.go:15-47`) into `func run(ctx context.Context, args []string, signals <-chan os.Signal) int` to test without subprocesses.
- Target: `internal/cli/dependencies.go`, `internal/cli/commands.go`, `internal/cli/helpers_test.go`
- Depends on: CLI-029
- Skills: clean-code-guard, code-simplification
- Initial-review ref: PLAN.md section 10 A7/A11

### CLI-031 — profile set and the theme parser disagree on valid colors

- Severity: low
- Category: correctness
- Effort: S
- Locations: `internal/cli/cli.go:959-967`, `internal/cli/cli.go:979-992`, `internal/theme/palette.go:91-114`
- Evidence: `validHexColor` accepts only `#rrggbb`, and its comment claims "anything else would be written to config.toml and then silently ignored by the theme package's parser" (`cli.go:979-981`). `theme.parseHexColor` accepts `#rgb`, `rgb`, `rrggbb` (`palette.go:91-104`: trims `#`, expands 3-digit). So `twi profile set custom --accent fff` is rejected though the theme would render it (needs-check: whether config's custom-theme load path also goes through `parseHexColor`).
- Problem: One rule validated two ways; the comment is false.
- Recommendation:
  1. Export `func ValidHex(value string) bool` from `internal/theme` (wrapping `parseHexColor`) and use it in `runProfileSet`; decide in a behavior commit whether `#rgb` is accepted, then update the error text at `cli.go:964` and the comment.
  2. Pin: a `profile set` test with `#fff`, `fff`, `#ffffff`, `#+fffff`.
- Target: `internal/cli/profile_cmd.go`; `internal/theme/palette.go`
- Depends on: CLI-001
- Skills: clean-code-guard, code-complete
- Initial-review ref: new

### CLI-033 — Detached and stale doc comments, mixed import groups, receiver shadowing (NEW, mechanical hygiene)

- Severity: low
- Category: docs
- Effort: S
- Locations: `internal/cli/cli.go:131-138`, `internal/cli/cli.go:166-169`, `internal/cli/cli.go:459-462`, `internal/cli/cli.go:482-485`, `internal/cli/cli.go:565-569`, `internal/cli/login.go:538-542`, `internal/chatservice/service.go:89-90`, `internal/cli/record.go:108`, `internal/cli/record.go:222`, `internal/cli/runtime_auth.go:3-13`, `cmd/twi/main.go:3-10`
- Evidence: Doc comments separated from their declaration by a blank line, so `go doc` drops them, several naming a function that no longer exists: `cli.go:131-138` documents `newLiveClientOptionsWithHolder`, which lives in `dependencies.go:55`; `cli.go:459-462` says `runMockChat` above `runMockChatContext`; `cli.go:482-485` says `runLiveChatSession`; `cli.go:565-569` says `resolveLiveChatIdentity`; `login.go:538-542` documents `browserExitGracePeriod` above `openBrowser`. `cli.go:166` says "The eight factories below" but nine use `newHelixAdapter`. `chatservice/service.go:89` says "SelectedChannels returns a copy..." above `Identity`. In `runRecord` (method on `r *runner`) the loop variable `r` shadows the receiver at `record.go:108` and `222`. Twelve files mix standard-library imports after module imports in one group (for example `runtime_auth.go:3-13`, `main.go:3-10`, `dependencies.go`, `live_data.go`, `record.go`, `consume.go`, `consume_history.go`, `consume_options.go`, `data_options.go`, `history.go`, `output/encode.go`); `gofmt` does not regroup, `goimports` would.
- Problem: Misleading documentation and noisy diffs; low cost, low risk, but every later move in CLI-001 carries these along.
- Recommendation:
  1. Attach or delete each detached comment, fixing the names; move `cli.go:131-138` onto `newLiveClientOptions` (CLI-001 step 11). Fix "eight" -> "nine" or drop the count.
  2. Move the misplaced chatservice comment to `SelectedChannels`; give `Identity` its own.
  3. Rename the shadowing locals in `record.go` to `rec`.
  4. Run `go run golang.org/x/tools/cmd/goimports@<pinned> -w` on the listed files only if `goimports` is already a module tool; otherwise regroup by hand. Consider adding the rule to `docs/code-style.md`.
- Target: listed files
- Depends on: none
- Skills: code-perfection, clean-code-guard
- Initial-review ref: new

## Rejected

- CLI-031 (part) — capitalized error string `"Twitch send ..."` at `producer_bootstrap.go:124`: "Twitch" is a proper noun, Go convention allows it; pure taste, dropped.
- CLI-031 (part) — setup channel validation moved into CLI-032; chatservice doc comment moved into CLI-033.
- CLI-010 (part) — "return errors instead of discarding them" for `json.Marshal` at `consume_history.go:68,71`: marshaling structs of strings and ints cannot fail; the real issue (cursor-key logic hidden in an adapter) is kept.
- CLI-003 (count) — "19 function-valued fields" corrected to 17 function fields plus 3 others (20 total).
- CLI-030 (count) — "about 20 calls" corrected to 57 calls in `cli_test.go`.
- CLI-027 (location) — `history.go:280-284` does not exist (file is 117 lines); corrected to `history.go:45-49`.
- CLI-029 (location) — helpers are at 2328-2523, not "2328 to end of file"; tests resume at 2524.
- CLI-004 (framing) — contract drift for chat/login/doctor/setup is not a violation of ADR 0007 (which binds automation commands); kept as an internal-consistency problem and severity lowered from high to medium.
- CLI-005 (severity/deps) — lowered from high to medium (impact depends on Twitch refresh-token rotation, needs-check); dependency on CLI-003 removed because a pin test is executable today.
- CLI-023 (target) — moving `FromEvent` into `internal/automation` would give the leaf DTO package its first internal import; target changed to `internal/automation/fromtwitch`.
- CLI-020 (count) — `producerOptions` has 19 own fields plus embedded `dataOptions`, not 21.

Not checked in this pass: runtime behavior (no tests executed), `go test -race`, `govulncheck`. Highest residual risk: CLI-034 and CLI-005 are confirmed by code reading only; CLI-009's canonical gap semantics need an ADR 0008 decision before code moves.
