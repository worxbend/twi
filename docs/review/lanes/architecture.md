# Lane: architecture

## Summary

Scope: package-level architecture of the whole repository (module `github.com/worxbend/twi`). The verifier re-checked every reviewer finding against the code at HEAD `b7702a9`.

Evidence sources:
- The dependency graph came from `go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./...`.
- Files were opened directly at the cited lines.
- `go vet ./...` passes.
- The reviewer reports `go tool staticcheck ./...` as clean.
- Tests, race tests and govulncheck were not run in this lane.
- The Ontoly CLI is not installed, so the architecture-review graph tooling was not used.

Verified production import graph (internal edges only):

```text
cmd/twi        -> cli
cli            -> animation app assets auth automation chatservice config debuglog doctor history output producer runtimeapp runtimeauth sendquota storage textsafe theme twitch twitch/eventsub twitch/helix twitch/irc
app            -> animation assets auth automation chatservice config debuglog history output render textsafe theme twitch
doctor         -> animation auth config render storage theme twitch
runtimeauth    -> auth sendquota twitch twitch/helix twitch/jsonbody
runtimeapp     -> auth twitch twitch/helix
producer       -> automation runtimeauth sendquota textsafe twitch
history        -> automation twitch
output         -> automation textsafe twitch
render         -> emoji textsafe theme twitch
animation      -> render theme
config         -> theme twitch
debuglog       -> auth
storage        -> auth
assets         -> twitch
chatservice    -> twitch
twitch         -> auth
twitch/irc     -> auth debuglog sendquota textsafe twitch twitch/jsonbody
twitch/helix   -> auth textsafe twitch twitch/jsonbody
twitch/eventsub-> auth sendquota twitch twitch/jsonbody
```

What holds:
- There are no import cycles.
- `twitch` is a near-leaf: it imports only `auth`, and only for identity types.
- The adapters (`twitch/irc`, `twitch/helix`, `twitch/eventsub`) depend inward on the domain.
- `chatservice` and `producer` do not import UI packages.
- The UI v2 migration (PLAN section 14) is complete. Only charm.land v2 modules are used.

Main structural problems, verified:
1. **`internal/app` is a god package** (about 15k non-test LOC). It holds the Bubble Tea UI, the chat-source adapters (`ServiceChatSource`, `ServiceIRCClient`, `HistoryChatSource`), recording orchestration and a SQLite reader through `history`.
2. **`live_chat.go` (1,222 lines) is dead in production.** `LiveChatClient` and its four constructors are referenced only by tests: `app/live_chat_test.go` (58 references), `app/live_recording_test.go` (1) and `cli/cli_test.go` (18). Production wiring uses `app.NewServiceIRCClient` (`cli/dependencies.go:53`).
3. **`shellModel` is a god type.** It has exactly 300 methods across 38 non-test files, and 79 of them are in `shell.go`. `shell.go` is 2,912 lines.
4. **Recording/capture has three implementations** (`cli/record.go`, `history.Attachment`, `app/service_chat.go`). They do not agree on overflow semantics; see the new finding ARCH-031. Gap reasons are bare string literals in 9 places: 7 for `"upstream_overflow"` and 2 for `"authorization_failed"`.
5. **Identity has two token-refresh paths** (`twitch/irc/client.go:845-925` and `runtimeauth/manager.go:145`). Correction to the reviewer: cli always sets `irc.Config.RefreshOAuth`, so the IRC-owned HTTP refresh and cli's `persistRefreshedIRCCredentials` branch never run in production. The defect is dead duplicated security code plus the IRC-owned `OAuthRefresh` type leaking into cli. It is not a live double-refresh.
6. **`automation.Record`, the public JSON DTO, is also the SQLite payload schema.** It carries a storage-only `Sequence` field.
7. **Only two package-local import tests exist** (`internal/twitch/boundary_test.go`, `internal/chatservice/boundary_test.go`). There is no repo-wide dependency rule test.
8. **`twitch` mixes three contexts:** chat, broadcast metadata (Helix-shaped ports) and identity token types.
9. **Ubiquitous-language conflicts:** profile/theme/preset; Depart/PartChannel/close; Client/Source/Reader; Lost/Loss/Gap/Dropped; transport strings.

PLAN section 9 status (verified):

| Item | Status |
| --- | --- |
| `internal/bootstrap` | ABANDONED. ADR 0010 replaced it with a per-invocation cli `runner`, which now has 20 fields. |
| `internal/chat` | REPLACED by `chatservice` + `producer` + `sendquota`. The recorder use case was never extracted. |
| cli split | PARTIAL. `cli.go` is 1,394 lines. |
| runtimeauth | IMPLEMENTED. IRC still compiles a second refresh, which is unreachable from cli. |
| helix send and eventsub | IMPLEMENTED. |
| `history/sqlite` subpackage | NOT DONE. |
| `output/schema_v1` | PARTIAL. |
| config shared-vs-UI split | NOT DONE. |
| Dependency-rule tests | PARTIAL (twitch and chatservice only). |

PLAN section 10 status:

| Item(s) | Status |
| --- | --- |
| A1, A2, A3, A5, A7 | Done. |
| A4 | Done mechanically, but the semantics diverge (ARCH-031). |
| A6 | Partial (ARCH-007). |
| A10 | Partial. Files were extracted but the god type remains. |
| A11 | Done except the irc `var newSession` package global. |
| A12 | Open. |
| A13 | Partial. `twitch.Channel` has zero typed uses outside its own file and test. |
| A16 | Open (docs drift). |

Corrections applied to the reviewer's output:
- The runner has 20 fields, not 22.
- ClientOptions has 9 Helix ports, not 10.
- `"authorization_failed"` is at `chatservice/service.go:294` and `cli/consume.go:135`.
- ARCH-007 is downgraded to medium because the second refresh path is production-unreachable.
- ARCH-022 is sharpened with the contradictory non-unix `owned()` stubs.
- ARCH-026 drops the pure-taste renames (`runtimeauth.Manager`, `EventReceived`).

Added findings:
- ARCH-031: the overflow coverage semantics differ between `twi record` and the TUI recorder. This must be decided before ARCH-006 can be behavior-preserving.

Rejected: none outright. The taste-only steps inside ARCH-026 were removed.

Recommended execution order. Each phase compiles and passes `go test ./...`:

| Phase | Findings |
| --- | --- |
| P0 | ARCH-008 (archtest with ratchet allowlist), ARCH-027 (docs), ARCH-001 (ADR 0011) |
| P1 | ARCH-003 (delete dead LiveChatClient), ARCH-021 (fakes to `*test` packages) |
| P2 | ARCH-002 (extract `internal/livechat`) |
| P3 | ARCH-031 (decide overflow semantics), then ARCH-006 (`internal/capture` + typed GapReason) |
| P4 | ARCH-007, ARCH-029, ARCH-023 |
| P5 | ARCH-010, then ARCH-014 |
| P6 | ARCH-009 |
| P7 | File splits: ARCH-005, ARCH-012, ARCH-020, ARCH-024, ARCH-025, ARCH-019 |
| P8 | ARCH-004, ARCH-015, ARCH-016 |
| P9 | ARCH-017, ARCH-018, ARCH-022, ARCH-030, ARCH-011, ARCH-013, ARCH-026, ARCH-028 |

After each phase, delete the matching allowlist entries in the ARCH-008 test.

## Findings

### ARCH-001 — No recorded context map or target layering; PLAN section 9 tree is half-implemented and has diverged

- **Severity:** high
- **Category:** ddd
- **Effort:** M
- **Locations:** `PLAN.md:631-698`, `docs/architecture.md:1-35`, `docs/adr/0010-explicit-accounts-and-shared-live-runtime.md`, `internal/twitch/doc.go:1-32`

**Evidence**
- The verified graph is in the Summary.
- PLAN section 9 proposed `internal/bootstrap`, `internal/chat`, `history/sqlite` and `output/schema_v1.go`. None of them exist.
- The diagram at `docs/architecture.md:8-24` shows only cli, twitch, app, render and assets. It omits chatservice, history, producer, runtimeauth, runtimeapp, doctor and sendquota.

**Problem**
Nothing written down maps the bounded contexts or the allowed layer direction. So far every extraction (chatservice, producer, runtimeauth, history) was placed ad hoc. The UI package absorbed application and adapter code. The public DTO became the storage schema. Implementing agents have no target to converge on.

**Recommendation**
1. Write `docs/adr/0011-bounded-contexts-and-layering.md` (template in `docs/adr/`). Record this context map:

   | Context | Class | Packages | Relationship to Twitch / others |
   | --- | --- | --- | --- |
   | Chat messaging | core | `twitch`, `chatservice`, `twitch/irc`, `twitch/eventsub` | ACL; the adapters normalize |
   | Automation / Producer | core | `producer`, `sendquota`, helix send | `automation` is the published language for CLI consumers |
   | Recording / History | supporting | `history` + new `capture` | Today conformist on `twitch.Event` via `output.FromEvent` |
   | Broadcast metadata | supporting | Helix ports now in `twitch` | Conformist to Helix naming |
   | Identity & Access | generic | `auth`, `runtimeauth`, `runtimeapp`, `storage` | — |
   | Presentation | supporting | `app`, `render`, `animation`, `theme`, `emoji`, `textsafe` | — |
   | Configuration | generic | `config` | — |
   | Diagnostics | generic | `doctor`, `debuglog` | — |

2. Record the target tree by layer:

   | Layer | Packages |
   | --- | --- |
   | Entrypoint | `cmd/twi`: signals and exit |
   | Command adapters + composition root | `internal/cli` |
   | Presentation | `internal/app` (Bubble Tea shell only), with sub-model packages `internal/app/{markers,streaminfo,themesettings,palette,pickers}`; leaves `render`, `animation`, `theme`, `emoji`, `textsafe` |
   | Application | new `internal/livechat`, new `internal/capture`, new `internal/broadcast` (metadata ports + Session); existing `chatservice`, `producer`, `runtimeauth`, `runtimeapp` (no adapter imports), `doctor` |
   | Domain | `internal/twitch` (chat model, pure leaf); `internal/auth` (identity) |
   | Published language | `internal/automation` (leaf) |
   | Adapters | `twitch/{irc,helix,eventsub,jsonbody}`, `history`, `storage`, `output` |
   | Generic | new `internal/secret`, new `internal/privatefs`, `sendquota`, `config`, `debuglog` |

3. Copy the phase table from the Summary into the ADR as the strangler order.
4. In PLAN.md section 9, mark bootstrap ABANDONED (superseded by the ADR 0010 runner) and `internal/chat` REPLACED. Link ADR 0011.
5. Verification: the ADR references only packages that exist or are explicitly marked NEW.

**Target:** `docs/adr/0011-bounded-contexts-and-layering.md`, PLAN.md section 9
**Depends on:** none
**Skills:** strategic-ddd, architecture, documentation-and-adrs
**Initial-review ref:** PLAN.md section 9 "Dependency direction" and "Proposed target structure"

### ARCH-002 — internal/app is a god package: presentation mixed with application services and storage/transport adapters

- **Severity:** high
- **Category:** god-package
- **Effort:** L
- **Locations:** `internal/app/service_chat.go:1-375`, `internal/app/service_irc.go:17-127`, `internal/app/history_chat.go:18-229`, `internal/app/recording.go:13-18`, `internal/app/chat.go:12-116`, `internal/cli/dependencies.go:52-54`, `internal/cli/cli.go:1325-1394`

**Evidence**
- `app` imports `chatservice`, `history`, `output` and `automation` (verified with `go list`).
- `ServiceChatSource.handle` (`service_chat.go:234-280`) drives recorder `Ready`, `Loss`, `Lost` and `Fail`.
- `HistoryChatSource` opens SQLite through `history`.
- `ServiceIRCClient` (`service_irc.go:17-58`) wraps `chatservice` and replays runtime joins.
- cli uses these from app: `ChatSource`, `ChatRecorder`, `ClientOptions`, `SendRequest`/`SendResult`, the `NewServiceIRCClient`/`NewServiceChatSource`/`NewHistoryChatSource` constructors, `LiveChatTransportFactory`, `RunClientWithOptions`, `RunMockWithOptions`, and the test-only `NewFakeChatClient`.

**Problem**
The presentation context owns transport-session adaptation, capture orchestration and a SQLite reader. A change to capture semantics means editing the UI package. app cannot be built without history/SQLite. This contradicts `docs/code-style.md:20` and `docs/architecture.md:31-33`.

**Recommendation**
1. Pin first: `go test ./internal/app ./internal/cli` green. Note which app tests cover `ServiceChatSource`, `ServiceIRCClient` and `HistoryChatSource` (`grep -ln 'NewService\|NewHistoryChatSource' internal/app/*_test.go`).
2. Create `internal/livechat/doc.go`, documenting that the package must not import bubbletea, lipgloss, `internal/app`, `internal/render`, `internal/animation` or `internal/theme`.
3. Move files mechanically, as one commit per file group:

   | From (app) | To (livechat) | Contents and renames |
   | --- | --- | --- |
   | `chat.go` | `ports.go` | `ChatSource`→`Source`, `ChatSender`→`Sender`, `ChannelJoiner`, `MembershipSource`, `UserStateSource`, `MessageDropCounter`, `ModerationSource`, `ConnectionState`, `ConnectionStatus`, `SendRequest`, `SendResult` |
   | `recording.go` | `recorder.go` | `ChatRecorder`→`Recorder` |
   | `service_chat.go` | `service_source.go` | |
   | `service_irc.go` | `irc_source.go` | |
   | `history_chat.go` | `history_source.go` | |
   | helpers in `live_chat.go` | `events.go`, `errors.go` | `stateFromConnectionEvent`, `messageFromNotice`, `messageFromUserNotice`, `noticeDisplayFragments`, `credentialSafeDetail`, `credentialSafeSendError`, `isRateLimited`, `redactCredentialText`, `nonEmptyStrings`, `ErrLiveChatDisconnected`, `ErrLiveChatClientClosed`, `LiveChatTransportFactory`→`TransportFactory` |

   Export `credentialSafeDetail` as `livechat.SafeDetail`, because app still uses it in `command_palette.go`, `channel_picker.go` and `system_notification.go`. Keep `nonEmptyStrings` duplicated in app if `mouse.go` and `tabs.go` still need it; it is 6 lines.
4. Add `internal/app/livechat_aliases.go` with type aliases (`type ChatSource = livechat.Source`, etc.) so cli compiles unchanged for one commit.
5. Switch cli imports to livechat, then delete the alias file.
6. Add livechat rules to the ARCH-008 test.
7. After ARCH-006, livechat forwards events to `capture.Recorder.Observe` instead of calling recorder methods.
8. Verification: `go build ./... && go test ./internal/app ./internal/livechat ./internal/cli && go test -race ./internal/livechat`. Then `go list -deps ./internal/app | grep -c internal/history` must print 0.

**Target:** `internal/livechat/{doc,ports,recorder,service_source,irc_source,history_source,events,errors}.go`
**Depends on:** ARCH-003, ARCH-008
**Skills:** strategic-ddd, refactoring-guru, clean-code-guard
**Initial-review ref:** PLAN.md section 10 A1, A10

### ARCH-003 — live_chat.go (1,222 lines): LiveChatClient is dead production code superseded by chatservice

- **Severity:** high
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/app/live_chat.go:37-1222`, `internal/app/debug.go:83-100`, `internal/cli/dependencies.go:52-54`, `docs/architecture.md:151`

**Evidence**
- `LiveChatClient` (`live_chat.go:37`), `NewLiveChatClient` (106), `NewLiveChatClientWithOptions` (110), `NewRestartableLiveChatClient` (125) and `NewRestartableLiveChatClientWithOptions` (129) have no non-test callers.
- References by file: `app/live_chat_test.go` 58, `app/live_recording_test.go` 1, `cli/cli_test.go` 18.
- Production uses `app.NewServiceIRCClient` (`cli/dependencies.go:53`).
- `debug.go:83-100` holds four `LiveChatClient` debug methods.
- Live code still uses private helpers defined in `live_chat.go`, including `stateFromConnectionEvent` (951), `messageFromNotice` (1005), `messageFromUserNotice` (1021), `isRateLimited` (1106) and `credentialSafeSendError` (1110). The full list is in step 1.
- `docs/architecture.md:151` reads "Existing TUI lifecycle facades preserve compatibility."

**Problem**
About 1,200 production lines and about 1,700 test lines keep a second session lifecycle alive after ADR 0010 replaced it. Readers cannot tell which lifecycle is real. Fixes risk landing in the dead path.

**Recommendation**
1. Move the shared helpers to new files in app first, as a pure move:
   - `app/live_events.go`: `stateFromConnectionEvent`, `messageFromNotice`, `messageFromUserNotice`, `noticeDisplayFragments`
   - `app/credential_safe.go`: `credentialSafeDetail` (1125), `credentialSafeSendError`, `isRateLimited`, `redactCredentialText` (1153), `credentialRedactor` (33), `nonEmptyStrings` (1157), `ErrLiveChatClientClosed`, `ErrLiveChatDisconnected` (95-96)
   - `app/transport.go`: `LiveChatTransportFactory` (85)

   If ARCH-002 runs in the same PR, move them straight into livechat instead.
2. Triage each test in `live_chat_test.go` and `live_recording_test.go`:
   - (a) If it covers behavior `ServiceIRCClient`/`ServiceChatSource` must keep, port it to `ServiceIRCClient` with a fake `chatservice.Reader` factory. Such behavior includes runtime join replay after reconnect, recorder `Lost` on reconnect, drop counting, auth-failure state and send results.
   - (b) Otherwise delete it.
   - Record the mapping in the PR description.
3. In `cli_test.go`, replace the 18 `NewLiveChatClient*`/`NewRestartableLiveChatClient*` uses with `app.NewServiceIRCClient` or `app.NewFakeChatClient`. The `r.newLiveChatClient` override already returns `app.ChatSource`.
4. Delete `LiveChatClient`, `LiveChatClientOptions`, `liveChatSession`, the four constructors, `debug.go:83-100`, and constants used only by `LiveChatClient` (check each with `grep -rn` before deleting).
5. Delete the sentence at `docs/architecture.md:151`.
6. Verification: `go vet ./... && go test ./internal/app ./internal/cli && go test -race ./internal/app`. `grep -rn LiveChatClient internal` must return only `LiveChatTransportFactory`, or nothing after ARCH-002.

**Target:** deletion in `internal/app`; new `internal/app/{live_events,credential_safe,transport}.go`
**Depends on:** none (ARCH-008 recommended first)
**Skills:** refactoring-guru, clean-code-guard, rust-systems-contracts (goroutine ownership)
**Initial-review ref:** PLAN.md section 10 A1, A15

### ARCH-004 — shellModel god type: 300 methods across 38 files; feature state structs are anemic, with their behavior on shellModel

- **Severity:** high
- **Category:** god-type
- **Effort:** XL
- **Locations:** `internal/app/shell.go:74-160`, `internal/app/shell.go:792-868`, `internal/app/misc.go`, `internal/app/stream_info.go`, `internal/app/command_palette.go`, `internal/app/category_picker.go`, `internal/app/channel_picker.go`, `internal/app/theme_settings.go`

**Evidence**
- `grep -h '^func (m \*\?shellModel)' internal/app/*.go` over non-test files gives 300 methods in 38 files.
- Methods per file: shell.go 79, command_palette.go 16, stream_info.go 14, status_metrics.go 11, composer.go 11, category_picker.go 11, debug.go 10, mouse.go 9, misc.go 9, channel_picker.go 9.
- The struct (`shell.go:74-160`) groups state as `display`, `panes`, `frames`, `activity`, `metrics`, `runtime` and `emotes`.
- It holds 8 overlay/tab states: `palette`, `themeSettings`, `emotePicker`, `channelPicker`, `categoryPicker`, `mentionAutocomplete`, `streamInfo`, `misc`.
- It holds about 30 loose fields, including `selfBroadcasterID` and `followedChannelList`.
- `updateAsyncResults` (`shell.go:792`) routes feature messages for every overlay.

**Problem**
This is a Large Class with Feature Envy and Shotgun Surgery. Every new feature adds fields, a switch case and methods on the root type. Every feature can mutate every other feature's state. Features cannot be unit-tested without the whole shell.

**Recommendation**
Run this after ARCH-005 (file split) and ARCH-014 (broadcast.Session). Do one feature per PR.
1. Pin: `go test ./internal/app` (goldens), `go test -run xxx -bench . ./internal/app` against the budgets in `docs/tui-performance.md`.
2. Start with concrete types. Introduce an interface only when the second feature needs the same shape. The target shape per feature is:
   - `type Model struct{...}`
   - `func (m Model) Update(msg tea.Msg, env Env) (Model, tea.Cmd, bool)`
   - `func (m Model) View(width, height int, p theme.Palette) string`

   Here `Env` is a small struct: lifetime ctx, palette, active channel, self login, `*broadcast.Session`.
3. Extraction order (least coupled first):
   1. `internal/app/markers`: from `misc.go`, move `miscState` plus `scheduleMiscLoad`, `applyMiscLoaded`, `scheduleCreateMarker`, `applyMiscMarkerCreated`, `handleMiscKey`, `moveMiscSelection`, `miscView`, `miscLines`, `miscMarkerLines`, `formatMarkerPosition`. Rename misc to markers.
   2. `internal/app/streaminfo`: `stream_info.go` + `category_picker.go`.
   3. `internal/app/themesettings`: `theme_settings.go`.
   4. `internal/app/palette`: `command_palette.go`. It emits typed intent messages instead of calling shell methods.
   5. `internal/app/pickers`: `channel_picker.go`, `emote_picker.go`, `mention_autocomplete.go`.
4. shellModel keeps one field per sub-model and delegates. Feature messages are defined in the sub-package and routed by type switch to that sub-model only.
5. No sub-package may import `internal/app`. Add that rule to ARCH-008.
6. Stop condition: shellModel has fewer than about 120 methods, and `updateAsyncResults` has no feature-specific cases.

**Target:** `internal/app/{markers,streaminfo,themesettings,palette,pickers}/`
**Depends on:** ARCH-005, ARCH-014
**Skills:** refactoring-guru, clean-code-guard, frontend-ui-engineering
**Initial-review ref:** PLAN.md section 10 A10

### ARCH-005 — shell.go god file (2,912 lines): split map

- **Severity:** high
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/app/shell.go:1-2912`

**Evidence**
- Verified anchors: `RunClient` 431, `RunClientWithOptions` 437, `newShellModel` 504, `Update` 608, `updateAsyncResults` 792, `statusLine` 883, `sidebarView` 1205, `helpView` 1684, `selectReplyMessage` 2721, `fitBlock` 2905.
- The file covers at least 12 responsibilities: runtime entry, update routing, stream ingestion, reveal scheduling, status bar, chat viewport, grouping/styling, sidebar, activity, help, composer edits, reply mode.

**Problem**
Edits conflict, and the real seams that ARCH-004 needs are hidden.

**Recommendation**
This is a pure move inside package `app` with no signature changes. Before each move, re-derive the exact ranges with `grep -n '^func \|^type \|^const \|^var ' internal/app/shell.go`, because the line ranges below are approximate. Run `go build ./... && go test ./internal/app` after each step.

| # | Target file | Contents (approx. lines) |
| --- | --- | --- |
| 1 | `shell_model.go` | `ClientOptions`, `fdWriter`, `shellModel`, `twitchServices`, the grouped state types, shellTab/shellFocus/composer types and msgs, `newShellModel`, `newLiveModelWithClock*`, `Init` (52-430, 504-607) |
| 2 | `shell_run.go` | `RunClient`, `RunClientWithOptions`, `splashDeadline`, `programOptions`, `isInteractiveTerminal` (431-503 plus helper) |
| 3 | `shell_update.go` | `Update`, `updateTimers`, `updateAsyncResults`, `droppedMessageCount` (608-635, 742-868) |
| 4 | `chat_stream.go` | `updateChatStream`, `markStreamClosed`, receive/next*Command helpers (636-741, about 2087-2198) |
| 5 | `chat_ingest.go` | `applyModeration`, `applyUserState`, `ingestMessage`, `enqueueMessage`, system-notification helpers (about 2199-2388) |
| 6 | `reveal_schedule.go` | reveal/frame scheduling, `batchNonNil`, `withAsyncAssetCommands` (about 2389-2573) |
| 7 | `status_line.go` | status constants, `statusLine` and badge/run helpers (about 869-1046) |
| 8 | `chat_view.go` | chat viewport, empty states, row windowing (about 1047-1204, 1428-1583) |
| 9 | `message_groups.go` | author grouping, message group styling, render options, author meta (about 1584-1672, 1812-2014, 2574-2662) |
| 10 | append to `sidebar.go` | `sidebarView`, channel status helpers (1205-1249, about 1341-1427) |
| 11 | append to `activity.go` | `activityLogView`, `activityLogLine`, `activityKindGlyph` (about 1250-1340) |
| 12 | `help.go` | `helpView`, `helpLineRuns`, `helpLines` |
| 13 | append to `composer.go` | `insertComposerText`, `truncateRunesAtClusterBoundary`, `deleteComposerRune` |
| 14 | `reply.go` | `selectReplyMessage` through `replyContextLine` |
| 15 | `focus_scroll.go` | `cycleFocus`, filter toggles, `scrollBy`, `clampScroll`, `maxScrollOffset`, `focusName`, `activeChannelState`, `activeChannelName` |
| 16 | `text_fit.go` | `clampMin`, `fitLine`, `terminalRowString`, `backgroundStyledLine`, `visibleRows`, `fitBlock` |

Target: no file above about 450 lines. Split `shell_test.go` along the same names (ARCH-028). Verification: `wc -l internal/app/*.go | sort -rn | head` shows nothing above about 600 lines apart from transitional files, and `go test ./internal/app` passes.

**Target:** `internal/app/{shell_model,shell_run,shell_update,chat_stream,chat_ingest,reveal_schedule,status_line,chat_view,message_groups,help,reply,focus_scroll,text_fit}.go`
**Depends on:** ARCH-003 (recommended, to cut the noise)
**Skills:** refactoring-guru, code-perfection
**Initial-review ref:** PLAN.md section 2 largest files; section 10 A10

### ARCH-006 — Recording (capture) use case is implemented three times; gap-reason semantics are bare string literals in 9 places

- **Severity:** high
- **Category:** duplication
- **Effort:** L
- **Locations:** `internal/cli/record.go:165-235`, `internal/history/attachment.go:99-327`, `internal/app/service_chat.go:229-370`, `internal/cli/consume.go:131-145`, `internal/chatservice/service.go:193`, `internal/chatservice/service.go:294`, `internal/history/attachment.go:275`

**Evidence**
There are three implementations:
1. `cli/record.go:174-217` calls `store.BeginCapture`, `store.EndCapture` and `store.AddGap` directly, and branches on `e.Reason == "upstream_overflow"` (211).
2. `history.Attachment` has `Ready` (223), `Lost` (247), `Loss` (264), `Fail` (287) and `ChannelLost` (308). Its drain loop uses `goto drained` (134, 144, 148, 151).
3. `app/service_chat.go:234-275` maps `chatservice.EventGap` onto the recorder through anonymous type assertions:
   - `interface{ Fail(error) }` at 230
   - `interface{ Loss(context.Context, time.Time, time.Time, uint64) error }` at 255
   - `interface{ ChannelLost(...) }` at about 356

The `"upstream_overflow"` literal appears 7 times:
- `chatservice/service.go:193`
- `app/service_chat.go:247, 254, 269`
- `cli/record.go:211`
- `cli/consume.go:141`
- `history/attachment.go:275`

The `"authorization_failed"` literal appears at `chatservice/service.go:294` and `cli/consume.go:135`.

**Problem**
The capture invariant lives in three copies, and the copies already diverge (ARCH-031). A typo in one reason string silently changes coverage. The recorder's real contract is hidden behind anonymous assertions: renaming `Loss` on `Attachment` disables overflow recording with no compile error.

**Recommendation**
1. Resolve ARCH-031 first. Pin with `history/acceptance_test.go`, `cli/container_recorder_test.go`, the record tests in `cli` (`grep -ln runRecord internal/cli/*_test.go`), and the recording tests ported in ARCH-003.
2. Add `internal/chatservice/gap.go`:
   - `type GapReason string`
   - constants `GapUpstreamOverflow = "upstream_overflow"` and `GapAuthorizationFailed = "authorization_failed"`, plus any others found by `grep -n 'Reason:' internal/chatservice/*.go`
   - Change `Event.Reason` to `GapReason`.

   The wire and DB values are identical. Replace all 9 literals.
3. Create `internal/capture`, with this consumer-owned port in `store.go`:
   ```go
   type Store interface {
       BeginCapture(ctx context.Context, channel, session, transport string, at time.Time) error
       EndCapture(ctx context.Context, session string, at time.Time, clean bool) error
       EndChannelCapture(ctx context.Context, channel, session string, at time.Time, clean bool) error
       AddGap(ctx context.Context, g history.Gap) error   // capture-owned Gap after ARCH-009
       AppendBatch(ctx context.Context, rs []automation.Record) error
       Heartbeat(ctx context.Context, session string, at time.Time) error
   }
   ```
   Check the exact method names and signatures against `history.Store` before writing this.
4. Add `capture.Recorder` in `recorder.go`:
   - Methods: `Observe(ctx, chatservice.Event) error`, `ChannelDisabled(ctx, channel string, at time.Time) error`, `Flush(ctx) error`, `Close(ctx) error`, `Errors() <-chan error`.
   - Move the batching/heartbeat goroutine from `Attachment.run` here, replacing the `goto` with a labelled loop or a `drain()` helper.
   - Move the ready/gap/lost rules from `Attachment` and `record.go` here.
5. Make `history.Attachment` a thin wrapper over `capture.Recorder` for one PR, then delete it.
6. In `cli/record.go`, replace the `switch e.Kind` body with `rec.Observe(ctx, e)`. Keep the exit-code mapping in cli.
7. In `livechat/service_source.go` (ARCH-002), call `rec.Observe`. The `Recorder` port shrinks to `Observe` + `ChannelDisabled`, and all anonymous assertions disappear.
8. Add a rule to ARCH-008: capture must not import app, cli, bubbletea or lipgloss.
9. Verification: `go test ./internal/capture ./internal/history ./internal/cli ./internal/app && go test -race ./internal/capture`. The grep `grep -rn '"upstream_overflow"' internal --include='*.go' | grep -v _test` must hit only `gap.go`.

**Target:** `internal/capture/{store,recorder}.go`, `internal/chatservice/gap.go`
**Depends on:** ARCH-031, ARCH-002
**Skills:** strategic-ddd, refactoring-guru, clean-code-guard, rust-systems-contracts
**Initial-review ref:** PLAN.md section 10 A3, A4

### ARCH-008 — No repo-wide import-boundary test; layering rules exist only in prose and two local tests

- **Severity:** high
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/twitch/boundary_test.go`, `internal/chatservice/boundary_test.go`, `docs/code-style.md:13-30`, `PLAN.md:631-733`

**Evidence**
- Only two boundary tests exist. `twitch/boundary_test.go` bans net/http, gempir, encoding/json and its own adapters. `chatservice/boundary_test.go` bans UI and cli packages.
- Current graph edges that violate the intended layering:
  - `runtimeauth -> twitch/helix`
  - `runtimeapp -> twitch/helix`
  - `doctor -> render, animation, theme`
  - `app -> history, output, chatservice`
  - `debuglog -> auth`
  - `producer -> runtimeauth`

**Problem**
Dependency direction is the main architecture invariant, and nothing checks it. Every planned extraction can regress silently.

**Recommendation**
1. Create `internal/archtest/imports_test.go` (package `archtest`, test file only). For each production `.go` file under `internal/` and `cmd/`, run `go/parser.ParseFile(..., parser.ImportsOnly)`, the same technique as `twitch/boundary_test.go`. Build `map[pkg]set[import]`, with test files tracked separately.
2. Add a rules table, `type rule struct{ pkg string; deny []string; why string }`, using prefix matching on `github.com/worxbend/twi/`:

   | Package(s) | Deny |
   | --- | --- |
   | `internal/twitch` (exact) | every internal package except `internal/auth`, plus net/http, net, encoding/json, `github.com/gempir`. After ARCH-010, deny `internal/auth` too. |
   | `internal/automation` | every internal package |
   | `render`, `animation`, `theme`, `emoji`, `textsafe` | `app`, `cli`, `chatservice`, `producer`, `capture`, `livechat`, `history`, `storage`, `runtime*`, `twitch/` subpackages |
   | `render` | `animation` |
   | `chatservice`, `producer`, `capture`, `livechat`, `runtimeauth`, `runtimeapp`, `broadcast` | `app`, `cli`, `render`, `animation`, `theme`, `charm.land/bubbletea`, `charm.land/lipgloss` |
   | `runtimeauth`, `runtimeapp` | `twitch/helix` |
   | `producer` | `runtimeauth` |
   | `twitch/irc`, `twitch/helix`, `twitch/eventsub` | `app`, `cli`, `chatservice`, `producer`, `capture`, `livechat`, `history`, `storage`, `config` |
   | `history` | `app`, `cli`, `chatservice`, `output`, `twitch/` subpackages |
   | `app` | `cli`, `twitch/irc`, `twitch/helix`, `twitch/eventsub`, `storage`, `modernc.org/sqlite`, `history`, `output` |
   | `config` | `app`, `cli`, `render`, `animation` |
   | `doctor` | `render`, `animation` |
   | `debuglog`, `secret`, `sendquota` | `auth`, and every internal package except `secret` |
   | any package except `cmd/twi` | `internal/cli` |
   | `internal/app/<sub>` | `internal/app` |
   | production files | any `*test` support package (ARCH-021) |

3. Add `var allowlist = map[string]string` holding today's violations, each tagged with the finding that removes it. Examples: `"internal/app -> internal/history": "ARCH-002"`, `"internal/runtimeauth -> internal/twitch/helix": "ARCH-029"`, `"internal/doctor -> internal/render": "ARCH-016"`, `"internal/debuglog -> internal/auth": "ARCH-023"`, `"internal/producer -> internal/runtimeauth": "ARCH-030"`.
4. The test fails on a new violation and on a stale allowlist entry (the edge no longer exists), so the list only ratchets down.
5. Apply a smaller rule set to test files, with their own allowlist (render tests -> `twitch/irc`; app tests -> `twitch/helix`).
6. Keep the two existing package tests, or fold them in once they are equivalent.
7. Verification: `go test ./internal/archtest` passes today with the allowlist. Temporarily adding `import _ "github.com/worxbend/twi/internal/cli"` to `internal/render` makes it fail.

**Target:** `internal/archtest/imports_test.go`
**Depends on:** none
**Skills:** architecture, strategic-ddd
**Initial-review ref:** PLAN.md section 9 "Preserve the existing internal/twitch boundary test and add dependency rules"

### ARCH-007 — Identity: IRC carries a second, production-unreachable OAuth refresh and owns the refresh type that cli credential code depends on

- **Severity:** medium (downgraded from high; the duplicate path is unreachable from cli)
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:40-80`, `internal/twitch/irc/client.go:500-546`, `internal/twitch/irc/client.go:819-925`, `internal/runtimeauth/manager.go:140-196`, `internal/cli/cli.go:97-129`, `internal/cli/cli.go:1186-1243`, `internal/cli/runtime_auth.go:46-84`, `internal/cli/credential_holder.go:46`, `internal/cli/live_data.go:68-80`

**Evidence**
- `oauthRefreshConfig.refresh` (`irc/client.go:845-850`) delegates to `c.RefreshOAuth` when set. Otherwise it posts `grant_type=refresh_token` itself (866-867).
- `runtimeauth/manager.go:145` builds the same form.
- Both production `irc.Config` constructions set `RefreshOAuth`:
  - `cli.liveIRCConfig` (`cli.go:103`) via `sharedIRCRefresh`, which always returns a non-nil function (`runtime_auth.go:66`)
  - `headlessIRCConfig` (`live_data.go:72`)

  So the IRC-owned HTTP refresh never runs in production.
- In `liveIRCConfig`, `refreshedByManager` is set to true on every successful refresh (`cli.go:106`). As a result, the `else` branch of `OnOAuthRefresh` (`holder.applyRefresh` + `persistRefreshedIRCCredentials`, `cli.go:124-127`) is unreachable in production.
- The bool is read and written sequentially inside `connectOnceWithAuthRefresh`: refresh at 512, then the persist callback at about 530. No concurrent access was observed.
- `irc.Config` still needs `RefreshToken`, `ClientID` and `ClientSecret`, but only because `oauthRefreshConfig.available()` (837-843) gates whether refresh is attempted.
- `credentialHolder.applyRefresh` takes `irc.OAuthRefresh` (`credential_holder.go:46`).
- `runtime_auth.go:54, 71` converts runtimeauth credentials into `irc.OAuthRefresh`.
- PLAN.md:735-741 asked for auth-owned refresh values.

**Problem**
Security-critical token-rotation code exists twice, and one copy is dead. That dead copy (about 110 lines of HTTP/JSON in an adapter) still gets maintenance and review attention. Client secrets flow into the IRC adapter only to compute `available()`. cli credential code depends on an adapter type. A future caller that omits `RefreshOAuth` silently gets the unmanaged refresh path, which skips runtimeauth's account lock and rotation coordination.

**Recommendation**
1. Pin: `go test ./internal/runtimeauth ./internal/cli ./internal/twitch/irc`. Find the irc tests that exercise the built-in HTTP refresh (`grep -n 'TokenURL\|HTTPClient' internal/twitch/irc/*_test.go`). Rewrite them to supply `RefreshOAuth`, or delete them.
2. Add `internal/auth/refresh.go`: `type RefreshResult struct{ AccessToken, RefreshToken Secret; TokenType string; Scopes []Scope; ExpiresAt, RefreshedAt time.Time; RefreshTokenUpdated bool }`, with the `Redactor()` method moved from `irc.OAuthRefresh`. In irc, set `type OAuthRefresh = auth.RefreshResult` for one PR.
3. In `irc.Config`, replace `RefreshToken`, `ClientID`, `ClientSecret`, `TokenURL` and `HTTPClient` with nothing: refresh is available exactly when `RefreshOAuth != nil`. Delete `oauthRefreshConfig`'s HTTP body (845-925), `available()` and the stored refresh token (`c.refresh.RefreshToken` at about 523).
4. In cli `liveIRCConfig`:
   - Delete `refreshedByManager`.
   - `OnOAuthRefresh` becomes `sharedCallback`.
   - Delete `persistRefreshedIRCCredentials` and `refreshedCredentialRecord` (`cli.go:1186-1243`) after confirming no other caller with `grep -rn persistRefreshedIRCCredentials internal`.
5. Change `credentialHolder.applyRefresh` to take `auth.RefreshResult`. Remove the `irc` import from `credential_holder.go` and `runtime_auth.go` where possible.
6. Add ARCH-008 rules: `twitch/irc` must not import `net/url`; cli files outside `compose_irc.go` must not reference `irc.OAuthRefresh`.
7. Verification: `go test -race ./internal/cli ./internal/runtimeauth ./internal/twitch/irc`. The grep `grep -rn grant_type internal --include='*.go' | grep -v _test` shows only auth (and runtimeauth until ARCH-029).

**Target:** `internal/auth/refresh.go`, `internal/twitch/irc/client.go` (or `config.go` after ARCH-024), `internal/cli/{cli,runtime_auth,credential_holder,live_data}.go`
**Depends on:** ARCH-008 (recommended)
**Skills:** security-and-hardening, strategic-ddd, refactoring-guru, rust-linux-apps (credential boundaries)
**Initial-review ref:** PLAN.md section 9 "Authentication seam"; section 10 A6

### ARCH-031 — NEW: overflow coverage semantics differ between `twi record` and the TUI recorder

- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/cli/record.go:191-218`, `internal/history/attachment.go:262-284`, `internal/app/service_chat.go:246-271`

**Evidence**
On a `chatservice.EventGap` with `Reason == "upstream_overflow"`:

| Behavior | `cli/record.go` | `history.Attachment.Loss` (via `app/service_chat.go:254-260`) |
| --- | --- | --- |
| Ends coverage? | Yes: `store.EndCapture(ctx, session, e.At, false)` (199), then re-begins for every ready channel (211-216). Coverage is split into two intervals. | No: coverage continues. |
| Which channels get a gap? | Every selected channel (`for _, ch := range o.channels`, 202), ready or not. | Ready channels only (`for channel := range a.ready`, 274). |
| Lost count attached when | `e.Lost > 0 && len(o.channels) == 1`, i.e. one *selected* channel | `len(a.ready) == 1 && lost > 0`, i.e. one *ready* channel |
| Validation | None | Rejects zero/inverted intervals and lost > MaxInt64 (269-271) |

**Problem**
The same upstream event produces different coverage rows depending on which command recorded it. `twi history` coverage queries return different interval boundaries for the same outage. A recording that starts as `twi record` and continues under the TUI recorder has inconsistent gap attribution. ARCH-006 cannot be behavior-preserving for both paths at once. needs-check: whether either difference is intentional. No ADR or comment says so.

**Recommendation**
1. Write characterization tests pinning the current output of both paths for the same event sequence: ready(a), ready(b), overflow(lost=5), message, disconnect. One test goes in `internal/cli` (record path, using a temp SQLite store) and one in `internal/history` (`Attachment`). Assert the rows from `coverage` and `gaps`.
2. Decide the canonical rule in ADR 0011 or the capture section of PLAN.md, then implement it in `capture.Recorder` (ARCH-006). Recommended rule, matching Attachment's doc comments ("Loss records known upstream loss across ready channels"):
   - Overflow records gaps for ready channels only.
   - Overflow does not end coverage.
   - The lost count is attached only when exactly one channel is ready.
3. If the CLI behavior changes, add a CHANGELOG entry under the record command, because `twi history` coverage output changes.
4. Verification: both characterization tests target `capture.Recorder` and agree.

**Target:** `internal/capture/recorder.go` (via ARCH-006); tests in `internal/cli/record_test.go` and `internal/history/attachment_test.go`
**Depends on:** none (must precede ARCH-006)
**Skills:** doubt-driven-development, test-driven-development, strategic-ddd
**Initial-review ref:** PLAN.md section 5 "Coverage and replay-follow"; section 10 A4

### ARCH-009 — Published language (automation.Record JSON DTO) is reused as the SQLite persistence schema and as the internal recorder port

- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/automation/records.go:32-70`, `internal/history/store.go:340-460`, `internal/history/query.go`, `internal/history/search.go`, `internal/output/encode.go`, `internal/app/recording.go:13-18`, `internal/app/history_chat.go:169-229`

**Evidence**
- `history/store.go:434` stores `payload, e := json.Marshal(r)` of `automation.Record`.
- SQL filters on public JSON paths (`json_extract(payload,'$.author.id')`, 398 and 484).
- `automation.Record` has the storage-only `Sequence int64 json:"-"` (records.go:68), which `store.go` sets at 347-355 and 452.
- Persistence rules use string literals: `r.Type == "send_result" || r.Source == "local"` (367), `r.TimeSource = "received"` (381), `r.Source = "history"` (383).
- The translator `output.FromEvent` (twitch.Event to automation.Record) sits in the encoder package. It is called from `cli/record.go`, `cli/consume.go`, `app/service_chat.go` and `app/live_chat.go`.

**Problem**
A change for public consumers (ADR 0007 output contract) becomes a database migration. Storage needs such as `Sequence` leak into the public DTO.

**Recommendation**
1. Pin: `history/acceptance_test.go`, `history/redaction_migration_test.go`, `output/encode_test.go`, `cli/data_contract_test.go`.
2. Move `output.FromEvent` to `internal/capture/translate.go` as `ToRecord`, keeping the signature. Leave `output.FromEvent` as a one-line forwarder for one PR. `output` then only encodes.
3. In history, add `type StoredRecord struct{ Seq int64; Record automation.Record }`. Return it from the query/snapshot/search functions that currently set `Record.Sequence`, and update callers in cli and app. Then delete `automation.Record.Sequence`. The JSON payload is unchanged because the field was `json:"-"`.
4. Add typed constants in automation for the persisted discriminators: `RecordTypeSendResult`, `SourceLocal`, `SourceHistory`, `TimeSourceReceived`. Replace the literals at `store.go:367-383`.
5. YAGNI: introduce a history-owned row struct with a mapper only when the next public schema change forces it. Record that decision in ADR 0011.
6. Verification: `go test ./internal/history ./internal/output ./internal/cli`. The grep `grep -rn 'Sequence' internal/automation` returns nothing.

**Target:** `internal/capture/translate.go`, `internal/history` (`StoredRecord`), `internal/automation` (constants)
**Depends on:** ARCH-006
**Skills:** strategic-ddd, refactoring-guru
**Initial-review ref:** PLAN.md section 9 "output/schema_v1.go", "history/sqlite"; ADR 0007

### ARCH-010 — internal/twitch mixes three contexts: chat messaging, broadcast metadata (Helix ports) and identity token types

- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/twitch/doc.go`, `internal/twitch/token_validation.go`, `internal/twitch/fake_token_validator.go`, `internal/twitch/channel.go`, `internal/twitch/marker.go`, `internal/twitch/clip.go`, `internal/twitch/follower.go`, `internal/twitch/subscription.go`, `internal/twitch/stream.go`, `internal/twitch/game.go`, `internal/twitch/user.go`, `internal/twitch/followed_channel.go`, `internal/twitch/moderated_channels.go`, `internal/twitch/client.go:219`

**Evidence**
- Chat ports: `ChatClient`, `ChannelJoiner` (`client.go:36-39`), `EventDropCounter`.
- Broadcast metadata ports in Helix vocabulary: `ChannelManager`, `MarkerManager`, `ClipManager`, `FollowerLookup`, `SubscriptionLookup`, `StreamLookup`, `GameLookup`, `UserLookup`, `FollowedChannelLookup`, `ModeratedChannelLookup`.
- Identity: `TokenValidator`, `TokenCredentials` (includes `ClientSecret`), `TokenScope = auth.Scope`.
- `twitch` imports `auth` only for these identity types.
- `RawEvent.TODO string` (`client.go:219`) is filled with the sentence `rawEventTODO` (`irc/normalize.go:18, 53, 265`) and logged as `todo_present` (`app/debug.go:212`).

**Problem**
"Twitch" is the platform, not a bounded context. The three parts change for different reasons and have different consumers. The domain package carries secrets and depends on the OAuth package. A struct field named `TODO` that carries prose is a smell that leaks into debug output.

**Recommendation**
1. Identity to auth: move `TokenValidator`, `TokenCredentials`, `TokenValidationStatus`/`Result`, `TokenIdentity`, `RefreshAvailable` and `MissingScopes` to `internal/auth/token_validation.go`. Leave aliases in twitch for one PR (`type TokenValidator = auth.TokenValidator`). Migrate the callers (`grep -rln 'twitch\.Token' internal`), then delete the aliases. After this, `go list -deps ./internal/twitch` shows no `internal/` package.
2. Create `internal/broadcast` with `doc.go`. Move `channel.go`, `marker.go`, `clip.go`, `follower.go`, `subscription.go`, `stream.go`, `game.go`, `user.go`, `followed_channel.go` and `moderated_channels.go`, using the same alias-then-delete steps. helix implements broadcast ports; app consumes them via ARCH-014.
3. twitch keeps `messages.go`, `client.go`, `channel_name.go`, `chat_asset.go` and `errors.go`.
4. Replace `RawEvent.TODO string` with `Unhandled bool`. Set it in `irc/normalize.go`, and log `unhandled` instead of `todo_present` in `app/debug.go:212`. Delete `rawEventTODO`.
5. Update `twitch/doc.go`. Add a `broadcast` rule to ARCH-008: stdlib only.
6. Verification: `go build ./... && go test ./...`, then `go list -f '{{.Imports}}' ./internal/twitch`.

**Target:** `internal/broadcast/`, `internal/auth/token_validation.go`, `internal/twitch` (chat only)
**Depends on:** ARCH-008
**Skills:** strategic-ddd, refactoring-guru
**Initial-review ref:** PLAN.md section 2 "Domain and adapters"; ADR 0002

### ARCH-011 — Optional capabilities discovered by anonymous interface assertions; the chat-source port has three names

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/chatservice/service.go:155`, `internal/chatservice/service.go:308`, `internal/app/service_chat.go:230`, `internal/app/service_chat.go:255`, `internal/app/service_chat.go:355-358`, `internal/twitch/irc/client.go:495`, `internal/cli/cli.go:1137-1154`, `internal/app/command_palette.go:72-74`, `internal/twitch/client.go:36-39`, `internal/app/channel_state.go:136`

**Evidence**
Anonymous assertions:
- `client.(interface{ UnavailableChannels() []string })` (`service.go:155`)
- `client.(interface{ TerminalError() error })` (308)
- `recorder.(interface{ Fail(error) })` (`service_chat.go:230`)
- `recorder.(interface{ Loss(...) })` (255)
- `recorder.(interface{ ChannelLost(...) })` (about 356)
- `client.(interface{ ConnectContext(context.Context) error })` (`irc/client.go:495`)
- `store.(interface{ Path() string })` and siblings (`cli.go:1137`)

Read ports:
- `twitch.ChatClient`
- `chatservice.Reader`
- `app.ChatSource` / `ChatSender` / `ChatClient`

Leaving a channel has three names: `twitch.ChannelJoiner.Depart`, `app.ChannelJoiner.PartChannel` and `channelStateSet.close` (`channel_state.go:136`).

**Problem**
If an implementer renames a method such as `TerminalError` or `Loss`, the behavior silently turns off with no compile error. The capabilities are invisible in go doc.

**Recommendation**
1. Name each capability as an exported interface in the consumer package:
   - `chatservice/capabilities.go`: `UnavailableReporter`, `TerminalErrorReporter`
   - livechat (ARCH-002): `Reconnecter`, moved from `command_palette.go:72-74`
   - `storage`: `Located interface{ Path() string; StoreLabel() string; StoreLocation() string }`
   - irc (unexported): `contextConnector` for gempir's `ConnectContext`
2. Add compile-time assertions in tests, to avoid adapter-to-application imports. For example, `internal/twitch/irc/capabilities_test.go` holds `var _ chatservice.TerminalErrorReporter = (*irc.Client)(nil)`. Check first which type implements each capability with `grep -rn 'func (.*) TerminalError\|func (.*) UnavailableChannels' internal`.
3. The recorder assertions disappear with ARCH-006.
4. Rename `twitch.ChannelJoiner.Depart` to `Part`, keeping a forwarding `Depart` for one PR. Update the irc, eventsub and managed_session implementers. Rename `channelStateSet.close` to `part`.
5. Verification: `go vet ./... && go test ./...`. The grep `grep -rn 'interface{ *[A-Z][a-zA-Z]*(' internal --include='*.go' | grep -v _test` returns nothing.

**Target:** `internal/chatservice/capabilities.go`, `internal/livechat/ports.go`, `internal/storage/store.go`
**Depends on:** ARCH-002, ARCH-006 (for the recorder part)
**Skills:** clean-code-guard, strategic-ddd, rust-systems-contracts
**Initial-review ref:** PLAN.md section 9 "Ports, Liskov substitution"

### ARCH-012 — cli.go god file (1,394 lines, grew from the PLAN baseline of 1,160): split map

- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/cli/cli.go:1-1394`

**Evidence**
- Verified anchors: `liveIRCTransportFactory` 89, `liveIRCConfig` 97, `newHelixAdapter` 175, `runLiveChatSessionContext` 486, `runConfig` 757, `customProfileName` 818, `runDoctorContext` 994, `persistRefreshedIRCCredentials` 1186, `channelKeys` 1317, `runHistoryChat` 1325, `runServiceChat` 1349.
- Orphaned comment: `cli.go:131-138` documents `newLiveClientOptionsWithHolder`, which lives in `dependencies.go:55`.
- The comment at about 565 names `resolveLiveChatIdentity`; the function is `resolveLiveChatIdentityContext`.

**Problem**
One file mixes the composition root (Helix factories), six command handlers and credential persistence.

**Recommendation**
This is a pure move in package `cli`. Re-derive ranges with `grep -n '^func \|^const \|^var \|^type ' internal/cli/cli.go` and run `go test ./internal/cli` after each step.

| # | Target file | Contents |
| --- | --- | --- |
| 1 | `usage.go` | usage const (about 32-88) |
| 2 | `compose_irc.go` | `liveIRCTransportFactory`, `liveIRCConfig` |
| 3 | `compose_helix.go` | Helix consts, `twitchAPIConfigured`, `newHelixAdapter`, every `new*Lookup`/`new*Manager`, `newEmoteIndex`, `newStreamStatusResolver`. Move the comment at 131-138 to `dependencies.go:55` beside its symbol. |
| 4 | `run.go` | `Run`, `RunContext` |
| 5 | `chat.go` | `chatOptions`, `parseChatFlags`, `chatConfig`, `runChatContext`, `runMockChatContext`, `runLiveChatSessionContext`, `runHistoryChat`, `runServiceChat`, `channelFlags`, `channelKeys` |
| 6 | `chat_identity.go` | `resolveLiveChatIdentityContext` (fix the comment name), `validateLiveChatConfig`, `validateLiveChatToken`, `staleUsernameWarning`, `newTwitchSecretRedactor`, `liveTokenValidation*` |
| 7 | `config_cmd.go` | `configFlagUsage`, `addConfigFlag`, `parseConfigPathFlag`, `loadConfigOrReport`, `reportLoadConfigError`, `runConfig` |
| 8 | `theme_cmd.go` | `customProfileName`, `runProfile*`, `validHexColor` |
| 9 | `doctor_cmd.go` | `runDoctorContext`, `printDoctorCheck`, `credentialFileDoctorCheck` |
| 10 | `credentials.go` | `credentialLoadStatus`, `applyStoredCredentials`, `refreshCapabilityWarning`, `credentialPrecedenceHint`, `credentialStore*`, `applyCredentialRecord`, `credentialStoreUnavailableMsg`. `persistRefreshedIRCCredentials` and `refreshedCredentialRecord` are deleted by ARCH-007. |

Split `cli_test.go` the same way (ARCH-028). Verification: `wc -l internal/cli/*.go` shows no file above about 450 lines, and `go test ./internal/cli` passes.

**Target:** `internal/cli/{usage,compose_irc,compose_helix,run,chat,chat_identity,config_cmd,theme_cmd,doctor_cmd,credentials}.go`
**Depends on:** none (ARCH-007 removes about 60 lines first, if done before)
**Skills:** refactoring-guru, code-perfection
**Initial-review ref:** PLAN.md section 9 "internal/cli" tree; section 10 A8

### ARCH-013 — cli runner is a 20-field god struct; optional params passed as variadics; concrete type assertion on an injected port

- **Severity:** medium
- **Category:** god-type
- **Effort:** M
- **Locations:** `internal/cli/dependencies.go:21-44`, `internal/cli/cli.go:486`, `internal/cli/cli.go:540-552`, `internal/cli/cli.go:1325`, `internal/cli/cli.go:1349-1394`, `internal/cli/producer_bootstrap.go:138-153`

**Evidence**
- `runner` (`dependencies.go:22-43`) has 20 fields across producer, record, account, live chat, doctor (5), credential stores (2), login (6) and setup.
- Variadic optional parameters: `runLiveChatSessionContext(..., settings ...chatOptions)` (486) and `runHistoryChat(..., allowSend ...bool)` (1325).
- `cli.go:545`, `if ircSource, ok := client.(*app.ServiceIRCClient); ok`, asserts a concrete type on the value returned by the injectable `r.newLiveChatClient`. Any other `ChatSource` gets "acknowledged sends require the shared IRC source" (549).
- Three near-identical wrappers: `historySendingSource`, `serviceSendingSource`, `ircSendingSource` (`producer_bootstrap.go:138-153`).

**Problem**
Every test has to know about unrelated factories. Variadic optional arguments and bool flags hide meaning at the call site. The concrete assertion breaks the very substitutability the runner exists to provide (ADR 0010).

**Recommendation**
1. Pin with `cli/dependencies_test.go` and the chat tests in `cli_test.go`.
2. Group the fields into embedded structs, so tests override one group:
   - `chatDeps{newLiveChatClient, newLiveClientOptionsWithHolder, runLiveChat, newLiveTokenValidator}`
   - `loginDeps{newLoginFlow, newDeviceLoginFlow, newLoginContext, newLoginCallbackWaiter, openLoginBrowser, browserExitGracePeriod, setupInput}`
   - `doctorDeps{newDoctorTokenValidator, doctorReachabilityProbe, doctorCacheDir, buildDoctorReport}`
   - `dataDeps{producerDelivery, recordReader}`
   - `storeDeps{newCredentialStore, newNamedCredentialStore, account}`

   Field promotion keeps the existing `r.x` accesses compiling.
3. Make the options required: `runLiveChatSessionContext(ctx, cfg, stdout, stderr, opts chatOptions)` and `runHistoryChat(ctx, cfg, path, stdout, stderr, opts chatOptions)`. Callers with no options pass `chatOptions{}`.
4. Replace the concrete assertion with a capability interface: `type acknowledgedSender interface{ SendAcknowledged(...) }`, with the method set taken from what `ircSendingSource` uses. Assert on that interface, then collapse the three wrappers into one generic `sendingSource{Source; Sender}`.
5. Extract `openRecorder(ctx, path, channels, transport, stderr) (rec, closeFn func() int, code int)` and use it in both chat paths. This removes the duplicated open/defer/`result = 7` block.
6. Verification: `go test -race ./internal/cli`.

**Target:** `internal/cli/dependencies.go`, `internal/cli/chat.go`, `internal/cli/producer_bootstrap.go`
**Depends on:** ARCH-012, ARCH-002
**Skills:** clean-code-guard, code-complete, refactoring-guru
**Initial-review ref:** PLAN.md section 10 A11; ADR 0010

### ARCH-014 — TUI receives 9 separate Helix ports (ClientOptions/twitchServices) and does broadcast application logic itself

- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/app/shell.go:52-68`, `internal/app/shell.go:160-200`, `internal/app/broadcaster.go`, `internal/app/stream_info.go:103`, `internal/app/misc.go:74`, `internal/app/misc.go:126`, `internal/app/clip.go:155`, `internal/app/channel_metrics.go:57`, `internal/app/channel_picker.go:85`, `internal/cli/dependencies.go:55-70`

**Evidence**
- `ClientOptions` (`shell.go:52-68`) has 15 fields. Nine are Helix ports: `StreamStatusResolver`, `ChannelManager`, `GameLookup`, `UserLookup`, `MarkerManager`, `FollowerLookup`, `SubscriptionLookup`, `ClipManager`, `FollowedChannels`. They are mirrored in `twitchServices`.
- `resolveBroadcasterID` is called from 6 sites in 5 files (listed in Locations). Each site repeats the nil-service check, the timeout and the `selfBroadcasterID` cache handling.

**Problem**
The broadcast use cases live in Bubble Tea methods, so they cannot be reused by CLI commands or tested without the shell. The options bag is a Long Parameter List / Data Clump that grows with every Helix feature.

**Recommendation**
1. After ARCH-010, add `internal/broadcast/session.go`:
   - `type Session struct` holding the 9 ports, `self` login, `mu sync.Mutex` and the cached `selfID`.
   - Methods: `SelfID(ctx)`, `ChannelInfo(ctx)`, `UpdateChannelInfo(ctx, upd)`, `Markers(ctx, limit)`, `CreateMarker(ctx, desc)`, `CreateClip(ctx, channel)`, `Metrics(ctx, channel)`, `FollowedChannels(ctx)`.
   - A nil port returns `ErrUnavailable{Feature, Hint}`.
2. Unit-test `Session` with fakes in `internal/broadcast/broadcasttest`.
3. `ClientOptions` replaces the 9 ports with `Broadcast *broadcast.Session`. cli builds it in `compose_helix.go`.
4. Migrate one feature per PR (misc/markers, stream_info, clip, channel_metrics, channel_picker). Each `tea.Cmd` closure calls `Session`, and the UI keeps only state and rendering. Delete `app/broadcaster.go` and the `twitchServices` fields as callers move.
5. Verification: `go test ./internal/broadcast ./internal/app`. The grep `grep -rn resolveBroadcasterID internal/app` returns nothing.

**Target:** `internal/broadcast/session.go`, `internal/app` `ClientOptions`
**Depends on:** ARCH-010
**Skills:** strategic-ddd, clean-code-guard, frontend-ui-engineering
**Initial-review ref:** PLAN.md section 10 A10

### ARCH-015 — Whole config.Config, secrets included, lives in the TUI model, and the TUI writes the config file synchronously in Update

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/shell.go:80`, `internal/app/display_toggles.go:70-87`, `internal/app/theme_settings.go:115-130`, `internal/config/config.go:41-48`, `docs/code-style.md`

**Evidence**
- `shellModel.effectiveConfig config.Config` (`shell.go:80`) carries `TwitchConfig{OAuthToken, RefreshToken, ClientID, ClientSecret}` (`config.go:41-48`).
- `persistDisplayPreference` calls `config.WriteNonSecretFile(cfg.Path, cfg)` synchronously (`display_toggles.go:82`).
- `persistSelectedTheme` does the same (`theme_settings.go:124`).
- Both run on the Bubble Tea update path.
- PLAN.md:788-791 asks to stop passing a large global Config into components.

**Problem**
The presentation model holds credentials it never uses, which widens the secret surface: any `%v` or `%+v` of the model in debug output leaks them. Blocking file I/O runs on the event loop. The persistence logic is written twice.

**Recommendation**
1. In config, add `type UIPreferences struct{...}` holding the FeatureConfig UI fields, plus `func (c Config) UI() UIPreferences` and `type SessionIdentity struct{ Login string; Channels []string }`.
2. Add a port in app: `type PreferencesStore interface{ SaveUI(ctx context.Context, p config.UIPreferences) error }`. cli implements it as a closure that loads the config at `cfg.Path`, merges the preferences and calls `config.WriteNonSecretFile`, so the secrets never enter app.
3. Replace both synchronous writes with one helper that returns a `tea.Cmd` emitting `prefsSavedMsg{label string; err error}`. Show the feedback in `Update`.
4. Replace `effectiveConfig` with `prefs UIPreferences` + `identity SessionIdentity`. Keep a `RunClientWithOptions(w, cfg, ...)` wrapper for one PR.
5. Pin: `display_toggles_test.go` and the theme settings tests. Adapt them to execute the returned Cmd.
6. Verification: `go test ./internal/app ./internal/cli`. The grep `grep -n 'OAuthToken\|ClientSecret' internal/app/*.go | grep -v _test` returns nothing.

**Target:** `internal/config/ui.go`, `internal/app/preferences.go`
**Depends on:** ARCH-005
**Skills:** security-and-hardening, clean-code-guard, frontend-ui-engineering, rust-linux-apps (TUI lifecycle)
**Initial-review ref:** PLAN.md section 9 "Operational principles"; section 10 A12

### ARCH-016 — Setting value sets and validation are scattered: doctor imports presentation packages to validate config, and the "custom" theme literal is repeated

- **Severity:** medium
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/doctor/doctor.go:450-480`, `internal/config/settings.go:18-60`, `internal/cli/cli.go:818`, `internal/cli/setup.go:46-47`, `internal/app/theme_settings.go:38`

**Evidence**
- `doctor.go` validates against `config.AvatarModes()` (455), `animation.Modes()` (458), `theme.PresetNames()` plus the literal `"custom"` (461), `render.LayoutModes()` (470) and `render.BadgeModes()` (473). This is the only reason `doctor` imports `animation` and `render`.
- `"custom"` appears as a literal at `doctor.go:461`, `app/theme_settings.go:38` and `cli/cli.go:818`.
- `cli/setup.go:46-47` duplicates the mode lists.

**Problem**
Knowledge of valid configuration is split across 5 packages, and config cannot report invalid values itself. The diagnostics package depends on presentation packages.

**Recommendation**
1. Add `allowed func() []string` to the `setting` struct in `config/settings.go`, nil for free-form settings. Fill it for avatar_mode, animation_mode, theme_name, message_layout and badge_mode, using string constants declared in config. config must not import render or animation.
2. Add `func (c Config) Validate() []Problem` in `config/validate.go`.
3. Declare `const ThemeCustom = "custom"` in `theme` (`config` already imports `theme`) and replace the 3 literals.
4. `doctor.unknownFeatureModes` calls `cfg.Validate()`. Remove doctor's `animation` and `render` imports, and drop the allowlist entry from ARCH-008.
5. Add a drift test in `internal/archtest` asserting that config's allowed values equal `render.LayoutModes()`, `render.BadgeModes()`, `animation.Modes()` and `append(theme.PresetNames(), theme.ThemeCustom)`.
6. Verification: `go test ./internal/config ./internal/doctor ./internal/archtest`.

**Target:** `internal/config/settings.go`, `internal/config/validate.go`, `internal/doctor/doctor.go`
**Depends on:** none
**Skills:** clean-code-guard, code-complete
**Initial-review ref:** PLAN.md section 10 A12

### ARCH-017 — Channel identity is primitive obsession: the validated value object exists but is never used as a type; "login" has two definitions

- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/twitch/channel_name.go:49-66`, `internal/twitch/messages.go:36-41`, `internal/app/channel_state.go:505-513`, `internal/twitch/irc/client.go:779-818`, `internal/config/config.go:529-531`, `internal/cli/cli.go:1317-1323`

**Evidence**
- `type Channel struct{ login string }` (`channel_name.go:51`). The grep `grep -rnE 'twitch\.Channel([^A-Za-z]|$)' internal` finds only `channel_name_test.go:75`.
- `ParseChannel` accepts ASCII `[a-z0-9_]` of length 1-25 (53-65).
- `IsLoginRune` accepts `unicode.IsLetter`/`unicode.IsDigit` (`messages.go:40-41`).
- Wrapper duplicates: `app.normalizeChannelName`/`channelKey`, `irc.normalizeChannels`/`normalizeChannel`, `config.normalizeChannels`, `cli.channelKeys`.

**Problem**
Every API takes `channel string`, so callers must remember whether the value is keyed or validated. The two login definitions contradict each other. A13 is only partly adopted.

**Recommendation**
1. Record in the glossary (ARCH-026): Channel = validated canonical login (ASCII lowercase).
2. Rename `IsLoginRune` to `IsMentionRune` if unicode mentions are intentional, which the comment at `messages.go:36` suggests. Otherwise make it ASCII-only in a separate behavior PR with normalize and render mention tests.
3. Adopt `twitch.Channel` at application boundaries first: `chatservice.Config.Channels`, `producer.Request.Channel`, history query channels and the capture selection. Parse once in cli and config, and call `String()` at adapters.
4. Delete `app.channelKey`/`normalizeChannelName` and call `twitch.ChannelKey` directly.
5. Keep irc's control-character stripping as wire safety.
6. Verification: `go test ./...`. Typed uses of `twitch.Channel` exist in chatservice and producer.

**Target:** `internal/twitch/channel_name.go` and callers
**Depends on:** ARCH-026
**Skills:** strategic-ddd, code-complete, clean-code-guard
**Initial-review ref:** PLAN.md section 10 A13

### ARCH-018 — sendquota is a hidden global dependency called directly by adapters; flag arguments and a package-level factory global

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/sendquota/quota.go:44-66`, `internal/sendquota/connection.go:17-28`, `internal/sendquota/leases.go:49-60`, `internal/twitch/irc/client.go:231`, `internal/twitch/irc/client.go:713`, `internal/twitch/irc/client.go:973-984`, `internal/twitch/irc/managed_session.go:60`, `internal/twitch/irc/producer.go:60-74`, `internal/twitch/eventsub/client.go:166`, `internal/twitch/eventsub/client.go:226`

**Evidence**
- The default-dir functions are `Acquire`, `AcquireForRole`, `AcquireConnection` and `ReserveChannels`, with `*At(dir)` twins.
- `AcquireForRole(ctx, account, channel string, role Role, fail bool, interval time.Duration)` takes a bool flag (`quota.go:52`).
- Adapters call the default-dir functions directly:
  - irc: `client.go:231`, `client.go:978`, `managed_session.go:60`
  - irc producer default: `producer.go:63, 68, 73`
  - eventsub: `client.go:166, 226`
- Connection kinds are strings (`"auth"`, `"joins"`).
- `var newSession = func(...)` (`irc/client.go:713`) is a mutable package global.
- `irc.ProducerConfig` already shows the injected form (ReserveAuth/ReserveJoin/Lease function fields).

**Problem**
Adapters reach a process-wide filesystem limiter with no seam. Tests must touch the real directory or override globals. The fail-vs-wait policy is hidden behind a boolean at the call site.

**Recommendation**
1. Add `internal/sendquota/limiter.go`:
   - `type Limiter struct{ dir string }`, `NewLimiter(dir)` and `Default() (Limiter, error)`
   - Methods: `Acquire(ctx, Permit)`, `ReserveChannels(ctx, account, channels)`, `AcquireConnection(ctx, account, ConnectionKind, n)`
   - `type Permit struct{ Account, Channel string; Role Role; Policy WaitPolicy; Interval time.Duration }`
   - `type WaitPolicy int` with `Wait` and `FailFast`
   - `type ConnectionKind string` with `ConnAuth` and `ConnJoins`

   Re-implement the existing package functions as wrappers over `Default()` for one PR.
2. `irc.Config` and `eventsub.Config` get an unexported consumer port, `quota interface{ ... }`, set through an exported `Quota` field that defaults to `sendquota.Default()` when nil. This preserves current behavior.
3. Replace `var newSession` with a `Config.NewSession` field (nil means gempir). Update the irc tests that reassign the global (`grep -n 'newSession =' internal/twitch/irc/*_test.go`).
4. cli builds one `Limiter` per invocation and passes it to irc, eventsub and producer.
5. Verification: `go test -race ./internal/sendquota ./internal/twitch/... ./internal/cli`.

**Target:** `internal/sendquota/limiter.go`, `internal/twitch/irc`, `internal/twitch/eventsub`
**Depends on:** none
**Skills:** clean-code-guard, code-complete, rust-systems-contracts
**Initial-review ref:** PLAN.md section 10 A5, A11

### ARCH-019 — chatservice.Service.run is a 260-line god function; the ReaderChanged callback blocks the service goroutine on network joins

- **Severity:** medium
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/chatservice/service.go:132-392`, `internal/chatservice/service.go:89-90`, `internal/chatservice/service.go:42-44`, `internal/app/service_irc.go:36-58`

**Evidence**
- `run` spans `service.go:132-392`. Its closures (emit, reportUnavailable, reportLoss, reconnect) share about a dozen mutable locals.
- The doc comment "SelectedChannels returns a copy of the capture selection." sits above `func Identity` (89-90). `SelectedChannels` itself is at 97.
- `ReaderChanged` is called synchronously at 127, 136, 202 and 248.
- `ServiceIRCClient.readerChanged` (`service_irc.go:36-58`) calls `joiner.Join` and `joiner.Depart` for every runtime channel under a 30s timeout, and discards errors with `_ =`.

**Problem**
This is a Long Method with temporal coupling. Network I/O inside the callback can stall upstream event draining and loss reporting during a reconnect for up to 30s. Failed rejoins are silent (needs-check: no other path surfaces them was found).

**Recommendation**
1. Pin: `go test -race ./internal/chatservice`.
2. As a pure move, extract `type runState struct{...}` holding the shared locals. Turn each closure into a method, and add `onDeadline`, `onValidate` and `onEvent` for the select arms. `run` then becomes about 30 lines. Put this in `internal/chatservice/run_state.go`.
3. Move the misplaced comment at `service.go:89` to `SelectedChannels`, and give `Identity` its own comment.
4. Document on `Config.ReaderChanged` that it must not block. In `ServiceIRCClient.readerChanged`, store the transport under the lock, then start `go c.rejoin(transport, joined, parted)` bounded by `c.parent`. Report failures through `emitState(ConnectionState{Status: ConnectionFailed, Channel: ch, ...})` instead of `_ =`.
5. Add a test where a fake joiner blocks in `Join`. `EventReceived` delivery must not be delayed.
6. Use the typed `GapReason` from ARCH-006.

**Target:** `internal/chatservice/run_state.go`, `internal/livechat/irc_source.go` (or `internal/app/service_irc.go` before ARCH-002)
**Depends on:** ARCH-006 (for GapReason only)
**Skills:** refactoring-guru, clean-code-guard, rust-systems-contracts
**Initial-review ref:** PLAN.md section 10 A15; section 9 "Observer-style hooks"

### ARCH-020 — storage/credentials.go god file (912 lines) mixes port, model, file format, filesystem hardening, errors and test fakes

- **Severity:** medium
- **Category:** god-file
- **Effort:** S
- **Locations:** `internal/storage/credentials.go:1-912`

**Evidence**
- The `CredentialStore` port is at 50.
- `MemoryCredentialStore` (416) and `FailingCredentialStore` (518) are test doubles.
- `writeCredentialFileAtomically` is at 717.
- Error types start at `credentialStoreError` (801).

**Problem**
Security-critical hardening (no-follow, ownership, atomic replace) is interleaved with JSON mapping and fakes. That makes it harder to review.

**Recommendation**
This is a pure move in package `storage`, except step 7.

| # | Target file | Contents |
| --- | --- | --- |
| 1 | `store.go` | `CredentialStore`, `CredentialRecord`, `CredentialRecordFromLoginResult`, `Redactor`, `Clone`, clone helpers |
| 2 | `file_plan.go` | `CredentialFilePlan`, `CredentialMigration`, `DefaultCredentialFilePath`, `NewCredentialFilePlan`, `Validate*` mode validators |
| 3 | `file_format.go` | `MarshalCredentialFile`, `ParseCredentialFile`, `credentialFileRecord*`, time format helpers |
| 4 | `file_store.go` | `CredentialFileStore` and its methods |
| 5 | `file_safety.go` | `checkCredentialFile`, directory validators, `writeCredentialFileAtomically`, `validateCredentialTempFile`, `syncCredentialDirectory` |
| 6 | `errors.go` | `credentialStoreError`, `credentialOperationError`, `credentialMalformedPayloadError`, `sanitizedCredentialMessage`, `credentialErrorMatches` |
| 7 | `internal/storage/storagetest` | `MemoryCredentialStore`, `FailingCredentialStore` (ARCH-021) |

Verification: `go test ./internal/storage ./internal/cli ./internal/doctor`.

**Target:** `internal/storage/{store,file_plan,file_format,file_store,file_safety,errors}.go`, `internal/storage/storagetest`
**Depends on:** none
**Skills:** refactoring-guru, security-and-hardening, rust-linux-apps (keyring/credential boundary)
**Initial-review ref:** PLAN.md section 2 largest files

### ARCH-021 — Test doubles ship in production packages and their exported API

- **Severity:** medium
- **Category:** test
- **Effort:** S
- **Locations:** `internal/twitch/fake_token_validator.go`, `internal/auth/fake_login.go`, `internal/app/fake_chat.go`, `internal/storage/credentials.go:416-551`

**Evidence**
`FakeTokenValidator`, `FakeLoginFlow`, `FakeChatClient`/`NewFakeChatClient`, `MemoryCredentialStore` and `FailingCredentialStore` are each referenced by no production file other than the one that defines them (verified by grep). `docs/code-style.md` lists "storage test fakes" as a storage responsibility.

**Problem**
The fakes inflate the production API and binary, invite misuse, and must move along with their types during the splits above.

**Recommendation**
1. Create support packages and move the files, renaming the package:
   - `internal/twitch/twitchtest` (`FakeTokenValidator`; moves to `authtest` after ARCH-010)
   - `internal/auth/authtest` (`FakeLoginFlow`, plus the clone helpers from `fake_login.go` unless production code uses them; check with grep)
   - `internal/storage/storagetest` (`MemoryCredentialStore`, `FailingCredentialStore`)
   - `internal/app/apptest`, later `internal/livechat/livechattest` (`FakeChatClient`)
2. Fix the test imports with goimports. If a fake needs unexported fields of its package, export a minimal constructor instead.
3. Add an ARCH-008 rule: production files must not import any `*test` package.
4. Update the code-style.md table (ARCH-027).
5. Verification: `go vet ./... && go test ./...`. The grep `grep -rln 'Fake\|MemoryCredentialStore' internal --include='*.go' | grep -v '_test.go\|test/'` returns nothing.

**Target:** `internal/{twitch/twitchtest,auth/authtest,storage/storagetest,app/apptest}`
**Depends on:** none (ARCH-008 recommended)
**Skills:** clean-code-guard, refactoring-guru
**Initial-review ref:** new

### ARCH-022 — Private-file and lock primitives duplicated across storage, history, sendquota and config, with contradictory checks

- **Severity:** medium
- **Category:** duplication
- **Effort:** M
- **Locations:** `internal/history/lock_unix.go:13-40`, `internal/history/lock_other.go:15`, `internal/sendquota/lock_unix.go:13-48`, `internal/sendquota/lock_other.go:15`, `internal/history/files.go`, `internal/storage/credentials.go:632-800`, `internal/config/config.go:268`

**Evidence**
- `owned(os.FileInfo)` is implemented twice for unix (`history/lock_unix.go:34`, `sendquota/lock_unix.go:44`).
- The non-unix stubs contradict each other: `history/lock_other.go:15` returns false, `sendquota/lock_other.go:15` returns true.
- `history.lockWriter` (`lock_unix.go:13-23`) opens with `O_NOFOLLOW` and flocks. It never stats the opened file for regular type, owner or mode.
- `sendquota.lock` additionally checks regular/owned/permissions (reviewer claim; confirm at `sendquota/lock_unix.go:13-43`).
- There are three atomic private writers: `config.writeFilePrivate` (268), `storage.writeCredentialFileAtomically` (717), and the sendquota journal writer (`leases.go:262`).

**Problem**
The symlink/ownership/mode rules are a security-relevant generic subdomain re-implemented 3-4 times, and the copies already diverge. A hardening fix lands in one place and misses the others.

**Recommendation**
1. Create `internal/privatefs` with build-tagged unix/other files:
   - `OpenPrivateFile(path string, flag int) (*os.File, error)` (no-follow, regular, owned, `perm&0o077==0`)
   - `EnsurePrivateDir(path string) error`
   - `WriteFileAtomic(ctx, path string, data []byte, mode fs.FileMode) error`
   - `Lock(ctx, path string, wait bool) (unlock func() error, err error)`
   - `Owned(fs.FileInfo) bool`

   Pick one documented non-unix policy for `Owned`.
2. Port the strictest implementations first (`storage.writeCredentialFileAtomically` and `sendquota.lock`). Copy their characterization tests from `storage/credentials_test.go` and the sendquota tests.
3. Migrate one package per PR: sendquota, then history, then config, then storage. In history, adopting the stricter lock check is a deliberate hardening change; call it out in the PR and the CHANGELOG.
4. Add an ARCH-008 check: no package except privatefs references `unix.Flock` or `syscall.Flock` (a file-content grep inside archtest).
5. Verification: `go test -race ./internal/privatefs ./internal/history ./internal/sendquota ./internal/storage ./internal/config`.

**Target:** `internal/privatefs/{file,dir,atomic,lock_unix,lock_other}.go`
**Depends on:** ARCH-020
**Skills:** security-and-hardening, rust-linux-apps, refactoring-guru
**Initial-review ref:** PLAN.md section 10 A18

### ARCH-024 — twitch/irc/client.go god file (984 lines) with a 149-line Connect; mixes token-endpoint HTTP, handlers, sending/roles, joins and wire safety

- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:1-984`, `internal/twitch/irc/client.go:220-368`

**Evidence**

| Lines | Contents |
| --- | --- |
| 40-80 | Config and OAuthRefresh |
| 104-150 | Client |
| 158-219 | NewClient |
| 220-368 | Connect (sendquota lease, session start, hourly validation ticker) |
| 369-455 | registerHandlers |
| 456-546 | auth-refresh connect |
| 547-624 | Send |
| 625-684 | Join/Depart |
| 685-716 | Close, `newSession` global |
| 717-752 | refresh persistence |
| 753-818 | wire safety |
| 819-925 | HTTP refresh (unreachable from cli, ARCH-007) |
| 927-984 | roles/reserveSend |

**Problem**
The long Connect interleaves leasing, session creation, validation timers and goroutine ownership. That makes reconnect and close races hard to review.

**Recommendation**
Do this after ARCH-007, which deletes about 110 lines. It is a pure move inside package `irc`.

| # | Target file | Contents |
| --- | --- | --- |
| 1 | `config.go` | `Config`, `OAuthRefresh` alias, defaults |
| 2 | `client.go` | `Client`, `NewClient`, `Close`, `currentClient`, `DroppedEvents` |
| 3 | `connect.go` | `Connect`, split into `reserveInitialLease`, `startSession` and `runValidation` (each under about 40 lines), plus `connectWithAuthRefresh` and `connectOnceWithAuthRefresh` |
| 4 | `handlers.go` | `registerHandlers` |
| 5 | `send.go` | `Send`, `actionWireText`, `requireConnected`, `reserveSend`, role helpers |
| 6 | `join.go` | `Join`, `Depart`/`Part`, `containsChannel` |
| 7 | `wire_safety.go` | `normalizeChannels`, `normalizeChannel`, `stripControlChars`, `credentialSafeError`, `redactError` |

Verification: `go test -race ./internal/twitch/irc`.

**Target:** `internal/twitch/irc/{config,client,connect,handlers,send,join,wire_safety}.go`
**Depends on:** ARCH-007, ARCH-018
**Skills:** refactoring-guru, rust-systems-contracts
**Initial-review ref:** PLAN.md section 2 change frequency; section 10 A15

### ARCH-026 — Ubiquitous language conflicts across contexts, with no glossary; transports are stringly typed

- **Severity:** medium
- **Category:** ddd
- **Effort:** M
- **Locations:** `internal/cli/cli.go:818-993`, `internal/twitch/client.go:36-39`, `internal/app/chat.go`, `internal/app/channel_state.go:136`, `internal/history/attachment.go:245-284`, `internal/chatservice/service.go:12-20`

**Evidence**
- Theme is called "profile" in the CLI (`runProfile*`, `customProfileName`), `theme_name` in config, "preset" in the theme package and "theme" in app.
- Leaving a channel is `Depart`, `PartChannel` or `close`.
- The chat source is a Client, Source or Reader.
- Loss is `Gap`, `Lost` (ends coverage), `Loss` (records an overflow), `DroppedMessages` or `DroppedEvents`.
- Transport names `"irc"`, `"eventsub"` and `"helix"` are repeated as string literals across cli, app, history, output and auth. Re-count before editing with `grep -rn '"irc"\|"eventsub"\|"helix"' internal --include='*.go' | grep -v _test`.

**Problem**
One idea has several names, so code gets reused wrongly (Lost vs Loss), and stringly-typed transports allow typos.

**Recommendation**
1. Write `docs/glossary.md`, one section per ARCH-001 context:
   - Chat: Channel, Message, Event, Part, Source
   - Capture: Coverage, Gap, GapReason, Overflow, Ready
   - Identity: Account, Login, Token, Scope, Capability
   - Presentation: Theme, Preset, Custom ("profile" is a CLI alias only)
   - Broadcast: Broadcaster, Self
2. Add `internal/automation/transport.go`: `type Transport string` with `TransportIRC`, `TransportEventSub` and `TransportHelix`. Replace the literals; the wire values are identical.
3. In capture (ARCH-006), name the operations `EndCoverage` (was `Lost`) and `RecordOverflow` (was `Loss`). Do not rename them in place in `history.Attachment`.
4. Keep the CLI command name `twi profile` (PLAN A25). Rename only identifiers: `runProfile*` to `runThemeCommand*`.

**Target:** `docs/glossary.md`, `internal/automation/transport.go`
**Depends on:** ARCH-001
**Skills:** strategic-ddd, clean-code-guard
**Initial-review ref:** PLAN.md section 2; section 10 A25

### ARCH-029 — Application packages runtimeauth and runtimeapp import the concrete helix adapter and do raw token-endpoint HTTP

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/runtimeauth/manager.go:42-53`, `internal/runtimeauth/manager.go:140-196`, `internal/runtimeapp/manager.go:15-25`

**Evidence**
- `runtimeauth.New` defaults `cfg.Validator = helix.NewOAuthTokenValidator(...)`, an `http.Client` and the token URL (42-52).
- The refresh posts the form itself (145) and decodes with `twitch/jsonbody`.
- `runtimeapp.GrantLookup.GetGrants` returns `[]helix.AuthorizationGrant` (`runtimeapp/manager.go:21`), so an adapter DTO sits in an application port.

**Problem**
The dependency direction is inverted: application depends on adapter and HTTP wire details. The adapter defines the application's language.

**Recommendation**
1. Make `runtimeauth.Config.Validator` required, or default it in cli (cli already builds helix validators in `dependencies.go`). Delete the helix import from runtimeauth.
2. Replace the inline HTTP with an injected `Refresh func(ctx context.Context, creds twitch.TokenCredentials) (auth.RefreshResult, error)`, defaulting in cli to `auth.RefreshTokens` (ARCH-007). Delete the `HTTPClient`/`TokenURL` config fields and the jsonbody import.
3. In runtimeapp, define `type Grant struct{...}` with only the fields runtimeapp reads (check with `grep -n 'Grant' internal/runtimeapp/manager.go`). cli maps `helix.AuthorizationGrant` to `runtimeapp.Grant`.
4. Remove the corresponding ARCH-008 allowlist entries.
5. Verification: `go test ./internal/runtimeauth ./internal/runtimeapp ./internal/cli`. Also `go list -deps ./internal/runtimeauth | grep helix` returns nothing.

**Target:** `internal/runtimeauth/manager.go`, `internal/runtimeapp/manager.go`, `internal/auth/refresh.go`
**Depends on:** ARCH-007
**Skills:** strategic-ddd, clean-code-guard
**Initial-review ref:** PLAN.md section 9 "Authentication seam"

### ARCH-023 — Secret/Redactor shared kernel lives inside the OAuth flow package; debuglog depends on auth only for redaction

- **Severity:** low
- **Category:** boundary
- **Effort:** S
- **Locations:** `internal/auth/secret.go:1-192`, `internal/debuglog/debuglog.go:16-61`, `internal/app/inspect.go:261`, `internal/app/live_chat.go:33`

**Evidence**
- `debuglog` uses only `auth.RedactedSecret`, `auth.Secret`, `auth.Redactor` and `auth.NewRedactor` (`debuglog.go:16, 24, 31-32, 45-46, 56-61`).
- app imports auth only for `auth.NewRedactor()` (`inspect.go:261`, `live_chat.go:33`).
- storage imports auth for `Secret`/`Redactor` too.

**Problem**
A generic kernel is packaged with a specific context. auth can never log through debuglog without creating a cycle.

**Recommendation**
1. Create `internal/secret` and move `Secret`, `NewSecret`, `Reveal`/`Present`, `Redactor`, `NewRedactor`, `WithPlaceholder` and `RedactedSecret` from `auth/secret.go` into it.
2. Keep aliases in `auth/secret.go` for one PR (`type Secret = secret.Secret`, plus wrapper funcs).
3. Migrate debuglog, storage, app, helix, irc, doctor, runtimeapp and cli. Then delete the aliases.
4. Add ARCH-008 rules: `secret` imports no internal package, and `debuglog` must not import `auth`.
5. Verification: `go test ./...`. Also `go list -deps ./internal/debuglog | grep internal/auth` returns nothing.

**Target:** `internal/secret/secret.go`
**Depends on:** none
**Skills:** strategic-ddd, security-and-hardening
**Initial-review ref:** new

### ARCH-025 — render/message.go (869 lines) mixes options, author/avatar, prefix decorations, content tokenizing and timestamps

- **Severity:** low
- **Category:** god-file
- **Effort:** S
- **Locations:** `internal/render/message.go:1-869`

**Evidence**
The reviewer's section map (approximate):

| Lines | Contents |
| --- | --- |
| 27-158 | options |
| 159-188 | Rows |
| 189-300 | username/author meta |
| 301-442 | prefix decorations |
| 443-714 | content fragments |
| 715-821 | author color/avatar |
| 822-869 | timestamps/asset refs |

**Problem**
This is a hot rendering path (PLAN A20). Unrelated concerns share one file, so perf and Unicode changes collide.

**Recommendation**
Pure move in package `render`. Re-derive the ranges with `grep -n '^func \|^type ' internal/render/message.go`.

| # | Target file | Contents |
| --- | --- | --- |
| 1 | `options.go` | `AuthorMeta`, `Options`, `DefaultOptions`, `AssetOptions`, `FallbackAssetOptions`, related helpers |
| 2 | `message.go` | `Rows`, `messageContent`, `bodyFragments` only |
| 3 | `prefix.go` | username fragments, author meta fragments, prefix decorations, `messagePrefix`, `firstMessageFragment` |
| 4 | `content.go` | deleted/reply/notice/normalized/emote/emoji fragments, `splitTextFragments`, asset refs |
| 5 | `author.go` | `usernameColor`, `displayAuthor`, avatar fallbacks, `initials` |
| 6 | `timestamp.go` | `humanizeDuration`, `timestampText`, `relativeMessageAge` |

Pin with the render goldens (`internal/render/testdata`) and `go test -bench . ./internal/app`.

**Target:** `internal/render/{options,prefix,content,author,timestamp}.go`
**Depends on:** none
**Skills:** refactoring-guru, code-perfection
**Initial-review ref:** PLAN.md section 10 A20

### ARCH-027 — Architecture and code-style docs have drifted from the code

- **Severity:** low
- **Category:** docs
- **Effort:** S
- **Locations:** `docs/code-style.md:13-30`, `docs/architecture.md:8-33`, `docs/architecture.md:80`, `docs/architecture.md:151`

**Evidence**
- `code-style.md` says `internal/twitch` owns "IRC transport, OAuth validation, Helix identity/assets adapters". Those live in `twitch/irc` and `twitch/helix`, and the domain boundary test forbids them in `twitch`.
- It says `internal/assets` owns "public image downloading, cache write-through".
- The table has no rows for chatservice, producer, runtimeauth, runtimeapp, sendquota, history, output, automation, doctor, emoji, textsafe or `twitch/*`.
- `architecture.md:27-28` says storage is reached from app. The graph shows that `app` does not import storage; `doctor` does.
- `architecture.md:80` references `mockShellModel.theme`; the type is `shellModel`.
- `architecture.md:151` refers to the dead facades (ARCH-003).

**Problem**
The docs are the only statement of the layering rules, and they contradict the code. PLAN A16 is still open.

**Recommendation**
1. Rebuild the code-style.md package table from `go list ./internal/...`, with columns Package | Context | Layer | Owns | Must not own.
2. Replace the architecture.md diagram with the ADR 0011 context and layer diagrams. Fix lines 27-28, 80 and 151.
3. Add the sentence "Rules are enforced by internal/archtest/imports_test.go".
4. Add a status column to PLAN.md section 9 (see Summary).

**Target:** `docs/code-style.md`, `docs/architecture.md`, `PLAN.md`
**Depends on:** ARCH-001, ARCH-008
**Skills:** architecture, documentation-and-adrs
**Initial-review ref:** PLAN.md section 10 A16

### ARCH-028 — Test god files and cross-layer test fixtures mirror the production god files

- **Severity:** low
- **Category:** test
- **Effort:** M
- **Locations:** `internal/app/shell_test.go` (3,168 lines), `internal/cli/cli_test.go` (2,678 lines), `internal/app/live_chat_test.go` (1,693 lines), `internal/render/message_test.go`

**Evidence**
- The line counts were verified with `wc -l`.
- `live_chat_test.go` tests dead code (ARCH-003).
- Render tests build fixtures through `irc.NormalizePrivateMessage`, and app tests import `twitch/helix` (reviewer claim; confirm with `grep -ln 'twitch/irc\|twitch/helix' internal/render/*_test.go internal/app/*_test.go`).

**Problem**
Huge test files make the production splits painful. Adapter-built fixtures couple presentation tests to the IRC normalizer.

**Recommendation**
1. Split `shell_test.go` alongside ARCH-005 (chat_stream, chat_view, status_line, message_groups, reply, help). Move shared builders to `app/testhelpers_test.go`.
2. Split `cli_test.go` alongside ARCH-012 (login, chat, theme_cmd, setup, doctor_cmd, config_cmd, credentials).
3. Port or delete `live_chat_test.go` as described in ARCH-003.
4. Replace `irc.NormalizePrivateMessage` in render tests with hand-built `twitch.ChatMessage` fixtures, or move those cases to irc as integration tests. Replace helix use in app tests with broadcasttest fakes (ARCH-014).
5. Allowlist whatever test cross-layer edges remain in ARCH-008.

**Target:** `internal/app/*_test.go`, `internal/cli/*_test.go`, `internal/render/message_test.go`
**Depends on:** ARCH-003, ARCH-005, ARCH-012
**Skills:** refactoring-guru, golang-testing
**Initial-review ref:** new

### ARCH-030 — producer.Config is a soup of function fields; producer imports runtimeauth only for an error sentinel; scope literals bypass the registry

- **Severity:** low
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/producer/service.go:20-66`, `internal/producer/service.go:199`, `internal/cli/producer_bootstrap.go:23-130`, `internal/cli/live_data.go:39`, `internal/cli/eventsub_data.go:73`, `internal/auth/scope.go:12`, `internal/auth/scope.go:150-152`

**Evidence**
- `producer.Config` holds function fields, including alternative `Permit` and `PermitRole` ports (reviewer: `service.go:36-56`).
- `errors.Is(err, runtimeauth.ErrCredentialStore)` (`service.go:199`) is the only runtimeauth use in producer.
- `auth.Scope("user:read:moderated_channels")` appears at `producer_bootstrap.go:60`, `eventsub_data.go:73` and `auth/scope.go:150, 152`.
- `live_data.go:39` writes `auth.Scope("user:read:chat")` although `auth.ScopeUserReadChat` exists (`scope.go:12`).

**Problem**
Function-field ports are hard to fake coherently and to document as contracts. The two Permit variants are a flag-like alternative. The scope literals bypass the capability registry.

**Recommendation**
1. Add `auth.ScopeUserReadModeratedChannels` and replace the 4 literals. Replace `auth.Scope("user:read:chat")` with `auth.ScopeUserReadChat`. This step is independent and S effort; do it first.
2. Move `ErrCredentialStore` to auth and have runtimeauth wrap or alias it, so producer drops its runtimeauth import. Remove the ARCH-008 allowlist entry.
3. Define named ports in `internal/producer/ports.go`: `Sender`, `Resolver`, `Quota` (fold `Permit` into `PermitRole` with `RoleNormal`) and `RoleProof`. Keep `SenderFunc`-style adapters for one PR.
4. Move the cli closures into named adapter types in `producer_bootstrap.go`.
5. Pin with `producer/service_test.go` and the cli produce tests.

**Target:** `internal/producer/ports.go`, `internal/auth/scope.go`, `internal/cli/producer_bootstrap.go`
**Depends on:** ARCH-018 (for step 3 only)
**Skills:** clean-code-guard, code-complete
**Initial-review ref:** PLAN.md section 9 "Ports" table

## Rejected

No finding was rejected outright. Partial removals and corrections:

| Finding | Change |
| --- | --- |
| ARCH-026 | Dropped step 5 (rename `runtimeauth.Manager`/`runtimeapp.Manager`) and step 3 (rename `chatservice.EventReceived`). Both are pure taste with no maintenance cost. |
| ARCH-007 | Severity lowered from high to medium. The reviewer described two live refresh owners. Verification shows that cli always sets `RefreshOAuth`, so the IRC HTTP refresh and the `persistRefreshedIRCCredentials` branch are unreachable in production. |
| ARCH-013 | Field count corrected from 22 to 20. |
| ARCH-014 | Helix port count corrected from 10 to 9. |
| ARCH-006 | `authorization_failed` line numbers corrected (`service.go:294`, `consume.go:135`). Now depends on the new ARCH-031. |
| ARCH-022 | Added the contradictory non-unix `owned()` stubs as evidence. The history lock-file check is confirmed missing in `lockWriter` itself. |
