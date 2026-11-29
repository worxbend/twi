# twi master refactoring plan (swarm review, HEAD b7702a9)

Entry point for coding agents who will implement the review. Read sections 1, 3, 5 and 7 before picking a task. Task details are in section 6. The finding index is section 8. Section 9 lists the completeness critic's corrections and open questions.

- Repository: `/home/worxbend/Projects/twi`, module `github.com/worxbend/twi`.
- Stack: Go 1.27, Bubble Tea v2 (`charm.land/bubbletea/v2`), Lip Gloss v2, `modernc.org/sqlite`, gempir go-twitch-irc, `coder/websocket`. Binary `cmd/twi`. Static site `site/index.html`.
- Reviewed commit: `b7702a9` (main). Review date: 2026-11-28.
- Lane write-ups with full evidence: `docs/review/lanes/{app-shell,app-features,cli,transport,security,data,render,architecture,performance,tests-site}.md`. When a task says "see lane", the lane file holds the per-symbol detail; this plan holds the decisions, order and acceptance criteria.
- Source was not modified by the review. Every cited `file:line` refers to `b7702a9`. Re-derive line ranges with `grep -n '^func '` before moving code; lines shift after every task.

**Main accent.** Reduce code smells and restructure files: no god structs, no god files, no god packages. Split gradually along bounded-context boundaries, with dependencies pointing inward (domain <- application <- adapters/UI <- composition root).

**Conflict rule.** Where lanes proposed different names for the same thing, this plan picks one (section 3.6 lists the decisions). Use the plan's name, not the lane's.

---

## 1. Executive summary

### 1.1 Health verdict

Behaviour is solid. Structure is not.

- **What holds.** No import cycles. Gates pass (`go vet ./...` and `go tool staticcheck ./...` were re-run clean by several lanes). The `twitch` domain is a near-leaf (imports only `auth`). Adapters (`twitch/irc`, `helix`, `eventsub`) point inward. `chatservice` and `producer` import no UI. Credential storage is hardened (O_NOFOLLOW, fstat re-validation, atomic rename, 0600/0700). SQL binds user values. Render re-sanitises every drawn fragment. Actions are SHA-pinned. The UI v2 migration (PLAN §14) is complete.
- **What fails.** Three god packages (`internal/app` 15,072 lines, `internal/cli` 5,394, `internal/history` 1,920 mixing five concerns). Ten files over 600 lines, led by `app/shell.go` (2,912). `shellModel` has 51 fields and 300 methods in 38+ files. 1,222 lines of dead production code (`LiveChatClient`). Capture is implemented three times and the copies disagree. There are five credential DTOs and four OAuth token-endpoint clients. Private-file policy is copied five times with contradictory rules. Only two package-local boundary tests exist and there is no size ratchet, so every split can regress.
- **One data-loss risk.** The history writer gets slower as the store grows (100-reply batch: 289 ms at 5k rows, 1.32 s at 20k). The recorder queue holds 100 records and overflow ends capture permanently. This is the only critical finding and it is fixed first (T-014 to T-017).
- **Verdict.** Healthy enough to refactor incrementally. Not healthy enough to keep growing without guardrails. No rewrite: a strangler sequence of behaviour-preserving moves behind characterization tests, with the few real bugs fixed in separate commits.

### 1.2 Top 10 risks

| # | Risk | Findings | Fixed by |
| --- | --- | --- | --- |
| 1 | History ingest cost grows with store size; overflow permanently ends durable capture (data loss under load). | PERF-001 (critical), PERF-031, PERF-002, DATA-034, PERF-015 | T-014, T-015, T-016, T-017, T-098 |
| 2 | Capture lifecycle implemented three times (`cli/record.go`, `history.Attachment`, `app/service_chat.go`) with diverging gap/coverage semantics. | ARCH-031, ARCH-006, DATA-004, CLI-009, DATA-016 | T-096, T-097 |
| 3 | `internal/app` god package: UI, chat adapters, recording orchestration and a SQLite reader in one package; `shellModel` has 300 methods; `shell.go` 2,912 lines. Every feature edits `shell.go`. | ARCH-002, ARCH-004, ARCH-005, SHELL-001, SHELL-002, SHELL-004, SHELL-021 | T-053..T-055, T-095, T-137..T-151 |
| 4 | Credential model fragmented: five DTOs, plain-string secrets in three, four token-endpoint clients with drifting limits, a dead IRC refresh path, and two refresh-persist rules (one leaves ExpiresAt stale). | SEC-001, SEC-002, SEC-012, NET-008, ARCH-007, CLI-006, CLI-017 | T-050, T-104..T-108 |
| 5 | Secret-handling gaps: refreshed tokens never registered for log redaction; `config.toml` loaded without a mode check; too-open credential files cannot be deleted; no logout or revocation. | SEC-005, SEC-004, SEC-006, SEC-027 | T-019, T-020, T-021, T-106 |
| 6 | No repo-wide import-boundary test, no file-size or complexity ratchet. The planned splits cannot be held. | ARCH-008, TEST-015, TEST-016 | T-002, T-003 |
| 7 | TUI ingestion is O(backlog) per message: `clampScroll` 53.9% CPU, `visibleChatRowBlocks` copies the whole backlog, the row cache misses on every minute boundary. | PERF-003, UI-031, PERF-005, UI-004, PERF-006, PERF-004 | T-018, T-152..T-155 |
| 8 | Transport contract defects: IRC `Send` returns nil for lines the session later rejects and one bad reply id kills the session; the in-process limiter turns a retry into ErrDuplicateMessage; EventSub skips display sanitisation and one malformed notification kills the session. | NET-003, NET-004, NET-001, NET-029, NET-002, NET-013 | T-029..T-037 |
| 9 | 1,222 lines of dead production code (`LiveChatClient`) still carry the only reconnect guards some tests exercise; test doubles ship in four production packages. | SHELL-003, ARCH-003, ARCH-021, TEST-010 | T-048, T-049 |
| 10 | CI and login process hygiene: release build job holds `contents: write` and restores a shared cache; Pages build has OIDC/pages write; the login browser is SIGKILLed when `twi login` returns. | SEC-009, TEST-020, CLI-034, SEC-028 | T-004, T-022 |

Other correctness bugs worth knowing before you start: closed channels resurrected by late async results (FEAT-029, T-024); status bar shows OFFLINE when status is unknown (FEAT-015, T-026); a stream title containing "failed" renders red (FEAT-006, T-025); backspace splits emoji in four editors (FEAT-012, T-028); `chat --allow-send` loses refresh persistence (CLI-005, T-023).

### 1.3 Counts

299 verified findings across 10 lanes (13 more rejected or merged, listed at the end of section 8). Many are the same defect seen from two lanes; they are merged into one task. 178 tasks cover all 299.

By severity:

| Severity | Count |
| --- | --- |
| critical | 1 |
| high | 44 |
| medium | 160 |
| low | 94 |
| **total** | **299** |

By category:

| Category | Count | Category | Count |
| --- | --- | --- | --- |
| smell | 41 | security | 12 |
| performance | 37 | accessibility | 10 |
| duplication | 37 | god-type | 9 |
| ddd | 28 | ux | 8 |
| boundary | 26 | error-handling | 8 |
| god-file | 21 | docs | 8 |
| correctness | 21 | concurrency | 8 |
| test | 18 | god-package | 5 |
| | | build | 2 |

Main-accent subset (god-file + god-type + god-package + boundary + ddd + duplication + smell): 167 findings (56%).

By lane:

| Lane | Findings | high+ |
| --- | --- | --- |
| app-shell | 29 | 6 |
| app-features | 30 | 1 |
| cli | 34 | 5 |
| transport | 29 | 1 |
| security | 27 | 2 |
| data | 35 | 4 |
| render | 31 | 7 |
| architecture | 31 | 7 |
| performance | 24 | 6 (1 critical) |
| tests-site | 29 | 6 |

### 1.4 Initial review (PLAN.md) status

PLAN §2 "Repository assessment" (baseline sizes):

| PLAN §2 baseline | Now (b7702a9) | Status |
| --- | --- | --- |
| `app/shell.go` 3,272 lines | 2,912 | Shrunk, still the largest file. Open (T-053..T-055). |
| `cli/cli.go` 1,160 | 1,394 | **Grew.** Open (T-060). |
| `app/live_chat.go` 1,152 | 1,222 | Grew, and is now dead in production. Open (T-048). |
| `storage/credentials.go` 912 | 912 | Unchanged. Open (T-063). |
| `render/message.go` 869 | 869 | Unchanged. Open (T-064). |
| Headless reuse traverses TUI composition | `chatservice` exists with a boundary test | Done for reads; adapters still in `app` (T-095). |

PLAN §9 "Architecture and code structure":

| PLAN §9 item | Status | Plan |
| --- | --- | --- |
| `internal/bootstrap` composition root | Abandoned in favour of the ADR 0010 `runner`; runner now a 20-field locator. | Reinstated as the composition root, behind cli-owned ports (T-132). ADR 0011 records why. |
| `internal/chat` application package | Replaced by `chatservice` + `producer` + `sendquota`; recorder never extracted. | Recorder becomes `internal/capture` (T-097). |
| cli split | Partial; `cli.go` grew. | T-060, T-126..T-132. |
| `runtimeauth` | Implemented; dead IRC refresh remains. | T-050, T-108. |
| helix send / eventsub reader | Implemented. | Parity fixes T-029, T-037, T-090. |
| `history/sqlite` subpackage | Not done. | T-102. |
| `output/schema_v1` | Partial. | T-099, T-177. |
| config shared-vs-UI split | Not done. | T-121, T-122. |
| Dependency-rule tests | Partial (twitch, chatservice only). | T-002. |

PLAN §10 "Prioritized improvement backlog":

| ID | Status at b7702a9 | Remaining work |
| --- | --- | --- |
| A1 headless services | Done (chatservice). Adapters still in UI package; dead LiveChatClient. | T-048, T-095 |
| A2 typed receipts | Partial: IRC `Send` nil is not "queued"; producer port carries raw HTTP status. | T-032, T-112 |
| A3 recorder/store/cursors | Done. | Perf and port work: T-014..T-017, T-101 |
| A4 separate UI drop from capture | Done mechanically; semantics diverge; moderation send and recorder writes still couple capture to UI/store speed. | T-038, T-096, T-097 |
| A5 shared scheduler | Scheduler done; in-process duplicate rule open; error text wrong. | T-033, T-113 |
| A6 shared refresh manager | Partial: IRC copy and per-reconnect managers remain. | T-050, T-108 |
| A7 root context | Mostly done; `context.Background` at `cli.go:805`; mock mode has no lifetime. | T-133 |
| A8 parse helpers | Partial: three parse idioms, help stream inconsistent. | T-127 |
| A9 bounded queues | Done (`maxPendingComposerSends`). | none |
| A10 shell controllers | Partial: files extracted, god type remains. | T-053..T-055, T-137..T-151 |
| A11 per-invocation DI | Done except irc `var newSession` global and process-env reads. | T-114, T-130 |
| A12 config dialect, no UI imports | Open (config imports theme). | T-121, T-122 |
| A13 channel validation | Partial: `twitch.Channel` has no typed users; four parsing forms. | T-082, T-128 |
| A14 typed transport errors | Partial: cause loss, rate-limit deadline. | T-035, T-036 |
| A15 reconnect ownership | Open: guards live in dead code; two-owner reconnect. | T-048, T-172 |
| A16 docs reconciliation | Open. | T-001, T-168, T-172 |
| A17 toolchain alignment | Not reviewed by this swarm (needs-check). | none |
| A18 reuse protections | Partial: config mode check, EventSub ingest, tab sanitizer. | T-021, T-029, T-168 |
| A19 contract tests | Partial: schemas untested; bootstrap at 0%. | T-008, T-012 |
| A20 measure before optimising | Measured; no optimisation landed; no CI perf step. | T-010, T-152..T-163 |
| A21 supply chain | Mostly done; release write scope too wide; no attestation. | T-004, T-047 |
| A22 container recorder docs | Not reviewed (needs-check). | none |
| A23 EventSub reader | Reader done; sanitisation and robustness open. | T-029, T-037 |
| A24 UI v2 migration | Done. | none |
| A25 keep `profile` = theme | Respected; keep the CLI name (ARCH-026). | T-001 (glossary) |

PLAN §14 "UI v2 follow-up":

| Item | Status |
| --- | --- |
| Migration to charm.land v2 modules | Done; only v2 modules imported. |
| Goldens preserved | Only one golden (`render/testdata/emoji_rows.golden`); no whole-frame goldens (T-007). |
| Screenshots | `docs/assets/screenshots` predate UI v2; generator uses `time.Local` (T-007). |
| NO_COLOR / OSC 11 reset | Not verified in a PTY (needs-check, T-166). |
| Docs `docs/tui-performance.md` budgets | Present; busy-one measured at 24.7 ms vs 14.80 ms documented (needs-check, within the 40 ms budget). |

---

## 2. Ubiquitous language and bounded contexts

T-001 copies this section into `docs/glossary.md` and `docs/adr/0011-bounded-contexts-and-layering.md`. Inside a context, one term has one meaning. Across contexts, the same word may mean different things; translate at the boundary.

### 2.1 Context map

| Context | Subdomain class | Current packages (b7702a9) | Target packages | Relationship |
| --- | --- | --- | --- | --- |
| **Chat** (read side: connect, join, receive, moderate; write side: send from the TUI) | core | `twitch` (chat model), `chatservice`, `twitch/irc`, `twitch/eventsub`, `app/service_chat.go`, `app/service_irc.go`, `app/chat.go`, dead `app/live_chat.go` | `twitch` (pure model), `chatservice` (session runtime), `livechat` (Source/Sender ports and adapters consumed by the TUI), `twitch/irc`, `twitch/eventsub`, `twitch/eventstream` | Adapters are an anti-corruption layer from Twitch wire formats to `twitch.Event`. `livechat` is customer of `chatservice`. |
| **Automation / Producer** (headless send and consume contract) | core | `producer`, `sendquota`, `automation`, `output`, `cli/produce*.go`, `cli/consume*.go` | `producer` (Outcome, ports), `sendquota` (Store/Limiter), `automation` (published language, leaf), `automation/fromtwitch` (translation), `output` (encoders only) | `automation` is the published language for external consumers (JSON Schemas in `docs/schemas`). |
| **Recording / History** (durable capture, coverage, cursors, replay) | supporting | `history` (all of it), `cli/record.go`, `cli/consume_history.go`, `app/history_chat.go`, `app/recording.go` | `capture` (Recorder use case), `history` (domain values + ports + replay), `history/sqlite` (adapter) | Today conformist on `automation.Record` as storage schema; target: `history.StoredRecord` wraps the published record; `capture` translates `chatservice.Event`. |
| **Broadcast metadata** (channel info, markers, clips, followers, stream status) | supporting | Helix-shaped ports in `twitch` (`channel.go`, `marker.go`, `clip.go`, ...), `app/broadcaster.go`, `twitch/helix` | `broadcast` (types, ports, `Session`), `twitch/helix` (adapter) | Conformist to Helix naming; Session hides the 9 ports from the TUI. |
| **Identity & Access** (OAuth login, credentials, refresh, validation, app tokens) | generic | `auth`, `storage`, `runtimeauth`, `runtimeapp`, `cli/credential_holder.go`, `cli/runtime_auth.go`, credential parts of `cli/cli.go`, IRC refresh code | `secret` (kernel), `auth` (credential value types, OAuth protocol client, TokenEndpoint), `credentials` (resolution, rotation, persistence use cases), `storage` (credential file store), `runtimeauth`, `runtimeapp` | One credential model (`auth.Credential`) crosses the context; adapters reveal secrets only at the wire. |
| **Presentation** (TUI) | supporting | `app`, `render`, `animation`, `theme`, `emoji`, `textsafe`, `assets` | `app` (shell + routing), `app/{chatview,timeline,markers,streaminfo,themesettings,palette,pickers}`, `render`, `reveal`, `animation` (text effects), `theme`, `display` (vocabulary leaf), `assets` (emote metadata adapter, unchanged) | Customer of `livechat`, `broadcast`, `capture` via consumer-owned interfaces. |
| **Configuration** | generic | `config` | `config` (file adapter + typed settings + diagnostics), `display` for mode vocabularies | Config does not import UI packages. |
| **Diagnostics** | generic | `doctor`, `debuglog` | `doctor` (checks registry), `debuglog` (logger + secure file open) | Read-only consumers of config, storage and privatefs. |
| **Platform kernel** (shared, small, explicit) | generic | copies spread over storage/history/sendquota/config/cli; `textsafe`, `emoji` | `privatefs`, `paths`, `termtext`, `secret`, `textsafe`, `emoji` | Shared kernel: stdlib (+ `x/sys`, `uniseg`) only, no domain types. |

### 2.2 Glossary

Each term is defined once. The "Avoid" column lists synonyms in the code today that must be renamed when a task touches them (not as a sweep).

#### Chat context

| Term | Meaning | Code | Avoid / replace |
| --- | --- | --- | --- |
| Channel | A Twitch chat room, identified by its canonical login (lowercase, no `#`). Validated by `twitch.ParseChannel`. | `twitch.Channel`, `twitch.ChannelKey` | bare `string` at application boundaries (ARCH-017); "room" except for ROOMSTATE |
| Login | The canonical lowercase account name. Used as key. | `ChatMessage.AuthorLogin` | using display name as key (FEAT-023, UI-030) |
| Display name | Presentation name; may be localized; never a key. | `ChatMessage.DisplayName` | |
| Author key | Login, else user ID, else display name, trimmed and lowercased. | `ChatMessage.AuthorKey()` (T-084) | `chatAuthorGroupKey`, `normalizeChannelName` ad hoc copies |
| Event | A normalized inbound occurrence from any transport. | `twitch.Event` | "raw event" for normalized events |
| Chat message | A user-authored PRIVMSG/notification body. | `twitch.ChatMessage` | |
| User notice | System-generated message (sub, raid, gift). | `twitch.UserNotice` | |
| Moderation | Ban, timeout, delete, clear. | `twitch.ModerationEvent` | |
| Join / Part | Enter / leave a channel. | `Join`, `Part` | `Depart`, `close`, `PartChannel` (ARCH-011) |
| Session | One connected transport instance with its joined channels. | `chatservice.Session`, `irc.managedSession` | "client" for a session |
| Reader | The `chatservice` port that yields events from a transport. | `chatservice.Reader` | |
| Source | What the TUI consumes: events plus connection state for its channels. | `livechat.Source` (was `app.ChatSource`) | `ChatClient`, `LiveChatClient` |
| Sender | What the TUI uses to send a message. | `livechat.Sender` | |
| Connection state | Per-channel transport health shown to the user. | `livechat.ConnectionState` | |
| Drop | Event discarded because a consumer buffer was full. Counted, never silent. | `EventDropCounter` | "lost" for UI drops |
| Transport | `irc`, `eventsub` or `helix`. | `automation.Transport` (T-081) | bare string literals |
| Reconnect | Replace a failed session; owned by `chatservice` only. | `chatservice.Service` | IRC-local reconnect loops (NET-024) |

#### Recording / History context

| Term | Meaning | Code | Avoid |
| --- | --- | --- | --- |
| Capture | One recorder session writing events for a set of channels. | `history.BeginCapture` / `capture.Recorder` | |
| Coverage | The time interval for which a channel's events are known complete. | `history` coverage rows | |
| Gap | A recorded interval of known loss, with a reason. | `history.Gap`, `chatservice.GapReason` (T-080) | `Lost` (method) vs `Loss` (method) ambiguity: `Lost` = capture ended for a channel; `Loss` = counted loss inside coverage |
| Gap reason | Typed cause: `upstream_overflow`, `authorization_failed`, `disconnected`, `reconnecting`. | `chatservice.GapReason` | the 9 bare literals |
| Overflow | Upstream buffer overflow; produces a gap, does not end coverage (decision in T-096). | | |
| Cursor | Opaque resume token `store-uuid:seq` (ADR 0008). | `history.Position` (T-101) | |
| Checkpoint | A cursor persisted to a file by a consumer. | `history/checkpoint.go` | |
| Retention | Age/size policy enforced by Prune. | `history.Retention` | |
| Stored record | One persisted row: sequence plus published record. | `history.StoredRecord` (T-100) | `automation.Record.Sequence` |
| Replay | Snapshot then optional follow over stored records. | `history/replay.Replayer` (T-101) | `consumeHistory` |

#### Automation / Producer context

| Term | Meaning | Code |
| --- | --- | --- |
| Record | Published JSONL event record (schema v1). | `automation.Record` |
| Send result | Published per-message outcome. | `automation.SendResult` |
| Producer input | Published input line for `twi produce`. | `automation.ProducerInput` (T-177) |
| Outcome | Domain classification of a send: Sent, Unconfirmed, Invalid, AuthFailed, Unavailable, Rejected, LocalFailure. | `producer.Outcome` (T-110) |
| Exit code | CLI-only mapping of outcomes and errors (ADR 0007, PLAN §7). | `cli.exitCode` (T-087) |
| Send receipt | What Twitch returned for a send. | `twitch.SendReceipt` (T-112) |
| Permit | Cross-process rate-limit reservation. | `sendquota.Permit` |
| Lease | Cross-process record of joined channels per account. | `sendquota.ChannelLease` |

#### Identity & Access context

| Term | Meaning | Code |
| --- | --- | --- |
| Secret | A credential string that redacts itself in fmt/json. | `secret.Secret` (T-079; was `auth.Secret`) |
| Credential | Login, user ID, client app, access/refresh tokens, scopes, expiry. | `auth.Credential` (T-104) |
| Client app | Twitch application identity (ID + optional secret). | `auth.ClientApp` |
| Rotation | Replacement of access/refresh tokens after refresh. | `auth.RefreshResult` (T-050) |
| Account | A named credential slot (ADR 0010). `default` when unnamed. | `storage` accounts |
| Resolution | Which source supplied the effective credential (env > config > store) and whether the store was shadowed. | `credentials.Resolution` (T-107) |
| Profile | **A theme preset**, not an account (PLAN A25). CLI `twi profile` keeps its name; internal identifiers become `runThemeCommand*`. | |

#### Presentation context

| Term | Meaning | Code |
| --- | --- | --- |
| Shell | The root Bubble Tea model and its routing. | `app.shellModel` |
| Pane | A framed rectangular region. | `pane.go` |
| Overlay | A modal panel; exactly one may be open. | `overlayKind`, `overlayPanel` (T-137) |
| Timeline | Per-channel ordered messages plus reveal state (UI-free). | `app/timeline` (T-139) |
| Reveal | Animated appearance of a new message. | `reveal.Queue` (T-123) |
| Row / row block | Rendered terminal lines for one message. | `render.Row`, `chatRowBlock` |
| Composer / draft | Message input and its text. | `composerDraft`, `lineEditor` (T-028) |
| Notice | A transient status line message. | `statusNotice` (T-145) |
| Motion mode | `off`, `reduced`, `fast`. | `display.MotionMode` (T-078) |
| Layout mode / badge mode | Row layout and badge rendering choices. | `display.LayoutMode`, `display.BadgeMode` |
| Tokens | Derived design colors from a palette. | `theme.Tokens` |

#### Broadcast metadata context

| Term | Meaning | Code |
| --- | --- | --- |
| Broadcaster | The channel owner account, by ID. | `broadcast.Session.SelfID` |
| Channel info | Title, category, tags. | `broadcast.ChannelInfo` |
| Marker | Stream marker. Feature label in the UI stays "Stream markers". | `broadcast.Marker`; UI file `stream_markers.go` (was `misc.go`) |
| Clip | Created clip reference. | `broadcast.Clip` |

### 2.3 Relationships to keep explicit

1. Twitch IRC / EventSub / Helix wire formats -> adapters (ACL) -> `twitch` model. Adapters own sanitisation (ADR 0012, T-029).
2. `chatservice` -> `livechat` (customer/supplier). `livechat` never imports UI.
3. `chatservice.Event` -> `capture` (translation) -> `history.Writer` port -> `history/sqlite`.
4. `twitch.Event` -> `automation/fromtwitch` -> `automation.Record` (published language). History stores the published record wrapped in `StoredRecord`; a history-owned row type is deferred until a schema change forces it (record in ADR 0011).
5. Presentation consumes `livechat.Source`, `broadcast.Session`, preference ports. It never imports `history/sqlite`, `storage`, `twitch/irc`, `twitch/helix`, `twitch/eventsub`.
6. Identity: one `auth.Credential` model. Adapters reveal secrets at the wire only.
7. Shared kernels (`secret`, `privatefs`, `paths`, `termtext`, `textsafe`, `emoji`, `display`) are small, stdlib-based and jointly owned. Anything larger is duplicated per context instead.

---

## 3. Target architecture

Shape: modular monolith, one binary. No services, no plugin system, no framework. The goal is packages that match contexts and an inward dependency direction enforced by tests. Packages are created only when a task moves code into them; nothing is created empty.

### 3.1 Layers and rules

| Layer | Packages | Rule |
| --- | --- | --- |
| L0 Kernel | `secret`, `textsafe`, `emoji`, `termtext`, `display`, `paths`, `privatefs`, `automation` | Stdlib only, plus `golang.org/x/sys` (privatefs) and `github.com/rivo/uniseg` (textsafe, emoji, termtext). No internal imports except `secret` from others in L0. `automation` imports nothing internal. |
| L1 Domain | `twitch` (chat model), `auth` value types (`Credential`, `Scope`, `RefreshResult`) | May import L0. No I/O packages (`net`, `net/http`, `os/exec`, `database/sql`) in `twitch`. |
| L2 Application | `chatservice`, `livechat`, `capture`, `producer`, `credentials`, `runtimeauth`, `runtimeapp`, `broadcast`, `history` (root: domain values, ports, policy), `history/replay`, `automation/fromtwitch` (pure translation, no I/O) | May import L0, L1, and other L2 by declared edge (table 3.3). Never imports adapters (L3) except through ports defined in L2 (declared exception: `credentials` -> `storage` record types, see below); never imports UI (L4), composition (L5), `charm.land/*`, `modernc.org/sqlite`, `github.com/gempir/*`, `github.com/coder/websocket`. |
| L3 Adapters | `twitch/irc`, `twitch/helix`, `twitch/eventsub`, `twitch/eventstream`, `twitch/jsonbody`, `auth` OAuth protocol files (`oauth.go`, `device.go`, `tokenendpoint.go`), `history/sqlite`, `storage`, `output`, `notify`, `config`, `debuglog`, `sendquota`, `assets` (emote metadata + public asset cache), `doctor` (read-only diagnostics) | Implement L2 ports. May import L0, L1, and the L2 package whose port they implement (for its types only). Never import UI or composition. Adapters do not import each other except: anyone may import `twitch/jsonbody` and `twitch/eventstream`; `twitch/irc` and `twitch/eventsub` may import `sendquota` (permits) and `debuglog` (logger); `doctor` may import `config` and `storage` (read-only checks). |
| L4 Presentation | `app`, `app/*` subpackages, `render`, `reveal`, `animation`, `theme` | May import L0, L1, L2 ports (`livechat`, `broadcast`, `capture` interfaces). Never imports L3 or L5, with three declared exceptions for `app` only: `config` (UI preference types), `debuglog` (Logger), `assets` (`EmoteIndex`; open question 9.3 #1). `app/<sub>` never imports `app`. |
| L5 Composition | `bootstrap`, `cli`, `cmd/twi` | `bootstrap` wires adapters into application services and into `cli.Dependencies`. `cli` parses flags and maps errors to exit codes; it imports L2 and L4 entry points (`app.RunClient`, `theme` presets for the `profile` command) and its own port types, never L3 except `config`, `output`, `debuglog`, `doctor` (enforced once T-132 lands). `cli` never imports `bootstrap` (bootstrap imports cli; the reverse edge is a cycle). `cmd/twi` imports `cli` and `bootstrap` only. Nothing else imports L5. |

Composition root: `internal/bootstrap` (created by T-132). Until then the composition code lives in `internal/cli/compose_*.go` files (created by T-060) so it can move as a unit.

Known compromise: `auth` holds both identity value types (L1) and OAuth HTTP flows (L3) in one package. Do not split it unless a cycle forces it; archtest treats `auth` as L1 for importers and allows its `net/http` and `twitch/jsonbody` use.

Known compromise: `credentials` (L2, T-107) uses `storage.CredentialRecord.WithRefreshedTokens`, `storage.Describer` and returns `config.TwitchConfig` from `Resolve`. archtest allows `credentials -> storage` and `credentials -> config` as declared edges. Replacing it with a `credentials.Store` port over `auth.Credential` is deferred until T-104 has made `auth.Credential` the only model.

### 3.2 Target package and file tree

Purpose per package in one line. Files listed are the ones tasks create or keep; `(new)` marks packages that do not exist at b7702a9.

```text
cmd/twi/                       entrypoint: signals, exit code; cli.New(bootstrap.Dependencies()).RunContext
internal/
  archtest/            (new)   test-only package: import rules, size/complexity budgets (T-002, T-003)
  bootstrap/           (new)   composition root: builds adapters, services, cli.Dependencies (T-132)
    helix.go irc.go reader.go producer.go credentials.go history.go
  cli/                         command adapter: flags, dispatch, exit codes, output streams
    commands.go flags.go defaults.go exitcode.go requests.go deps.go
    chat_cmd.go chat_live.go chat_sources.go config_cmd.go profile_cmd.go doctor_cmd.go
    credentials.go login.go login_device.go login_callback.go login_browser.go login_browser_unix.go login_output.go logout.go
    setup.go produce.go produce_batch.go consume.go consume_options.go record.go history.go history_search.go
    version_cmd.go completion_cmd.go debug.go data_io.go boundary_test.go
  livechat/            (new)   TUI-facing chat Source/Sender ports and adapters over chatservice (T-095)
    doc.go ports.go recorder.go service_source.go irc_source.go history_source.go events.go errors.go runtime_channels.go
    livechattest/              fake Source/Sender for app and cli tests
  chatservice/                 transport session runtime: connect, ready, reconnect, loss accounting
    service.go run_state.go reconnect.go capabilities.go gap.go session.go
  capture/             (new)   recorder use case: chatservice.Event -> history.Writer (T-097)
    store.go recorder.go
  producer/                    send use case: validate, resolve, authorize, permit, send, classify
    service.go outcome.go ports.go validate.go
  broadcast/           (new)   broadcast-metadata types, ports and Session (T-120)
    session.go channel_info.go marker.go clip.go follower.go subscription.go stream.go game.go user.go followed_channel.go moderated_channels.go
    broadcasttest/
  credentials/         (new)   credential resolution, rotation persistence, holder (T-107)
    resolve.go rotation.go holder.go
  runtimeauth/                 user-token validate/refresh manager (no helix, no HTTP)
  runtimeapp/                  app-token manager with Grant/Moderator ports
  history/                     history domain: values, ports, policy, cursor, checkpoint
    ports.go kinds.go policy.go cursor.go checkpoint.go query.go record.go status.go boundary_test.go
    replay/            (new)   snapshot + follow use case (T-101)
    sqlite/            (new)   SQLite adapter: Store, open, migrate, append, moderation, search, retention (T-102)
    historytest/       (new)   in-memory Reader/Writer + contract suite
  doctor/                      read-only diagnostics registry and checks
    doctor.go registry.go checks_config.go checks_token.go checks_terminal.go checks_cache.go checks_network.go redact.go probe.go
  twitch/                      chat domain model (pure)
    chat_session.go chat_event.go chat_message.go channel_name.go credentials.go emote_cdn.go chat_asset.go errors.go role.go send_receipt.go asset_kind.go boundary_test.go
    twitchtest/        (new)   FakeTokenValidator and friends
    adaptertest/       (new)   AssertDisplaySafe for adapter escape tests (T-029)
    eventstream/       (new)   drop-oldest event sink shared by irc and eventsub (T-091)
    irc/                       IRC adapter
      client.go config.go connect.go handlers.go send.go join.go roles.go event_sink.go maintenance.go auth_refresh.go errors.go channels.go wire.go duplicate_guard.go
      managed_session.go producer.go
      normalize_session.go normalize_chat.go normalize_moderation.go normalize_badges.go normalize_fragments.go normalize_dispatch.go
    helix/                     Helix adapter
      transport.go pagination.go endpoints.go send_chat.go app_token.go authorization_grants.go eventsub_subscriptions.go ...
    eventsub/                  EventSub websocket adapter
      client.go session.go handover.go dedupe.go subscribe.go sanitize.go normalize.go control.go message_data.go moderation_data.go
    jsonbody/                  bounded JSON decoding
  auth/                        credential value types + OAuth protocol client
    credential.go scope.go refresh.go tokenendpoint.go oauth.go device.go device_validate.go login.go token_validation.go redact_markers.go
    authtest/          (new)
  secret/              (new)   Secret and Redactor kernel (T-079)
  storage/                     credential file store
    credential_record.go credential_file_codec.go credential_file_plan.go credential_file_store.go credential_errors.go accounts.go credential_platform_unix.go credential_platform_other.go
    storagetest/       (new)
  privatefs/           (new)   private dir/file policy, no-follow open, atomic write, lock (T-074)
  paths/               (new)   XDG config/cache/state/history/credential paths over injectable env (T-011)
  sendquota/                   cross-process send permits, connection permits, channel leases
    store.go send_permits.go connection_permits.go leases.go limit_error.go
  automation/                  published language (JSONL DTOs, constants, Transport)
    records.go send_result.go transport.go diagnostic.go producer_input.go history.go
    fromtwitch/        (new)   twitch.Event -> automation.Record translation (T-099)
  output/                      encoders and checked writers only
  config/                      file/env adapter, typed settings, diagnostics
    types.go load.go env.go parse.go write.go redact.go paths.go settings.go diagnostics.go validate.go ui.go
  debuglog/                    structured debug logger, secret set, secure file open
    debuglog.go secrets.go file.go file_unix.go file_other.go
  notify/              (new)   desktop/bell notifier adapters (T-125)
  display/             (new)   LayoutMode, BadgeMode, MotionMode vocabularies (T-078)
  termtext/            (new)   terminal cell arithmetic: Width, Take, TakeTail, Fit, Truncate, Clusters (T-077)
  textsafe/                    terminal-safe text sanitiser
  assets/                      emote/badge metadata index, public asset cache (adapter; exists at b7702a9)
    doc.go emote_index.go kind.go
  emoji/                       emoji cluster classification
  theme/                       palettes, presets, tokens, readable tints
  animation/                   chrome text effects only
  reveal/              (new)   reveal Sequence/Queue (T-123)
  render/                      message -> rows
    rows.go options.go author.go prefix.go body.go timestamp.go assets.go styles.go badges.go fragment.go wrap.go layout.go text.go
  app/                         Bubble Tea shell: model root, routing, layout, overlays
    run.go model.go update.go view_env.go focus.go tabs.go layout.go overlay.go overlay_registry.go pane.go components.go
    chat_stream.go chat_ingest.go reveal.go animation_clock.go frame_clock.go status_line.go status_bar_metrics.go status_metrics.go status_notice.go
    chat_blocks.go chat_grouping.go chat_row_paint.go chat_row_cache.go chat_viewport.go chat_view.go chat_empty_state.go message_group_view.go
    composer.go composer_model.go composer_draft.go composer_send.go composer_queue.go composer_commands.go line_editor.go reply.go
    channel_state.go channel_open.go reconnect.go roster.go message_filter.go message_filter_ui.go mention_autocomplete.go
    preferences.go broadcaster.go helix_messages.go stream_markers.go clip.go clip_command.go stream_info_state.go stream_info_commands.go stream_info_view.go
    command_palette.go command_registry.go filter_list.go filter_list_view.go emote_picker.go channel_picker.go category_picker.go theme_settings.go inspect.go
    notification_policy.go mock_source.go splash.go sidebar.go sidebar_view.go help.go scroll.go mouse.go keyboard.go keymap.go paste.go debug.go
    markers/ streaminfo/ themesettings/ palette/ pickers/   (later sub-models, T-149; each imports no internal/app)
    chatview/ timeline/                                    (UI-free pure pieces after phase B moves)
site/
  index.html styles.css walkthrough.js
scripts/
  check-site.py check-test-coupling.sh check-workflow-permissions.py
```

### 3.3 Allowed import edges

Read as "package may import these internal packages". Anything not listed is denied. Third-party: only listed third-party roots are allowed in the layer.

| Package | May import (internal) | Third-party allowed | Must never import |
| --- | --- | --- | --- |
| `secret`, `display`, `paths` | none | none | everything internal |
| `textsafe`, `emoji`, `termtext` | none | uniseg | everything internal |
| `privatefs` | none | x/sys | everything internal |
| `automation` | none | none | everything internal |
| `twitch` | `secret` | none | `auth` (after T-120), any adapter, `net`, `net/http`, `encoding/json`, gempir |
| `auth` | `secret`, `textsafe`, `twitch/jsonbody` | none | UI, L2, L5 |
| `chatservice` | `twitch` | none | UI, `livechat`, `capture`, `history`, adapters |
| `livechat` | `twitch`, `chatservice`, `history` (ports only), `capture` (interfaces), `automation`, `secret` | none | `app`, `render`, `theme`, `animation`, `charm.land/*`, `history/sqlite`, `twitch/irc|helix|eventsub` |
| `capture` | `chatservice`, `history`, `automation`, `automation/fromtwitch`, `twitch` | none | UI, `cli`, `history/sqlite`, adapters |
| `producer` | `twitch`, `automation`, `textsafe` | none | `runtimeauth` (knownViolation until T-110), `sendquota` (knownViolation until T-110's `Quota` port; needs-check, else T-113), UI, `cli` |
| `credentials` | `auth`, `secret`, `storage` (declared compromise, 3.1), `twitch`, `config` (`TwitchConfig` in `Resolve`, T-107) | none | UI, `cli`, `twitch/irc|helix` |
| `runtimeauth`, `runtimeapp` | `auth`, `secret`, `twitch`, `privatefs` | none | `twitch/helix`, `twitch/jsonbody`, `sendquota`, UI |
| `broadcast` | `twitch` | none | adapters, UI |
| `history` (root) | `automation`, `twitch` | none | `database/sql`, `modernc.org/sqlite`, `chatservice`, `output`, adapters, UI |
| `history/replay` | `history`, `automation` | none | `history/sqlite`, UI, `cli` |
| `history/sqlite` | `history`, `automation`, `privatefs`, `paths` | modernc sqlite | UI, `cli`, `chatservice` |
| `doctor` | `config`, `auth`, `storage`, `privatefs`, `paths`, `display`, `twitch`, `secret` | x/term (if used today) | `render`, `animation`, `theme`, `charm.land/*` |
| `twitch/irc`, `twitch/eventsub`, `twitch/helix` | `twitch`, `auth`, `secret`, `textsafe`, `twitch/jsonbody`, `twitch/eventstream`, `debuglog`, `sendquota` | gempir (irc), coder/websocket (eventsub) | UI, L2 except `twitch`, `config`, `storage`, `history`, `cli` |
| `twitch/eventstream`, `twitch/jsonbody` | `twitch` (eventstream only) | none | everything else |
| `storage` | `auth`, `secret`, `privatefs`, `paths` | none | UI, L2 |
| `sendquota` | `twitch`, `privatefs`, `paths` | x/sys | `auth`, UI, L2 |
| `output` | `automation` | none | `twitch` (after T-099), UI |
| `automation/fromtwitch` | `automation`, `twitch`, `textsafe` | none | UI, L2 |
| `config` | `display`, `secret`, `auth` (`TokenCredentials`, T-120), `twitch` (root only; allowed edge per ADR 0011, T-122), `privatefs`, `paths` | none | `theme`, `twitch/irc|helix|eventsub`, UI, `cli` |
| `debuglog` | `secret`, `privatefs` | none | `auth` (after T-079) |
| `notify` | `termtext` | none | UI, L2 |
| `assets` | `twitch` | none | UI, L2, `cli` |
| `theme` | `display` | none | `app`, `render`, `cli` |
| `render` | `twitch`, `theme`, `textsafe`, `emoji`, `termtext`, `display` | lipgloss, x/ansi | `animation`, `reveal`, `app`, L2, adapters |
| `reveal` | `render`, `display` | none | `app`, charm.land bubbletea |
| `animation` | `theme`, `termtext`, `display` | lipgloss | `render`, bubbletea, `app` |
| `app` | L0, `twitch`, `livechat`, `broadcast`, `capture` (interfaces), `history` (ports), `render`, `reveal`, `animation`, `theme`, `config` (UI prefs types only), `debuglog`, `assets` (`EmoteIndex`, declared exception), `notify` via port | bubbletea, lipgloss, x/ansi | `cli`, `bootstrap`, `history/sqlite`, `storage`, `twitch/irc|helix|eventsub`, `output`, modernc sqlite |
| `app/<sub>` | same as `app` minus `app` itself | same | `app` |
| `cli` | L0, L1, L2 entry points, `app` (RunClient entry), `theme` (presets for `profile`), `config`, `output`, `debuglog`, `doctor` | none | `bootstrap` (cycle), `animation` (after T-078), `twitch/irc|helix|eventsub`, `history/sqlite`, `storage`, `sendquota`, `assets` (all after T-132) |
| `bootstrap` | everything except `app` internals and `cmd/twi` | all | `cmd/twi` |
| `cmd/twi` | `cli`, `bootstrap` | none | everything else |
| any production file | | | any `*test` support package (`twitchtest`, `authtest`, `storagetest`, `livechattest`, `historytest`, `broadcasttest`, `adaptertest`, `archtest`) |

### 3.4 Import-boundary test spec (implemented by T-002)

File: `internal/archtest/imports_test.go`, package `archtest`, test-only (no non-test file in the package).

1. Enumerate packages with `go list -deps -json ./...` from the module root (find root by walking up to `go.mod`), or parse every non-test `.go` file under `internal/` and `cmd/` with `go/parser.ParseFile(..., parser.ImportsOnly)`. Prefer `go list` for transitive checks; keep the parser for test-file rules.
2. Build `direct map[string]set` and `transitive map[string]set` keyed by import path with the module prefix stripped.
3. Rules table:

   ```go
   type rule struct {
       pkg        string   // exact path or prefix ending in "/..."
       allow      []string // internal allowlist (prefix match); nil = no internal imports
       denyThird  []string // third-party prefixes denied
       transitive bool     // check transitive closure, not only direct imports
       why        string   // finding id + one-line reason
   }
   ```

   Encode table 3.3 as rules. Use `transitive: true` for L0, `twitch`, L2 application packages vs UI/third-party UI libs, and `doctor` vs `charm.land`.
4. Ratchet: `var knownViolations = map[string]string{"internal/app -> internal/history": "T-095", ...}`. Seed from today's graph. The complete list of edges at b7702a9 that table 3.3 denies (critic re-derived it with `go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./internal/... ./cmd/...`), each with the task that removes it: `app -> auth` T-079 (`inspect.go` redactor; `live_chat.go` goes with T-048), `app -> automation` T-095 (`recording.go`, `history_chat.go`), `app -> chatservice` T-095 (`service_chat.go`, `service_irc.go`), `app -> history` T-095, `app -> output` T-099; `animation -> render` T-123 (`animation/reveal.go`); `cli -> animation` T-078 (`setup.go` `animation.Modes`), `cli -> assets|sendquota|storage|twitch/irc|twitch/helix|twitch/eventsub` T-132; `config -> theme`, `config -> twitch` T-121; `debuglog -> auth` T-079; `doctor -> render|animation|theme` T-078; `output -> twitch`, `output -> textsafe` T-099 (needs-check: if `output` keeps sanitising, allow `textsafe` in 3.3 instead); `producer -> runtimeauth` T-110, `producer -> sendquota` T-110 (needs-check, else T-113); `runtimeapp -> twitch/helix` T-109; `runtimeauth -> twitch/helix` T-108, `runtimeauth -> twitch/jsonbody` T-108, `runtimeauth -> sendquota` T-075 (`WithAccountLock` becomes `privatefs.WithLock`); `twitch -> auth` T-120. Every other edge in today's graph is allowed by 3.3. If T-002 finds an edge not in this list, add it with the owning task or stop and report. Fail when a new edge violates a rule. Fail when a `knownViolations` entry no longer exists ("remove stale entry X, fixed by T-nnn").
5. Test-file rules: separate table and allowlist (render tests may import `twitch/irc` until T-178; app tests may import `twitch/helix` until T-178).
6. Production-imports-test-support rule: any import path ending in `test` under `internal/` from a non-test file fails.
7. File-content rule (from ARCH-022): only `privatefs` may reference `unix.Flock` or `syscall.Flock` (grep inside the test).
8. Fold `internal/twitch/boundary_test.go` and `internal/chatservice/boundary_test.go` into the table once equivalent; keep their rationale strings in `why`.
9. Self-check: a test case verifies the rule engine with a synthetic graph (render -> cli must fail).
10. Runs under plain `go test ./...` in CI. No new tool dependency.

### 3.5 Size and complexity budgets (implemented by T-003)

| Metric | Budget | Today worst | Enforcement |
| --- | --- | --- | --- |
| Non-test file length | <= 400 lines (target); hard fail above allowlist | `app/shell.go` 2,912 | ratchet allowlist |
| Test file length | <= 800 lines | `app/shell_test.go` 3,168 | ratchet allowlist |
| Function / method body | <= 60 lines | `chatservice.Service.run` 261, `consumeHistory` 290 | ratchet allowlist |
| Methods per named type | <= 25 (`shellModel` target <= 120 during migration, then <= 40) | `shellModel` 300 | ratchet allowlist |
| Fields per struct | <= 15 | `shellModel` 51, `shellLayout` 35, `channelState` 26, `irc.Client` 23, `runner` 20 | ratchet allowlist |
| Parameters per func | <= 5 (excluding receiver; `ctx` counts) | several cli funcs | ratchet allowlist |
| Non-test lines per package | <= 4,000 | `app` 15,072, `cli` 5,394 | ratchet allowlist |

CI check spec:

1. `internal/archtest/budget_test.go` walks every `.go` file under `internal/` and `cmd/` with `go/parser` + `go/ast`:
   - file lines = `fset.Position(file.End()).Line`;
   - function lines = end line minus start line of `FuncDecl.Body`;
   - methods per type = count of `FuncDecl` with a receiver, grouped by base type name per package;
   - struct fields = sum of `len(field.Names)` (embedded counts 1) per `TypeSpec` with `StructType`;
   - params = flattened `FuncType.Params` names count;
   - package lines = sum of non-test file lines per directory.
2. Allowlist file `internal/archtest/testdata/budgets.json`: `{"file:internal/app/shell.go": 2912, "func:internal/chatservice.(*Service).run": 261, "type-methods:internal/app.shellModel": 300, ...}`. Seed it with today's exact values in T-003.
3. Fail if a metric exceeds its budget and has no allowlist entry, or exceeds its allowlist value. Print the key and both numbers.
4. When a value drops below its allowlist entry, log `lower budgets.json entry K from A to B`; with `-args -ratchet` the test rewrites the file. Split tasks must lower their entries in the same commit (acceptance criterion of every phase-3 task).
5. Generated files and `testdata/` are excluded.
6. Runs under `go test ./internal/archtest`, so CI needs no new step. TEST-016 asked for a bash script; the Go test replaces it (same behaviour, one mechanism, works on all platforms).

### 3.6 Naming decisions where lanes disagreed

| Topic | Lane proposals | Decision | Why |
| --- | --- | --- | --- |
| TUI chat adapter package | `chatsource` (SHELL-004), `livechat` (ARCH-002) | `internal/livechat` | Distinct from `chatservice`; matches glossary "Source". |
| Recorder use case | `capture` (CLI-009, ARCH-006), `chat/recorder.go` or `history/recorder` (DATA-004) | `internal/capture` | One owner for capture semantics; keeps history an adapter+ports package. |
| Private-file kernel | `privatefs` (SEC-007, DATA-023, ARCH-022), sendquota-local `privatefs.go` (NET-016), `lockfile` (CLI-026), `accountlock` (NET-016) | `internal/privatefs` with `WithLock` | One policy, one lock implementation. |
| Path resolution | `paths` (DATA-024), `xdgstate` (TEST-029) | `internal/paths` (includes `StateDir`) | Superset. |
| Cell math | `render/cells.go` (FEAT-008), `termtext` (UI-017) | `internal/termtext` | animation, app, notify and render all need it; render must not be imported by notify/animation. |
| Display vocabulary | `display` (UI-002), config-owned allowed lists (ARCH-016, DATA-021) | `internal/display` leaf; `config.Validate` uses it | Removes doctor's UI imports; config stays UI-free. |
| Secret kernel | `auth.Secret` (SEC-001), `internal/secret` (ARCH-023) | `internal/secret`; `auth.Credential` uses `secret.Secret` | debuglog/storage need redaction without the OAuth package. T-079 lands before T-104. |
| Credential use cases | `cli/credentials.go` then `internal/credentials` (CLI-017, SEC-012) | `internal/credentials` | |
| Exit codes file | `exitcode.go` (CLI-004), `exitcodes.go` (SEC-019) | `internal/cli/exitcode.go` | |
| Twitch -> record translation | `automation/fromtwitch` (CLI-023), `capture/translate.go` (ARCH-009) | `internal/automation/fromtwitch` | Usable by output, capture and history replay; automation root stays a leaf. |
| Composition root | `internal/bootstrap` (CLI-002), runner in cli (ADR 0010, ARCH) | `internal/bootstrap`, introduced last (T-132), cli keeps the runner as command adapter | Removes adapter imports from cli; ADR 0011 supersedes the bootstrap part of ADR 0010. |
| History source location | `livechat/history_source.go` (ARCH-002), `history/chatsource` (FEAT-017) | `livechat/history_source.go` over `history.Reader` port with injected opener | Avoids history importing livechat. |
| UI-free timeline | `app/chatcore` (SHELL-010) | `internal/app/timeline` | Matches glossary. |
| Text input | `line_editor.go` (SHELL-019), `text_input.go` (FEAT-012) | `internal/app/line_editor.go` with `lineEditor` | Single file name. |
| Overlay registry | `overlay.go` + `overlayPanel` (SHELL-011), `overlay_registry.go` + `overlayController` (FEAT-001) | `overlay_registry.go`, interface `overlayPanel` | |
| Size ratchet | bash script (TEST-016) | Go test in `internal/archtest` | One mechanism (3.5). |
| Fakes location | `apptest` (SHELL-029), `fake_chat_test.go` (FEAT-016 cycle note) | `livechat/livechattest` after T-095; before that `app/fake_chat_test.go` + cli-local stub | Avoids the import cycle FEAT-016 identified. |

---

## 4. God-file and god-type split maps

Rules for every map:

- Moves are same-package first (phase 3). Package moves come later (phases 4-6) and are listed in the "Final home" column.
- Line numbers are from b7702a9. Before each move run `grep -nE '^(func|type|var|const) ' <file>` and move by symbol, not by line.
- One destination file per commit. `go build ./... && go test ./<pkg>/` after each. Review with `git diff -M --color-moved=zebra`.
- A move commit contains no logic change. If a test has to change, the commit is not a move.
- Lower the `budgets.json` entries in the same commit (section 3.5).

### 4.1 `internal/app/shell.go` (2,912 lines) -> T-052, T-053, T-054, T-055

Final state: `shell.go` deleted. No resulting file over 400 lines. The table covers every top-level declaration in `shell.go` at b7702a9 (critic checked all 154 `^(func|type|var|const)` lines against it).

| Source symbol(s) (line) | Destination (phase 3, package `app`) | Final home | Task |
| --- | --- | --- | --- |
| `ClientOptions` (52), `fdWriter` (70), `RunClient` (431), `RunClientWithOptions` (437), `programOptions` (491), `isInteractiveTerminal` (1725) | `run.go` | `run.go`; `ClientOptions` reshaped by T-120/T-133 | T-053 |
| `splashDeadline` (484) | `splash.go` | same | T-053 |
| `shellModel` (74), `twitchServices` (171), `newShellModel` (504), `newLiveModelWithClockAndOptions` (548), `Init` (583), `activeChannelState` (1734), `activeChannelName` (1741), `clampMin` (1748) | `model.go` | `model.go`; fields shrink via T-149 | T-053 |
| `newLiveModelWithClock` (544) | `helpers_test.go` | same | T-053 |
| `channelMetricsState` (202) | `channel_metrics.go` | same | T-053 |
| `runtimeMetricsState` (216) | `status_metrics.go` | same | T-053 |
| `activityState` (233) | `activity.go` | `activity.go` (`activityLog`, T-148) | T-053 |
| `emoteIndexState` (247) | `emote_lookup.go` | same | T-053 |
| `displayState` (255) | `display_toggles.go` | same | T-053 |
| `frameState` (270) | `animation_clock.go` | `frame_clock.go` (T-123) | T-053 |
| `paneState` (288) + layout consts | `pane_size.go` | `layout.go` (T-136) | T-053 |
| `shellTab` (300), `tabForShortcutRune` (323) | `tabs.go` | same | T-053 |
| `shellFocus` (334), `cycleFocus` (2015), `focusName` (2826) | `focus.go` | same | T-055 |
| `composerSendState` (342), `queuedComposerSend` (352), `composerSendCompletedMsg` (418) | `composer_send.go` | same; send state narrowed by T-145 | T-053 |
| `composerReplyContext` (362), `selectReplyMessage` (2721), `startReplyMode` (2755), `replyableMessages` (2765), `replyContextFromMessage` (2783), `displayReplyAuthor` (2800), `compactReplyText` (2810), `replyContextLine` (2814) | `reply.go` | same | T-055 |
| `insertComposerText` (2663), `truncateRunesAtClusterBoundary` (2695), `deleteComposerRune` (2712) | `composer.go` | replaced by `line_editor.go` (T-028 runs first and already moves them) | T-028 |
| `Update` (608), `updateTimers` (742), `updateAsyncResults` (792), `withAsyncAssetCommands` (2522), `batchNonNil` (2532) | `update.go` | `update.go` flat router (T-150) | T-053 |
| `chatClient*Msg` (393-413), `reconnectCompletedMsg` (424), `updateChatStream` (636), `markStreamClosed` (712), `droppedMessageCount` (857), `nextIncomingCommand` (2087), `receiveCommand` (2112), `nextClient*Command` (2124-2179) | `chat_stream.go` | same; batched by T-155 | T-053 |
| `mockIncomingMessageMsg` (385), `mockAnimationTickMsg` (391) | `mock_source.go` | deleted by T-133 (mock becomes a Source) | T-053 |
| `applyModeration` (2199), `applyUserState` (2238), `ingestMessage` (2286), `enqueueMessage` (2298), `messageTargetsActiveChannel` (2378), `appendStaticMessage` (2425) | `chat_ingest.go` | `app/timeline` service (T-139) | T-053 |
| `maybeNotifyForSystemEvent` (2336), `shouldNotifyForSystemEvent` (2365) | `system_notification.go` | `notification_policy.go` (T-125) | T-053 |
| `nextRevealID` (2389), `completeReveals` (2404), `revealQueueStates` (2448), `hasPendingReveals` (2463), `scheduleRevealTick` (2509), `refreshActiveRevealRows` (2545) | `reveal.go` | same; reveal engine in `internal/reveal` (T-123) | T-053 |
| `scheduleFrameTick` (2476), `advanceFrame` (2488), `animationConfigFor` (2561) | `animation_clock.go` | `frame_clock.go` (T-123, T-159) | T-053 |
| `debugStreamStatusResolveFailed` (731) | `stream_status.go` | same | T-053 |
| `statusLine` (883), `statusMetricRuns` (981), `liveBadgeRuns` (1004), `badgeTextRun` (1020), `connectionStatusColor` (1030) | `status_line.go` | pure `renderStatusBar(snapshot)` (T-151) | T-055 |
| `chatRowBlock` (368), `visibleChatRowBlocks` (1515), `chatRowCount` (1488), `visibleChatRows` (1047), `chatWindowStart` (1078), `chatRowBlockCount` (1655), `chatRowBlockRowCount` (1666), `messageVisibleForState` (1648), `chatRenderParams` (1563), `renderOptions` (2574), `messageRenderOptions` (2589), `authorMeta` (2627) | `chat_blocks.go` | `chat_viewport.go` (T-154) | T-054 |
| `chatRows` (1500) | `helpers_test.go` | same | T-054 |
| `assignChatAuthorGroups` (1584), `chatGroupIdentity` (1610), `chatGroupIdentityOf` (1615), `chatGroupIdentityEqual` (1631), `continuesActiveGroup` (2601); delete `chatAuthorGroupKey` (1635) | `chat_grouping.go` | same | T-054 |
| `styleChatRowWindow` (1428), `terminalRowString` (1786), `backgroundStyledLine` (1805), `messageRowString` (1812), `messageGroupBackground` (1860), `messageRailColor` (1876), `messageAuthorColor` (1893), `railGlyph` (1916), `messageGroupAuthorLabel` (1930), `messageGroupSeparatorString` (1948), `messageGroupPlainRuleString` (1962), `messageGroupHeaderString` (1981) | `chat_row_paint.go` | later `app/chatview` (pure) | T-054 |
| `chatView` (1086), `emptyFilterRow` (1673) | `chat_view.go` | same | T-054 |
| `noChannelRows` (1123), `emptyStateLine` (1139), `emptyStateHeadline` (1149), `emptyStateScanner` (1165) | `chat_empty_state.go` | same | T-054 |
| `activeChatterLabel` (1188), `sidebarView` (1205), `channelStatusIndicator` (1341), `channelStatusColor` (1358), `sidebarChannelLine` (1380) | `sidebar_view.go` | same (windowed by T-160) | T-055 |
| `activityLogView` (1250), `activityLogLine` (1286), `activityKindGlyph` (1322) | `activity_view.go` | same | T-055 |
| `helpView` (1684), `helpLineRuns` (1702), `helpLines` (2839) | `help.go` | same | T-055 |
| `messageFilterForShortcutRune` (2033), `toggleActiveMessageFilter` (2042), `resetActiveMessageFilters` (2048) | `message_filter.go` | `message_filter_ui.go` (T-148) | T-055 |
| `scrollBy` (2058), `clampScroll` (2066), `maxScrollOffset` (2077), `visibleRows` (2893) | `scroll.go` | same | T-055 |
| `fitLine` (1755), `fitBlock` (2905) | `text_cells.go` | deleted; callers use `termtext` (T-077) | T-055 |
| `var _ tea.Model = shellModel{}` (296) | `model.go` | same | T-053 |
| `tabChat`/`tabStreamInfo`/`tabMisc` const block (302), `shellTabs` (310) | `tabs.go` | same | T-053 |
| `composerSendState` const block (344) | `composer_send.go` | same | T-053 |
| `focusChat`/`focusComposer`/`focusSidebar` const block (336) | `focus.go` | same | T-055 |
| `statusWidth*` const block (869) | `status_line.go` | same | T-055 |
| `messageGroupTint` (1850), `messageRailTint` (1855) | `chat_row_paint.go` | same | T-054 |
| top const block (27-48), split by consumer: `defaultShellWidth`, `defaultShellHeight` -> `model.go`; `mockIncomingDelay` -> `mock_source.go`; `mockRevealDelay` (renamed `revealTickInterval` by T-052) -> `reveal.go`; `sidebar*Size`, `sidebarMinWidth`, `activityLog*` -> `pane_size.go`; `splashDuration` -> `splash.go` (T-053); `sidebarCloseAffordance` -> `sidebar_view.go` (T-055); `noChannelHeadline`, `emptyState*` -> `chat_empty_state.go` (T-054) | as listed | `layout.go` for the pane sizes (T-136) | T-053, T-054, T-055 (each moves the constants whose destination file it creates) |

Phase B (after T-139/T-149): move the pure files (`chat_row_paint.go`, `chat_grouping.go`, pure parts of `chat_blocks.go`) to `internal/app/chatview` with no `shellModel` receiver.

### 4.2 `shellModel` (51 fields, 300 methods) -> T-137..T-151

Target root fields (<= 15): `width`, `height`, `focus`, `activeTab`, `env *shellEnv` (channels, services, lifetime, logger, clock), `overlays overlayStack`, `status statusBar`, `composer composerModel`, `chat chatPane`, `markers markers.Model`, `streamInfo streaminfo.Model`, `theme activeTheme`, `prefs preferences`, `notice statusNotice`, `layout shellLayout`.

| Field group today (shell.go:74-158) | New owner | Task |
| --- | --- | --- |
| six overlay `open` flags + per-overlay state | `overlayStack{active overlayKind; panels map[overlayKind]overlayPanel}` | T-137 |
| `composerText`-related, send state, reply | `composerModel` (+ `composerDraft` in `channelState`) | T-138, T-145, T-149 |
| status metrics, runtime metrics, channel metrics | `statusBar` with `statusSnapshot()` | T-151, T-149 |
| `misc` | `markers.Model` (package `app/markers`) | T-057, T-149 |
| stream info + category picker | `streaminfo.Model` | T-059, T-149 |
| theme, tokens | `activeTheme{palette, tokens, rails}` | T-157 |
| `effectiveConfig` (whole config incl. secrets) | `preferences` + `SessionIdentity` | T-121, T-144 |
| mock fields | removed (mock is a `livechat.Source`) | T-133 |
| nine Helix services | `*broadcast.Session` | T-120 |
| `animationMode string`, avatar string | `display.MotionMode`, `showAvatars bool` | T-135 |

### 4.3 `internal/app/channel_state.go` `channelState` (26 fields) -> T-138, T-139

All 26 fields at b7702a9 (`channel_state.go:28-58`), grouped as the SHELL-009 lane entry does. The lane title says 28; the struct has 26.

| Concern | Fields today | New type (file) | Owned writes |
| --- | --- | --- | --- |
| Timeline | `messages`, `activeOrder`, `activeMessages`, `localEchoes`, `revealQueue`, `scrollOffset`, `unread` | `chatTimeline` (`chat_timeline.go`, later `app/timeline`) | only `chat_timeline.go` writes these fields (grep check from SHELL-009 stop condition) |
| Composer draft | `composerText`, `replyTo` | `composerDraft{text, replyTo}` (`composer_draft.go`) using `lineEditor` | `appendDraft`, `setDraft`, `clear` |
| Send pipeline | `activeSend`, `sendQueue`, `sendState`, `sendFeedback` | `sendPipeline{active, queue, state, feedback}` (`send_pipeline.go`) | |
| Self identity | `selfBadges`, `selfDisplayName`, `selfColor` | `selfIdentity{badges, displayName, color}` | |
| Broadcaster | `broadcasterID`, `broadcasterIDRequested` | `broadcasterRef{id, requested}` | |
| Live status | `live`, `liveStatusKnown`, `liveSince`, `viewerCount` | `liveStatus{live, known, since, viewerCount}` | |
| Stay on `channelState` | `name`, `status`, `messageFilters`, `roster` | `channelState` | |

### 4.4 `internal/app/live_chat.go` (1,222 lines, dead in production) -> T-048

The table covers all 77 top-level declarations in `live_chat.go` at b7702a9 (critic-checked). The error variables are not dead: see the second row.

| Symbol(s) | Fate |
| --- | --- |
| `LiveChatClient` (37), `var _ ChatClient = (*LiveChatClient)(nil)` (80), `LiveChatClientOptions` (87), `NewLiveChatClient*` (106-136), `newLiveChatClient` (136), all 42 `*LiveChatClient` methods (`Messages`..`swapSession` 188-751 and `handleEvent`..`emitState` 806-950), `liveChatSession` (757) and its methods `stop` (770), `suppressed` (797), `defaultLiveChatBuffer` (20), consts at 22, `stateFromNotice` (990), `isTerminalEvent` (1088), `channelJoiner` (341) | Delete. |
| `ErrReconnectUnavailable`, `ErrReconnectInProgress`, `ErrLiveChatClientClosed` (var block at 92-96) | **Keep.** Production callers outside this file: `command_palette.go:508,521`, `service_chat.go:139,177,184`. Move unchanged to `chat_errors.go` (later `livechat/errors.go`). Renaming `ErrLiveChatClientClosed` is out of scope for T-048. |
| `recordRuntimeJoin`/`recordRuntimePart`/`replayRuntimeChannels` (281-339) logic | Re-implemented once as `runtimeChannels` in `chat_runtime_channels.go` by T-039 (ServiceIRCClient uses it); then delete here. |
| `stateFromConnectionEvent` (951), `messageFromNotice` (1005), `messageFromUserNotice` (1021), `userNoticeSystemEventID` (1047), `userNoticeRawTags` (1063), `noticeDisplayFragments` (1209), `cloneAppStringMap` (1077, replace with `maps.Clone`) | `chat_event_mapping.go` (later `livechat/events.go`) - keep only those with a non-test reference after the deletion (`go build` + `staticcheck` U1000 decide). |
| `credentialRedactor` (33), `retryHint` (100), `authFailedDetail` (104), `credentialSafeError` (1095), `isRateLimited` (1106), `credentialSafeSendError` (1110), `credentialSafeDetail` (1125), `credentialSafeSendDetail` (1135), `detailOrFallback` (1145), `redactCredentialText` (1153) | `chat_errors.go` (later `livechat/errors.go`, `SafeDetail` exported). |
| `LiveChatTransportFactory` (85) | `chat.go` as `ChatTransportFactory` with a type alias for one commit; later `livechat/ports.go`. |
| `nonEmptyStrings` (1157) | `text_cells.go` or inline. |
| `captureEvent` (1170), `captureLost` (1189), `captureFailure` (1199) | Delete if only LiveChatClient uses them; otherwise move to `service_chat.go` (needs-check by compiler). |
| Debug methods in `debug.go:83-101` and transport attrs (FEAT-027) | Delete with the client; shared attrs move to `live_chat_debug.go` only if a non-test caller remains. |
| `live_chat_test.go` (1,693), `live_recording_test.go` | Port behaviour tests worth keeping (close during reconnect, no emit after close, join replay, drop accounting, credential redaction, auth failure) to `service_chat_test.go`/`service_irc_test.go` against a fake `chatservice.Reader`; delete the rest. |
| `cli/cli_test.go` (18 uses) | Use `NewServiceIRCClient` or the test stub. Rename cli hook `newLiveChatClient` to `newChatSource`. |

### 4.5 `internal/cli/cli.go` (1,394 lines) -> T-060

Same package moves. Composition files are named `compose_*.go` so T-132 can move them to `internal/bootstrap` as a unit.

| Source symbol(s) (line) | Destination | Final home |
| --- | --- | --- |
| `usage` (32), `Run` (298), `RunContext` (307) | `commands.go` | `commands.go` command table (T-127); `Run` deleted (T-131) |
| `configFlagUsage` (716), `addConfigFlag` (718), `parseConfigPathFlag` (724), `loadConfigOrReport` (744), `reportLoadConfigError` (753), `channelFlags` (1279) + `String`/`Set`, `channelKeys` (1317); also `stringList`/`csvChannels` (`data_options.go:17-33`), `optionalTextFlag`/`optionalBoolFlag`/`enumFlag` (`setup.go:404-472`), `rejectPositionalArgs` (`login.go:352-359`) | `flags.go` | same; `channelListFlag` (T-128) |
| `runConfig` (757) | `config_cmd.go` | same |
| `customProfileName` (818), `runProfile` (822), `runProfileList` (845), `runProfileShow` (865), `runProfileSet` (888), `validHexColor` (982) | `profile_cmd.go` | same; identifiers renamed `runThemeCommand*` when touched (ARCH-026) |
| `runDoctorContext` (994), `printDoctorCheck` (1050), `reportable` (1056), `credentialFileDoctorCheck` (1245) | `doctor_cmd.go` | same |
| `credentialLoadStatus` (286), `applyStoredCredentials` (1060), `refreshCapabilityWarning` (1117), `credentialPrecedenceHint` (1129), `credentialStorePath` (1136), `credentialStoreLabel` (1143), `credentialStoreLocation` (1153), `applyCredentialRecord` (1163), `credentialStoreUnavailableMsg` (1184); `credentialStore`/`selectAccount` (`accounts.go:14-29`) | `credentials.go` | `internal/credentials` (T-107) |
| `chatOptions` (361), `parseChatFlags` (375), `chatConfig` (408), `runChatContext` (422), `runMockChatContext` (463) | `chat_cmd.go` | same |
| `runLiveChatSessionContext` (486), `resolveLiveChatIdentityContext` (570), `validateLiveChatConfig` (609), `validateLiveChatToken` (631), `staleUsernameWarning` (677), `newTwitchSecretRedactor` (690), `liveTokenValidationError` (698), `liveTokenValidationDetail` (707) | `chat_live.go` | same |
| `runHistoryChat` (1325), `runServiceChat` (1349); `acknowledgedSender`, `newAcknowledgedSender`, `*SendingSource` (`producer_bootstrap.go:100-153`) | `chat_sources.go` | same; one `sendingSource` (T-126) |
| `liveIRCTransportFactory` (89), `liveIRCConfig` (97); all of `runtime_auth.go`; `persistRefreshedIRCCredentials` (1186), `refreshedCredentialRecord` (1210) until T-050 deletes them | `compose_irc.go` | `bootstrap/irc.go` |
| helix consts (140), `twitchAPIConfigured` (158), `newHelixAdapter` (175), `new*Lookup/Manager` factories (193-278), and the closure at `dependencies.go:55-69` as `newLiveClientOptions(cfg, holder)` with the orphan comment `cli.go:131-138` | `compose_helix.go` | `bootstrap/helix.go` |
| `login.go:76-80, 433-536` (callback waiter) | `login_callback.go` | same (T-062) |
| `login.go:538-593` (`openBrowser`) | `login_browser.go` + `login_browser_unix.go` | same (T-022 fixes it first) |

After the split: delete `cli.go` (`doc.go` exists). No cli file over 400 lines except `produce.go` and `consume_history.go` until T-111/T-101.

### 4.6 `internal/storage/credentials.go` (912 lines) -> T-063

| Source symbol(s) (line) | Destination |
| --- | --- |
| `CredentialStore` (50), `CredentialRecord` (59), `CredentialRecordFromLoginResult` (74), `Redactor` (95), `Clone` (100), `cloneCredentialScopes` (896) | `credential_record.go` |
| `MarshalCredentialFile` (215), `ParseCredentialFile` (225), `credentialFileRecord` (552), `credentialFileTwitch` (557), `credentialFileFromRecord` (570), `toRecord` (588), `formatCredentialTime` (611), `parseCredentialTime` (618), `maxCredentialFileBytes` (125) | `credential_file_codec.go` |
| `CredentialFilePlan` (107, reduced to `{Path}` per DATA-027), `DefaultCredentialFilePath` (129), `NewCredentialFilePlan` (139), `Validate` (159), `validateError` (180), `ValidateCredentialDirectoryMode` (186), `ValidateCredentialFileMode` (198), `credentialSpecialModeBits` (208), consts (119); delete `CredentialMigration` (117) and the T009/T010 comment | `credential_file_plan.go` |
| `CredentialFileStore` (244) and methods `Plan`..`DeleteCredentials` (276-413), constructors (252-265), `checkCredentialFile` (632) | `credential_file_store.go` |
| `validateCredentialDirectory` (649), `ensureCredentialDirectory` (657), `validateCredentialDirectoryInfo` (684), `validateCredentialReplacementTarget` (695), `validateCredentialFileInfo` (706), `writeCredentialFileAtomically` (717), `validateCredentialTempFile` (775), `syncCredentialDirectory` (789) | `credential_fsguard.go` (temporary; replaced by `privatefs` in T-074) |
| `credentialStoreError` (801) + `Error`/`Is`, `credentialOperationError` (819), `credentialMalformedPayloadError` (829), `sanitizedCredentialMessage` (840), `credentialErrorMatches` (856), Err vars (32) | `credential_errors.go` |
| `credentialFilePlatform` (875), `validate` (881) | merge into `credential_platform_unix.go` / `_other.go` |
| `MemoryCredentialStore` (416-516), `FailingCredentialStore` (518-550), `cloneCredentialRecords` (903) | `internal/storage/storagetest/fakes.go` (T-049) |

### 4.7 `internal/render/message.go` (869 lines) -> T-064

| Source symbol(s) (line) | Destination |
| --- | --- |
| `Options` (57), `DefaultOptions` (78), `layout` (85), `badgeMode` (89), `emoteHighlightBlend` (97), `emoteHighlight` (103), `emojiHighlight` (112), `AssetOptions` (121), `FallbackAssetOptions` (131), `withFallbackWidths` (141); extract `Options.normalized()` from `Rows` 160-169 | `options.go` |
| `AuthorMeta` (27) + `empty`/`now`, `usernameFragment` (189), `usernameFragmentWithColor` (197), `authorMetaFragments` (220), `usernameColor` (715), `displayAuthor` (726), `avatarFallbackFragment*` (742-748), `avatarFallbackText` (773), `initials` (785) | `author.go` |
| `humanizeDuration` (258), `timestampWidth` (296), `relativeTimestampWindow` (813), `timestampText` (822), `relativeMessageAge` (838) | `timestamp.go` |
| consts (280), `prefixDecorations` (301), `chooseDecorations` (317), `width` (347), `messagePrefix` (367), `firstMessageFragment` (430) | `prefix.go` |
| `messageContent` (443), `deletedFragment` (458), `replyFragments` (472), `noticeFragments` (492), `bodyFragments` (514), `normalizedFragments` (524), `emoteFragment` (570), `emojiFragment` (588), `emoteFallbackFragments` (619), `splitTextFragments` (658) | `body.go` |
| `emoteAssetKind` (603), `emoteFragmentRef` (605), `emoteAssetRef` (846), `emojiAssetRef` (857); `badgeAssetKind/ID/Ref` from `badges.go` | `assets.go` |
| `Rows` (159), consts (16) | `rows.go` (rename of what remains) |
| `message_test.go` | split along the same seams |

### 4.8 `internal/twitch/irc/client.go` (984 lines) -> T-050, T-115, T-116

| Source symbol(s) (line) | Destination |
| --- | --- |
| `credentialSafeError` (753), `redactError` (775), `errMissingChannel` (148), `errAuthRetryable` (491) | `errors.go` |
| `normalizeChannels` (779), `normalizeChannel` (797), `stripControlChars` (807); `containsChannel` (676) -> `slices.Contains` | `channels.go` |
| `observeOwnRole` (927, delete), `observeOwnRoleFrom` (930), `resetRoles` (963), `roleForChannel` (964) -> `roleTracker{mu; roles}` + pure `roleFromBadges` | `roles.go` |
| drop-oldest emit closure inside `Connect` (278-299) | `twitch/eventstream` Sink (T-091), used from `event_sink.go` |
| maintenance goroutine (309-353) | `maintenance.go`: `startMaintenance(ctx, lease, emit) (stop func())` |
| `connectWithAuthRefresh` (456), `connectOnceWithAuthRefresh` (493), `persistOAuthRefresh` (717), `refreshPersistenceWarning` (735) | `auth_refresh.go` |
| `oauthRefreshConfig` (819), `oauthRefreshResponse` (829), `available` (837), `refresh` (845) HTTP exchange | delete (T-050) |
| `registerHandlers` (369) | `handlers.go` single dispatch handler (T-115) |
| `Send` (547), `actionWireText` (603), `requireConnected` (615), `reserveSend` (973) | `send.go` |
| `Join` (625), `Depart` (655, renamed `Part` with forwarder) | `join.go` |
| `Config` (40), `OAuthRefresh` (67, alias to `auth.RefreshResult`), `Redactor` (78) | `config.go` |
| `Client` (104), `NewClient` (158), `DroppedEvents` (152), `Close` (685), `currentClient` (707), `Connect` (220, split into `reserveInitialLease`, `startSession`, `runValidation`) | `client.go` (<= 300 lines), `connect.go` |
| `newSession` var (713) | `Config` field (T-114) |
| `chatSession` interface (82) | shrinks to ConnectContext/Disconnect/Join/Part/Say/Reply in `managed_session.go` (T-115) |

### 4.9 `internal/twitch/irc/normalize.go` (573 lines) -> T-067

| Group (lines) | Destination |
| --- | --- |
| Connect/Disconnect/Reconnect/Notice/Raw/RoomState/UserState/Join/Part, `membershipEvent` (58-268 part) | `normalize_session.go` |
| `authNoticeTexts`, `isAuthNoticeText` (82-104) | `wire.go` (T-031) |
| PrivateMessage, `normalizeChatMessage`, UserNotice, `normalizeReply`, `parseBitsTag`, `parseFirstMessageTag` | `normalize_chat.go` |
| ClearChat, Clear | `normalize_moderation.go` |
| `normalizeBadges`, `parseBadges`, `parseBadgeInfo`, `userLogin` | `normalize_badges.go` |
| emotes, fragments, mentions, coalesce, `twitchEmoteAssetRef` (283-466) | `normalize_fragments.go` |
| test-only dispatcher (22-56) | `normalize_dispatch.go` as production `normalizeMessage(msg, now)` |
| clone helpers (529-573) | generic `cloneNonEmpty` over `maps.Clone`/`slices.Clone` |
| `rawEventTODO` (18, 53, 265) | delete (T-051/T-118) |

### 4.10 Other flagged files

| File (lines) | Split | Task |
| --- | --- | --- |
| `internal/cli/login.go` (602) | `login_callback.go` (waiter, later `auth/loopback`), `login_browser.go`, `login_output.go` (print*, presentMissing), `login.go` (flow) | T-022, T-062 |
| `internal/config/config.go` (620) | `types.go`, `load.go`, `env.go`, `parse.go`, `write.go`, `redact.go`, `paths.go` (symbol lists in data.md DATA-019) | T-065 |
| `internal/doctor/doctor.go` (664) | `doctor.go` (types, `RunWithOptions`), `registry.go` (ordered `checks` slice, `checkEnv`), `checks_config.go`, `checks_token.go` (tokenReport struct), `checks_terminal.go`, `checks_cache.go`, `checks_network.go`, `redact.go`, `probe.go` (from `storage/filesystem.go`) | T-066 |
| `internal/app/command_palette.go` (564) | `reconnect.go` (`reconnectingChatClient`, `requestReconnect`, `completeReconnect`, pure `reconnectOutcome`), `channel_open.go` (`switchChannelBy`, `switchChannel`, `asyncAssetCommand`), `channel_state.go` (`clearLocal`), later `command_registry.go` | T-058, T-147 |
| `internal/app/stream_info.go` (451) | `stream_info_state.go` (asyncStatus, values array, pure `diffChannelInfo`), `stream_info_commands.go`, `stream_info_view.go`, `helix_messages.go` (`helixUserMessage`) | T-059 |
| `internal/app/misc.go` (327) | rename to `stream_markers.go`; `selfBroadcasterID` -> `broadcaster.go` | T-057 |
| `internal/app/system_notification.go` (322) | `notification_policy.go` (app) + `internal/notify` (Desktop, Bell) + throttle | T-125 |
| `internal/app/service_chat.go` (375) | `handleReady`/`handleGap`/`handleReceived`, `openService`/`runLoop`, `drain[T]`, `offer[T]`; then package move to `livechat/service_source.go` | T-037, T-094, T-095 |
| `internal/chatservice/service.go` `run` (261-line func) | `run_state.go` (`runState`, `lossCounter`), `reconnect.go`, `capabilities.go`, `gap.go`; `run` <= 40 lines | T-068, T-080 |
| `internal/twitch/eventsub/client.go` (403) `run` 108 lines | `session.go`, `handover.go`, `dedupe.go`, `subscribe.go`, `sanitize.go` | T-029, T-069, T-090 |
| `internal/history/store.go` (519) | `migrate.go`, `open.go`, `record.go`, `append.go`, `moderation.go`, `rows.go`, `kinds.go`, `policy.go`, then all SQL into `history/sqlite/` | T-016, T-070, T-071, T-102 |
| `internal/history/attachment.go` (327) | logic to `internal/capture/recorder.go`; thin wrapper then deleted | T-097 |
| `internal/history/retention.go` | `planPrune`/`applyRetention`/`reclaimSpace`; checkpoint I/O -> `checkpoint.go` | T-072, T-075 |
| `internal/history/coverage.go` | `Status` split; DTOs to `output/history_status.go` | T-072 |
| `internal/sendquota/{quota,connection,leases}.go` | `store.go`, `send_permits.go`, `connection_permits.go`, `leases.go`, `limit_error.go`; private-file plumbing -> `privatefs` | T-075, T-113 |
| `internal/twitch/{client,messages}.go` | `chat_session.go`, `chat_event.go`, `chat_message.go`, `credentials.go`, `emote_cdn.go` | T-119 |
| `internal/twitch/{channel,marker,clip,follower,subscription,stream,game,user,followed_channel,moderated_channels}.go` | `internal/broadcast` | T-120 |
| `internal/twitch/token_validation.go` | `internal/auth/token_validation.go` | T-120 |
| `internal/auth/secret.go` | `internal/secret/secret.go` | T-079 |
| `internal/animation/reveal.go` (465), `clock.go` | `internal/reveal`, `internal/app/frame_clock.go` | T-123 |
| `internal/cli/produce.go` (487) | `produce_batch.go` (`produceBatch`, `receiptWriter`, `forEachProducerRecord`) | T-111 |
| `internal/cli/consume_history.go` (315) | `history/replay` + `history/cursor_key.go` | T-101 |
| `internal/theme/presets.go` (720) | Not split: it is a data table (UI-027 rejected as taste). Allowlist it in `budgets.json` with reason "data table". | none |
| `internal/auth/oauth.go` (564) | Token exchange moves to `tokenendpoint.go` (T-105); re-measure after. | T-105 |
| `site/index.html` (1,009) | `site/styles.css`, `site/walkthrough.js`, HTML only | T-073 |

### 4.11 Test god files

| File | Split | Task |
| --- | --- | --- |
| `app/shell_test.go` (3,168) | per-feature `_test.go` files listed in TEST-003 (shell_mock, inspect, composer_send, composer_reply, sidebar, system_notification, reveal_animation, layout_bounds, theme_settings, emote_picker, emote_index, command_palette, message_filter, reconnect, splash_chat, broadcaster_lookup, status_metrics); fixtures in `testsupport_test.go`, `fakes_ports_test.go` | T-005, T-056 |
| `cli/cli_test.go` (2,678) | `cli_testsupport_test.go`, `root_help_test.go`, `debug_log_test.go`, `setup_test.go`, `login_test.go`, `chat_command_test.go`, `credential_status_test.go`, `profile_test.go`, `config_command_test.go`, `doctor_command_test.go`, `dependencies_test.go` | T-013, T-061 |
| `app/live_chat_test.go` (1,693) | ported or deleted with LiveChatClient | T-048 |
| `irc/irc_client_test.go` (1,258) | `fake_session_test.go`, `client_config_test.go`, `oauth_refresh_test.go`, `client_send_test.go`, `client_lifecycle_test.go`, `normalize_test.go` (from `irc_test.go`) | T-117 |
| `render/message_test.go` | split with T-064 | T-064 |

---

## 5. Migration plan (strangler, in phases)

Principles:

1. **Pin before you move.** Characterization tests and goldens land before the code they protect moves (phase 0). A move task never edits a test except to change a package clause, an import path or a helper name.
2. **Build green after every task.** Every task ends with the gates in 5.1. No task leaves a broken intermediate state on the branch.
3. **Behaviour-preserving moves separate from behaviour changes.** A task that changes behaviour says so in its title ("behavior:") and its commit type is `fix` or `feat`; a move is `refactor`. Never both in one commit.
4. **Bugs first, then moves, then shapes.** Correctness and security fixes (phase 1) are small and land against today's layout so they are not lost in a move. Moves (phase 3) happen before new abstractions (phases 4-6), so the abstractions are written against small files.
5. **Ratchet.** `internal/archtest` (import rules and budgets) only ratchets down. Every move lowers its budget entries; every boundary task removes its `knownViolations` entry.
6. **Phases group work; they are not barriers** except the checkpoints marked "hard". A task may start as soon as its `depends_on` are merged and no task in flight touches the same file (section 6.0).

### 5.1 Gates (run at the end of every task)

Run every gate in the isolated environment `docs/development.md` ("Tooling") prescribes, so tests and smoke runs never read the agent's real config, cache or Twitch credentials:

```sh
export GOTOOLCHAIN=auto TERM=xterm-256color
export XDG_CONFIG_HOME="$(mktemp -d)" XDG_CACHE_HOME="$(mktemp -d)"
export TWI_TWITCH_USERNAME= TWI_TWITCH_OAUTH_TOKEN= TWI_TWITCH_REFRESH_TOKEN=
export TWI_TWITCH_CLIENT_ID= TWI_TWITCH_CLIENT_SECRET=
export TWITCH_USERNAME= TWITCH_ACCESS_TOKEN= TWITCH_REFRESH_TOKEN=
export TWITCH_CLIENT_ID= TWITCH_CLIENT_SECRET=
```

```sh
gofmt -l . | (! grep .)                       # no unformatted files
go vet ./...
go build ./...
go test ./...
go test ./internal/archtest/                   # after T-002/T-003 exist
```

Additional at every checkpoint and before merging any concurrency task (tasks tagged `race`):

```sh
go test -race ./...
go tool staticcheck ./...
go tool govulncheck ./...
go mod tidy && git diff --exit-code go.mod go.sum
```

TUI-affecting checkpoints add:

```sh
GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkTUIWorkload' -benchmem -count 5 ./internal/app > /tmp/bench.txt
python3 scripts/profile-tui.py --check        # existing budget script; needs rg on PATH
```

`profile-tui.py --check` enforces timing budgets calibrated on one reference machine (comments at `scripts/profile-tui.py:19-20`). On other hardware treat timing/CPU failures as advisory and gate on the allocation and memory budgets; it also fails when sources change during the run.

Every checkpoint (C0..CF) also runs the smoke commands from `docs/development.md`:

```sh
go build -o /tmp/twi-validation ./cmd/twi
go run ./cmd/twi --help
go run ./cmd/twi chat --mock --channel example      # without a TTY it prints one frame and exits (mock_source.go:39-41)
go run ./cmd/twi doctor
go run ./cmd/twi config show
git diff --check origin/main...HEAD
```

Release checkpoints (end of phase 3, end of phase 6, final) add:

```sh
scripts/release-dry-run.sh --skip-docker
```

Each command is expected to finish in under 5 minutes on the reference machine; `go test -race ./...` is the slowest.

### Phase 0 - Guardrails and safety nets (T-001..T-013)

- **Goal.** Make the target architecture written down and enforced, and pin current behaviour of everything phases 1-3 will touch.
- **Entry.** b7702a9 green.
- **Work.** ADR 0011 + glossary; archtest import rules with ratchet; size/complexity budgets; CI least privilege; test support consolidation; shell harness; whole-frame goldens; characterization tests; render/theme pins; perf budget tests; test isolation from `$HOME`; schema contract tests; CLI test scaffolding.
- **Exit (hard checkpoint C0).**
  - `go test ./internal/archtest` passes with the seeded allowlists; a deliberate `render -> cli` import fails it.
  - `internal/app/testdata/views/*.txt` goldens exist and pass with `TZ=UTC`.
  - Every function listed in TEST-001 shows non-zero coverage (`go test -coverprofile=c.out ./internal/app ./internal/cli ./internal/twitch && go tool cover -func=c.out`).
  - Running the full suite with `HOME=$(mktemp -d)` leaves no `twi` directory under it.
  - All gates in 5.1 plus race/staticcheck/govulncheck green.

### Phase 1 - Correctness, security and data-loss fixes (T-014..T-047)

- **Goal.** Fix every confirmed bug and security gap against today's layout, each with a failing test first.
- **Entry.** C0 (characterization nets exist for the touched code).
- **Order inside the phase.** Data loss (T-014..T-017) -> security (T-019..T-022, T-029, T-040, T-041, T-047) -> correctness (rest). T-018 (perf quick win) lands early because it is one line and unblocks profiling.
- **Rules.** Each task is one `fix:` commit (or `fix:` + `test:` pair). User-visible behaviour changes get a CHANGELOG line under "Unreleased".
- **Exit (hard checkpoint C1).**
  - All phase-1 tests green, including the new failing-first tests.
  - `TestReplyIngestDoesNotScaleWithStoreSize` and `TestModerationCostIsIndexed` pass (non-short mode).
  - busy-one benchmark improves vs C0 baseline (benchstat), goldens identical.
  - Full gates incl. race/staticcheck/govulncheck.

### Phase 2 - Remove dead code and production test doubles (T-048..T-051)

- **Goal.** Delete what nobody calls so later moves carry less weight.
- **Entry.** C1. TEST-001 ports of LiveChatClient behaviour exist (T-008).
- **Exit.** `go list -deps ./cmd/twi | grep -E 'test$'` empty; `go tool nm` of the binary shows no `Fake*`/`MemoryCredentialStore`; `grep -rn LiveChatClient internal` empty; `irc` has no `net/http` import; archtest allowlist entries for these removed; gates green.

### Phase 3 - Mechanical god-file splits (T-052..T-073)

- **Goal.** No non-test file over 600 lines; the big ones gone (`shell.go`, `cli.go`, `storage/credentials.go`, `render/message.go`, `irc/normalize.go`, `config/config.go`, `doctor/doctor.go`, `login.go`), all inside their current packages.
- **Entry.** C1 + phase 2 merged for the same package (T-048 before T-053; T-049 before T-063).
- **Rules.** Pure moves. Same tests. `git diff -M --color-moved` shows only moved blocks plus import changes. Budgets lowered per commit.
- **Exit (hard checkpoint C3).**
  - `find internal cmd -name '*.go' ! -name '*_test.go' | xargs wc -l | sort -rn | head` shows nothing over 600 except allowlisted data tables (`theme/presets.go`) and files scheduled in phase 5 (`produce.go`, `irc/client.go`, `consume_history.go`, `history/store.go` until T-102).
  - Test count unchanged: `go test -list . ./... | wc -l` equals the C1 count (plus new tests only).
  - Release dry run green.

### Phase 4 - Shared kernels and value types (T-074..T-092)

- **Goal.** Create the small shared pieces the context extractions need: `privatefs`, `termtext`, `display`, `secret`, typed `GapReason`, `automation.Transport`, channel/asset/role/author value types, scope constants, exit codes, defaults, helix transport cleanup, `eventstream`.
- **Entry.** C3 for the packages touched.
- **Rules.** Introduce the new type with forwarders/aliases in one commit; migrate callers one package per commit; delete the forwarders in a final commit. Each step green.
- **Exit.** No alias left from this phase (`grep -rn 'type .* = ' internal | grep -v _test` reviewed); archtest entries removed for doctor->render/animation/theme and debuglog->auth; private-file code exists only in `privatefs` (archtest Flock rule passes).

### Phase 5 - Bounded-context extraction (T-093..T-132)

- **Goal.** Move application logic out of `app` and `cli` into `livechat`, `capture`, `history` ports + `history/replay` + `history/sqlite`, `credentials`, `broadcast`, `producer` ports; fix the identity model; inject sendquota; finish the irc split; create `internal/bootstrap`.
- **Entry.** Phase 4 kernels the task depends on.
- **Critical path.** T-093 -> T-094 -> T-095 -> T-096 -> T-097 -> T-098; T-100 -> T-101 -> T-102; T-079 -> T-104 -> T-105 -> T-107 -> T-108; T-110 -> T-111; T-114 -> T-115 -> T-116; T-120; T-126 -> T-127/T-128/T-129 -> T-132.
- **Exit (hard checkpoint C5).**
  - `go list -deps ./internal/app | grep -E 'internal/(history/sqlite|storage|twitch/(irc|helix|eventsub)|output)$'` empty.
  - `go list -deps ./internal/livechat ./internal/capture ./internal/chatservice ./internal/producer | grep charm.land` empty.
  - `go list -deps ./internal/runtimeauth ./internal/runtimeapp | grep twitch/helix` empty.
  - `grep -rn '"upstream_overflow"' internal --include='*.go' | grep -v _test` hits only `chatservice/gap.go` (and the history persisted literal const, if kept).
  - cli imports no `twitch/irc|helix|eventsub` (archtest rule enabled).
  - Full gates incl. race.

### Phase 6 - UI model decomposition (T-133..T-151)

- **Goal.** `shellModel` <= 15 fields and <= 120 methods; overlays through one registry; `channelState` split; pickers share one engine; sub-models own their Update/View.
- **Entry.** C3 (shell split) and the context tasks that remove services from the model (T-095, T-120, T-121).
- **Exit (hard checkpoint C6).** budgets.json shows `type-fields:internal/app.shellModel <= 15`, `type-methods <= 120`; adding an overlay touches its own file plus one registry case (reviewer check); whole-frame goldens identical except commits flagged `behavior:`; release dry run green.

### Phase 7 - Performance (T-152..T-164)

- **Goal.** Ingestion and frames independent of backlog size; caches keyed correctly; measured, not guessed.
- **Entry.** T-010 (budget tests), the shell split (C3). Each perf task records before/after with benchstat in the PR body and in `docs/tui-performance.md`.
- **Exit.** busy-one <= 12 ms/op (SLO from PERF-025), minute-boundary frame <= 2x a normal frame, quiet-many <= 3 ms/op, `TestIngestAllocsIndependentOfBacklog` passes, goldens identical.

### Phase 8 - Accessibility, UX, site and docs (T-165..T-173)

- **Goal.** Readable tokens across all 57 presets, explicit motion/colour behaviour, site accurate and accessible, docs current.
- **Exit.** `TestEveryRenderedPairIsReadable` passes; site check script and `site_drift_test.go` pass; product decisions recorded (UI-024, FEAT-004 behaviour, FEAT-026 selection semantics).

### Phase 9 - Test hygiene (T-174..T-178)

- **Goal.** No real-time sleeps, goroutine-leak checks on owners, published DTOs consolidated, test fixtures within their layer.
- **Exit (final checkpoint CF).** `go test -race -count=20 -run 'Reconnect|Close' ./internal/...` stable; archtest test-file allowlist empty; every gate in 5.1 green; release dry run green; `budgets.json` contains only data-table exceptions.

---

## 6. Task list

### 6.0 How to read a task, lanes and file conflicts

Each task has: **Phase**, **Lane**, **Effort** (S < half a day of agent work, M about a day, L split into commits listed in Steps), **Depends on**, **Findings**, **Files**, **Steps**, **Accept** (acceptance criteria), **Verify** (commands beyond the standard gates in 5.1). `race` in the header means run `go test -race` on the touched packages before merging. `behavior` means the task intentionally changes observable behaviour (CHANGELOG line, `fix:`/`feat:` commit). Everything else is behaviour-preserving (`refactor:`/`test:`/`docs:`/`ci:`).

Lanes name the owning area and the reviewer expertise a task needs. They do not decide parallelism: two tasks of one lane may run together when their files are disjoint, and two tasks of different lanes may not when they share a file. Parallelism is decided by the 7.3 waves (file-disjoint by construction) and the hot-file table below.

| Lane | Scope (files owned while a task runs) |
| --- | --- |
| LA app-core | `internal/app/{shell,model,update,run,chat_*,reveal,animation_clock,frame_clock,scroll,status_line,sidebar_view,help,focus,tabs,layout,overlay*,keyboard,mouse,paste}.go` |
| LB app-features | `internal/app/` feature files: pickers, palette, stream info, markers, theme settings, composer*, clip, roster, message_filter, mention, inspect, notification, display_toggles, status_metrics, channel_state |
| LC cli | `internal/cli/**`, `cmd/twi`, later `internal/bootstrap` |
| LD irc | `internal/twitch/irc/**` |
| LE twitch-other | `internal/twitch/{*.go,helix,eventsub,eventstream,jsonbody}`, `internal/broadcast` |
| LF history | `internal/history/**`, `internal/capture` |
| LG identity | `internal/{auth,secret,storage,runtimeauth,runtimeapp,credentials}` |
| LH render | `internal/{render,theme,animation,reveal,emoji,textsafe,termtext,display}` |
| LI ci-site-docs | `.github/**`, `site/**`, `scripts/**`, `docs/**`, `PLAN.md`, `CHANGELOG.md` |
| LJ tests | `internal/archtest`, cross-package test-only work |
| LK chat-runtime | `internal/{chatservice,livechat,producer,sendquota,automation,output,notify}` |
| LL platform | `internal/{config,doctor,debuglog,privatefs,paths}` |

Hot files: tasks that touch the same file must never run in parallel, even across lanes. Run them in 7.3 wave order (dependencies win over ID order; e.g. T-099 runs before T-097). Each row lists every task whose **Files** names the file or a glob covering it (critic re-derived the rows; a starred task is conditional as noted).

Shared append-only files: `CHANGELOG.md` (Unreleased section) is touched by many `behavior` tasks and is exempt from the disjointness rule. Add the line at the end of the relevant Unreleased subsection; on a rebase conflict keep both lines.

| Hot file | Tasks (serial, in 7.3 wave order) |
| --- | --- |
| `internal/app/shell.go` | T-005*, T-006*, T-008*, T-018, T-024, T-028, T-045, T-052, T-053, T-054, T-055 (* test-only files, but they read shell internals: do not run while a shell.go move is in flight) |
| `internal/app/shell_test.go` | T-005, T-006, T-007, T-055, T-056, T-178 |
| `internal/app/service_chat.go`, `service_irc.go` | T-008, T-038, T-037, T-039, T-080, T-093, T-099, T-094, T-095 |
| `internal/app/channel_state.go` | T-024, T-028, T-045, T-058, T-082, T-123, T-138, T-139, T-146, T-153, T-154 |
| `internal/app/command_palette.go` | T-024, T-058, T-123, T-135, T-137, T-140, T-147, T-164 |
| `internal/app/stream_info.go`, `misc.go`, `components.go` | T-025, T-028, T-057, T-059, T-077, T-142, T-140, T-157, T-165 |
| `internal/cli/cli.go` | T-013, T-019, T-022*, T-021, T-042, T-023, T-050, T-060, T-063, T-113, T-125, T-121, T-122 (* only if `openBrowser` already moved) |
| `internal/cli/login.go` | T-022, T-041, T-060, T-062, T-129, T-113, T-125, T-130, T-121, T-122, T-126, T-107 |
| `internal/cli/producer_bootstrap.go` | T-023, T-060, T-086, T-092, T-089, T-104, T-110, T-113, T-125, T-108, T-111, T-121, T-122, T-109, T-132 |
| `internal/storage/credentials.go` | T-011, T-020, T-049, T-063, T-074 |
| `internal/history/store.go` | T-011, T-014, T-015, T-016, T-017, T-070, T-071, T-103, T-100, T-102, T-177 |
| `internal/history/attachment.go` | T-080, T-097, T-098, T-102, T-177 |
| `internal/twitch/irc/client.go` | T-032, T-033, T-050, T-091, T-082, T-114, T-115, T-113, T-116 |
| `internal/twitch/irc/normalize.go` | T-030, T-031, T-051, T-067 |
| `internal/twitch/irc/producer.go` | T-011, T-035, T-031, T-034, T-082, T-113 |
| `internal/twitch/eventsub/client.go` | T-029, T-035, T-037*, T-069, T-091, T-090, T-113 (*T-037 edits client.go run loop) |
| `internal/chatservice/service.go` | T-039, T-060, T-068, T-080, T-082 |
| `internal/runtimeauth/manager.go` | T-050, T-075, T-105, T-108 |
| `internal/config/config.go` | T-011, T-021, T-065, T-082, T-075, T-121 |
| `internal/doctor/doctor.go` | T-046, T-021, T-066, T-078, T-130, T-121 |
| `internal/render/message.go` | T-009, T-064 |
| `.github/workflows/release.yml` | T-004, T-047 |
| `site/index.html` | T-073, T-169, T-170, T-171 |

Parallel waves computed from `depends_on`, phase checkpoints and this hot-file table are in section 7.3. Before starting a task, an agent still compares its **Files** list with every in-flight task and waits on any overlap.

---

### Phase 0 - Guardrails and safety nets

#### T-001 - docs: ADR 0011 context map, layering, glossary; reconcile architecture docs
- **Phase** 0 | **Lane** LI | **Effort** M | **Depends on** none
- **Findings** ARCH-001, ARCH-027, ARCH-026 (glossary part)
- **Files** `docs/adr/0011-bounded-contexts-and-layering.md` (new), `docs/glossary.md` (new), `docs/architecture.md`, `docs/code-style.md`, `docs/adr/README.md`, `PLAN.md` (§9 status column only)
- **Steps**
  1. Write ADR 0011 from sections 2 and 3 of this plan: context map (2.1), layers (3.1), allowed edges (3.3), naming decisions (3.6), the phase order (section 5), and that `internal/bootstrap` supersedes the bootstrap part of ADR 0010 while the runner stays the command adapter.
  2. Record in ADR 0011 that `history` stores `automation.Record` wrapped in `StoredRecord`; a history-owned row type is deferred until a schema change forces it.
  3. Write `docs/glossary.md` from 2.2 (one section per context).
  4. Rebuild the package table in `docs/architecture.md` with Context and Layer columns; replace the diagram at `docs/architecture.md:8-24` with the context map; fix lines 27-28, 80, 151 (151 references LiveChatClient; say it is being removed by T-048).
  5. `docs/code-style.md:13-30`: replace prose layering with a pointer to ADR 0011 and `internal/archtest`; fix line 20 (adapters in app) and line 24 (fakes).
  6. PLAN.md §9: add a Status column (ABANDONED/REPLACED/PARTIAL/DONE as in section 1.4) and link ADR 0011. Do not rewrite PLAN history.
- **Accept** ADR follows the template in `docs/adr/`; glossary has every term in 2.2; architecture.md lists every package from `go list ./...`.
- **Verify** `go list ./... | sed 's#github.com/worxbend/twi/##' | while read p; do grep -q "$p" docs/architecture.md || echo "missing $p"; done` prints nothing.

#### T-002 - test: repo-wide import-boundary test with ratchet allowlist
- **Phase** 0 | **Lane** LJ | **Effort** M | **Depends on** none (T-001 recommended)
- **Findings** ARCH-008, TEST-015
- **Files** `internal/archtest/imports_test.go` (new), `internal/archtest/doc_test.go` (package comment)
- **Steps** Implement section 3.4 exactly: rule table from 3.3, `knownViolations` seeded from today's graph with the task id that removes each, stale-entry failure, test-file rules with their own allowlist, production->`*test` rule, Flock content rule (allowlist current sites with T-074/T-075), synthetic self-check. Keep `internal/twitch/boundary_test.go` and `internal/chatservice/boundary_test.go` until their rules are equivalent, then delete them in a separate commit.
- **Accept** passes today; adding `import _ "github.com/worxbend/twi/internal/cli"` to any file in `internal/render` fails with the rule's `why`; removing an allowlisted edge fails with "stale entry".
- **Verify** `go test ./internal/archtest -run Imports -v`

#### T-003 - test: file-size and complexity budgets with ratchet
- **Phase** 0 | **Lane** LJ | **Effort** S | **Depends on** T-002 (same package)
- **Findings** TEST-016
- **Files** `internal/archtest/budget_test.go`, `internal/archtest/testdata/budgets.json`
- **Steps** Implement section 3.5: metrics via `go/ast`, budgets table, allowlist seeded with exact current values (generate once with `-args -ratchet`), fail on growth, log on shrink, `-ratchet` rewrites. Exclude `testdata/`. Annotate `theme/presets.go` as "data table".
- **Accept** passes today; adding 1 line to `internal/app/shell.go` fails; deleting 10 lines logs a lower-entry hint.
- **Verify** `go test ./internal/archtest -run Budget -v`

#### T-004 - ci: least-privilege workflows and site validation
- **Phase** 0 | **Lane** LI | **Effort** S | **Depends on** none
- **Findings** SEC-009, TEST-020
- **Files** `.github/workflows/{release,pages,ci,dependency-review,snap}.yml`, `scripts/check-workflow-permissions.py` (new), `scripts/check-site.py` (new)
- **Steps**
  1. `release.yml`: top-level `permissions: contents: read`. Split into job `artifacts` (contents: read, `persist-credentials: false`, setup-go `cache: false`, build + upload-artifact) and job `publish` (needs: artifacts, tag-only `if`, `contents: write`, sparse checkout of `scripts/release-notes.py` and `CHANGELOG.md`, download-artifact, `gh release`).
  2. `pages.yml`: top-level `contents: read`; build job `contents: read` (+ `pages: read` if configure-pages needs it, needs-check; else move configure-pages to deploy); deploy job `pages: write`, `id-token: write`; fix the comment at line 14.
  3. `persist-credentials: false` on every `actions/checkout` in ci, dependency-review, pages, snap.
  4. `snap.yml:72-73`: pass the file via `env: SNAP_FILE` and quote `"$SNAP_FILE"`.
  5. `scripts/check-workflow-permissions.py` (stdlib only): fail on top-level write permissions and on `cache: true` in release.yml. Run it in ci.yml next to `verify-action-pins.py`.
  6. `scripts/check-site.py` (stdlib only): asset paths exist, `#anchor` and `label[for]` targets exist, every `img` has `alt`. Run it in the Pages build job and in ci.yml.
- **Accept** `actionlint` clean (if installed); both scripts pass on the repo; pin checker still passes.
- **Verify** `python3 scripts/check-workflow-permissions.py && python3 scripts/check-site.py site/index.html && python3 scripts/verify-action-pins.py`

#### T-005 - test: consolidate shared app test helpers and fakes
- **Phase** 0 | **Lane** LA | **Effort** S | **Depends on** none
- **Findings** TEST-004, TEST-017
- **Files** `internal/app/testsupport_test.go` (new), `internal/app/fakes_ports_test.go` (new), `internal/app/fake_transport_test.go` (new), `shell_test.go`, `stream_info_test.go`, `channel_metrics_test.go`, `clip_test.go`, `misc_test.go`, `message_group_test.go`, `live_chat_test.go`, `activity_layout_test.go`, `composer_visual_test.go`, `visual_polish_test.go`
- **Steps**
  1. Move generic helpers (`appFakeClock`, `errNetworkUnavailable`, `lineCount`, `numberedMockMessages`, `mockIncomingMessage`, `raidSystemEventMessage`, `messagesContainText`, `lipglossWidth`, `visibleChatPage`) to `testsupport_test.go`.
  2. Move port fakes (`appFake*`, `fakeEmoteListerForApp`, `appFakeSystemNotifier`) to `fakes_ports_test.go`.
  3. Move `fakeTwitchTransport`, `blockingConnectTransport`, `fakeRestartTransportFactory` (`live_chat_test.go:907-1161`) to `fake_transport_test.go`.
  4. Add `assertViewFits(t, view, width, height)` and `assertLinesExactWidth(t, view, width)`; replace the 10 copies listed in TEST-017; delete `lipglossWidth`.
- **Accept** move-only plus helper replacement; `go test -list . ./internal/app | wc -l` unchanged.
- **Verify** `go vet ./internal/app && go test ./internal/app`

#### T-006 - test: shellHarness and test-coupling ratchet
- **Phase** 0 | **Lane** LA | **Effort** M | **Depends on** T-005
- **Findings** TEST-002
- **Files** `internal/app/harness_test.go` (new), `scripts/check-test-coupling.sh` (new), `scripts/test-coupling-baseline.txt` (new), `.github/workflows/ci.yml`
- **Steps**
  1. `shellHarness{t; m shellModel}` with `press(keys...)`, `send(msg)`, `run(cmd)` (executes returned cmds up to a bound), `view()`, `resize(w,h)` and semantic readers `composer()`, `reply()`, `messages()`, `scroll()`, `focus()`, `channel(name)`.
  2. `newMockHarness` wraps `newMockModelWithClock` (`mock_source.go:64`); `newLiveHarness` wraps the live constructor with `FakeChatClient`.
  3. Port the tests at `shell_test.go:116`, `:346`, `:2423` to the harness unchanged in assertions.
  4. `scripts/check-test-coupling.sh` (strict bash, shellcheck-clean): count `updated.(shellModel)` casts and `activeChannelState()` calls in `internal/app/*_test.go` outside `harness_test.go`; fail if above the baseline file; print hint when below. Add a CI step.
- **Accept** baseline equals today's counts (165 casts, 337 reads, re-measure); ported tests pass.
- **Verify** `bash scripts/check-test-coupling.sh && shellcheck scripts/check-test-coupling.sh`

#### T-007 - test: whole-frame TUI goldens; deterministic screenshots
- **Phase** 0 | **Lane** LA | **Effort** M | **Depends on** T-006
- **Findings** TEST-013
- **Files** `internal/app/view_golden_test.go` (new), `internal/app/testdata/views/*.txt` (new), `internal/app/screenshot_test.go`, `internal/app/screenshot_svg_test.go` (new), `docs/assets/screenshots/*`
- **Steps**
  1. `screenshot_test.go:76`: use `time.UTC`.
  2. `view_golden_test.go` with `-update` flag: compare `ansi.Strip(View().Content)` to `testdata/views/<name>.txt` for `screenshotScenes()` plus empty, narrow 48x10, channel picker, palette, inspect, reply mode, theme settings, each overlay. Mock data only.
  3. Move `ansiToSVG` and helpers (`screenshot_test.go:181-425`) to `screenshot_svg_test.go`.
  4. Regenerate the SVGs once with `TZ=UTC`; commit separately (`docs:`).
  5. Optional CI step: regenerate with `TZ=UTC` and `git diff --exit-code docs/assets/screenshots` (needs-check byte stability; skip if unstable).
- **Accept** goldens pass twice in a row and under `TZ=Asia/Tokyo`.
- **Verify** `TZ=Asia/Tokyo go test ./internal/app -run ViewGolden -count=2`

#### T-008 - test: characterization tests for code moved first
- **Phase** 0 | **Lane** LA (+LC for cli files) | **Effort** M | **Depends on** T-005, T-007
- **Findings** TEST-001
- **Files** `internal/app/shell_init_test.go`, `internal/app/live_chat_events_test.go`, `internal/app/service_chat_test.go`, `internal/app/channel_picker_test.go`, `internal/cli/producer_bootstrap_test.go`, `internal/cli/live_data_test.go`, `internal/twitch/messages_test.go`
- **Steps**
  1. `TestInitReturnsSubscriptionBatchForLiveSource` (unwrap `tea.BatchMsg`, assert msg types); `TestNextIncomingCommandDeliversFedMessage`; closed-channel case.
  2. Table test over every `chatservice.Event` kind through `ServiceChatSource.handle` (`service_chat.go:234-340`), asserting emitted messages/states and recorder calls.
  3. Channel picker view goldens for 0, 1, 4 follows.
  4. Producer bootstrap: fake factories cover transport selection, `dataErrorCode`, `isAuthDataError`.
  5. `twitch/messages_test.go` table tests for `NormalizeIRCOAuthToken` and friends.
  6. Port the LiveChatClient behaviour assertions that ServiceIRCClient must also satisfy (close during reconnect, no emit after close, join replay, drop accounting, credential redaction) to `service_irc_test.go` now, so T-048 can delete safely. Mark gaps `needs-check` in the test name comment.
- **Accept** every function named in TEST-001 has coverage > 0.
- **Verify** `go test -coverprofile=/tmp/c.out ./internal/app ./internal/cli ./internal/twitch && go tool cover -func=/tmp/c.out | grep -E 'Init|next.*Command|handle|producer_bootstrap|channel_picker'`

#### T-009 - test: render/theme/animation goldens, micro-benchmarks, contrast matrix
- **Phase** 0 | **Lane** LH | **Effort** S | **Depends on** none
- **Findings** UI-029
- **Files** `internal/render/golden_test.go`, `internal/render/testdata/rows.golden`, `internal/render/bench_test.go`, `internal/theme/bench_test.go`, `internal/theme/contrast_test.go`, `internal/animation/bench_test.go`, `docs/tui-performance.md`
- **Steps**
  1. Golden (`-update`): layouts inline/grouped/compact x widths 8/24/40/80 x messages plain, action, notice, system, deleted, reply, first-message, IRC emote range, EventSub fragments, emoji, CJK, mention in email; fixed Now, `time.Local = time.UTC` in the test.
  2. Benchmarks with `ReportAllocs`: `BenchmarkRows{ASCII,CJK,Emoji,Grouped}`, `BenchmarkFor`, `BenchmarkIdentityColor`, `BenchmarkSequenceFrame` (500 chars), `BenchmarkQueueFrames32`.
  3. `TestTokenPairsReadable` matrix over all presets; start with the pairs that pass today, with a `knownLow` list naming UI-011..014 (T-165 empties it).
  4. Document the bench command in `docs/tui-performance.md`.
- **Accept** golden stable; benchmarks run.
- **Verify** `go test ./internal/render ./internal/theme ./internal/animation && go test -run '^$' -bench . -benchtime=100x ./internal/render ./internal/theme ./internal/animation`

#### T-010 - test: perf budget tests, warm benchmarks, CI perf evidence
- **Phase** 0 | **Lane** LJ | **Effort** M | **Depends on** none
- **Findings** PERF-025
- **Files** `internal/app/perf_budget_test.go`, `internal/app/render_bench_test.go`, `internal/app/workload_bench_test.go`, `internal/history/ingest_scaling_test.go`, `internal/history/query_plan_test.go`, `internal/history/moderation_perf_test.go`, `internal/history/benchmark_test.go`, `.github/workflows/ci.yml`, `docs/tui-performance.md`, `docs/history-performance.md`
- **Steps**
  1. Warm up with one `View()`/`maxScrollOffset()` before each benchmark loop (`render_bench_test.go:47-73`, `workload_bench_test.go:64-120`).
  2. Add the budget tests as `t.Skip("enabled by T-nnn")` stubs with the final assertion written: `TestIngestAllocsIndependentOfBacklog` (T-154), `TestMinuteBoundaryDoesNotRerenderOldMessages` (T-153), `TestAnimationOffRendersOnce` (T-156), `TestViewAllocBudget` (T-158), `TestReplyIngestDoesNotScaleWithStoreSize` (T-015), `TestMessageIDLookupsUseIdentityIndex` (T-014), `TestModerationCostIsIndexed`, `TestModerationIsIdempotentOnWrites` (T-015/T-017), `TestAttachmentSurvivesBurst` (T-098). Wall-clock tests skip under `-short`; plan assertions always run.
  3. `BenchmarkAppendBatch100`, `BenchmarkAppendBatch100Replies` at 20k rows, `BenchmarkModerationOnLargeChannel` (DATA-034).
  4. Non-blocking CI job `perf-evidence`: `go test -run '^$' -bench 'BenchmarkTUIWorkload|BenchmarkAppendBatch100' -benchtime=1s -count=5`, upload as artifact; SHA-pinned actions, `contents: read`.
  5. Write the SLOs (PERF-025 step 5) into both perf docs.
- **Accept** benchmarks run warm; stubs compile and skip with the enabling task id.
- **Verify** `go test ./internal/app ./internal/history -run 'Budget|Scaling|Plan|Moderation|Burst' -v | grep -c SKIP`

#### T-011 - test: isolate tests from $HOME; introduce internal/paths
- **Phase** 0 | **Lane** LD + LL | **Effort** S | **Depends on** none
- **Findings** TEST-029, DATA-024
- **Files** `internal/twitch/irc/producer_test.go`, `internal/paths/paths.go` (new), `internal/paths/paths_test.go`, `internal/sendquota/{leases,connection,quota}.go`, `internal/history/store.go` (path function only), `internal/config/config.go` (path functions only), `internal/storage/credentials.go` (`DefaultCredentialFilePath` only), `internal/storage/accounts.go`, `.github/workflows/ci.yml`
- **Steps**
  1. `producer_test.go:78`: pass stub `ReserveAuth`, `ReserveJoin`, `Lease` as line 41 does.
  2. `internal/paths`: `Env` (LookupEnv func + UserHomeDir func), `ConfigFile`, `CacheDir`, `StateDir`, `HistoryDB`, `CredentialFile`, `AccountsDir`; table test over `XDG_*` and HOME fallbacks per OS.
  3. Replace the 5 copied XDG state resolutions (sendquota leases/connection/quota x2, history store) and the config/storage path functions by delegating to `paths` (keep old function names as one-line delegates in this task).
  4. ci.yml: `XDG_STATE_HOME: /tmp/twi-state` in env and the mkdir step (line 47).
- **Accept** `HOME=$(mktemp -d)` full test run leaves no `twi` directory; path outputs unchanged (tests assert today's paths).
- **Verify** `t=$(mktemp -d); HOME=$t XDG_STATE_HOME= go test ./internal/...; find $t -path '*twi*' | (! grep .)`

#### T-012 - test: published JSON schema contract tests
- **Phase** 0 | **Lane** LK | **Effort** S | **Depends on** none
- **Findings** TEST-014
- **Files** `internal/automation/contract_test.go`, `internal/history/contract_test.go`, `internal/cli/data_contract_test.go`, `docs/schemas/fixtures.jsonl`
- **Steps**
  1. Decode `docs/schemas/fixtures.jsonl` strictly (`DisallowUnknownFields`), re-marshal, compare key sets; compare `Record`/`SendResult` json tags to `event-v1.schema.json`/`send-result-v1.schema.json` properties both ways via `reflect`.
  2. Same for history `Status`/`PruneResult` and cli `producerInput` vs `producer-input-v1.schema.json`.
  3. Add fixture lines for `diagnostic`, `history_status`, `history_prune`.
- **Accept** tests pass; removing a json tag fails them.
- **Verify** `go test ./internal/automation ./internal/history ./internal/cli -run Contract`

#### T-013 - test: CLI test scaffolding
- **Phase** 0 | **Lane** LC | **Effort** S | **Depends on** none
- **Findings** TEST-009
- **Files** `internal/cli/cli_testsupport_test.go` (new), `internal/cli/cli_test.go`
- **Steps** Add `cliResult` + `runCLI(t, r, args...)`; `loginFixture` + `installFakeLogin(t, r, opts...)`; delete `resetLoginTestHooks` and every `old*`/restore block (`cli_test.go:549-634, 1140-1160, 2364-2379, 2500-2520`); replace `saveFailCredentialStore` with `MemoryCredentialStore.SetErrors`.
- **Accept** same test count; no package-level hook restoration remains in tests.
- **Verify** `go test ./internal/cli -count=2`

### Checkpoint C0 (hard)
- [ ] archtest imports + budgets pass; deliberate violation fails
- [ ] view goldens exist and pass under two time zones
- [ ] TEST-001 functions covered
- [ ] tests leave `$HOME` untouched
- [ ] full gates incl. race, staticcheck, govulncheck


### Phase 1 - Correctness, security and data-loss fixes

#### T-014 - perf(history): message_id lookups use the partial identity index
- **Phase** 1 | **Lane** LF | **Effort** S | **Depends on** T-010
- **Findings** PERF-031
- **Files** `internal/history/store.go`, `internal/history/query_plan_test.go`
- **Steps**
  1. Enable `TestMessageIDLookupsUseIdentityIndex`: EXPLAIN QUERY PLAN of each changed statement contains `event_message_identity`.
  2. `store.go:404`: events half becomes `... AND message_id=? AND message_id<>'' AND deleted=1`.
  3. `store.go:410`: `NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=? AND message_id<>'')`.
  4. When `r.Reply.ParentID == ""`, keep the old statements verbatim in a Go branch; pin with `TestReplyWithEmptyParentKeepsLegacyRedaction`. If unreachable from `output.FromEvent`, delete the branch and document why in the commit.
  5. `store.go:478`: `predicate += " AND message_id=? AND message_id<>''"` (empty target already rejected at :475).
  6. Do not touch `redaction_migration.go` one-time SQL.
- **Accept** plan test passes; all history tests unchanged.
- **Verify** `go test -race ./internal/history`

#### T-015 - perf(history): per-batch reply facts and idempotent moderation writes
- **Phase** 1 | **Lane** LF | **Effort** M | **Depends on** T-014
- **Findings** PERF-001 (steps 1, 2, 4), PERF-002 (step 2)
- **Files** `internal/history/store.go`, `internal/history/ingest_scaling_test.go`, `internal/history/moderation_perf_test.go`
- **Steps**
  1. Enable `TestReplyIngestDoesNotScaleWithStoreSize` (5k vs 50k rows, one 100-reply batch; ratio < 3 and < 250 ms at 50k; skip under `-short`) and `TestModerationIsIdempotentOnWrites` (repeated ban changes 0 rows and leaves FTS rows unchanged).
  2. Cache the `store.go:416` result per channel inside one `AppendBatch` (`batchFacts` map passed to `appendRecord`); invalidate the channel entry in `moderate()`.
  3. Add `AND deleted=0` to the UPDATE at `:505`; add `AND json_extract(payload,'$.reply.text')<>''` to the UPDATE at `:509`.
  4. Test helper asserting EXPLAIN plans of these statements do not contain `event_channel_received` (full-channel scan).
- **Accept** both tests pass; `TestSlowConsumerWorkload` passes; reply row added to `docs/history-performance.md`.
- **Verify** `go test -race ./internal/history && go test ./internal/history -run 'Scaling|Idempotent|SlowConsumer' -v`

#### T-016 - refactor(history): one ordered migration list with named schema versions
- **Phase** 1 | **Lane** LF | **Effort** M | **Depends on** T-015 (same file)
- **Findings** DATA-003
- **Files** `internal/history/migrate.go` (new), `internal/history/store.go`, `internal/history/search.go`, `internal/history/redaction_migration.go`, `internal/history/query.go`, `internal/history/migrate_test.go` (new), `internal/history/testdata/schema_v{1..6}.sql` (new)
- **Steps**
  1. Pin `TestMigrationsFromEveryVersion`: fixtures at user_version 1-6 built from the verbatim historical DDL (recover with `git log -p -- internal/history/store.go`); assert user_version 7, sequences and uuid unchanged, `sqlite_master` equal to a fresh store.
  2. `migrate.go`: `schemaCurrent = 7`, `schemaMinReadable = 6`, `schemaRedactionPersisted = 7`; `type migration struct{to int; apply func(ctx, *sql.Tx) error}`; ordered list.
  3. Each step: BeginTx, apply, `PRAGMA user_version = N`, Commit. Strip embedded BEGIN/COMMIT strings. `ensureSearch`/`ensureRedaction` become tx functions.
  4. `initialize` creates v1 and calls `migrate(1)` (or keeps a fast path with a test proving equality to the upgraded schema).
  5. Bind the uuid as a parameter; name `defaultRetentionAge`, `defaultMaxBytes`; replace every 5/6/7 literal.
- **Accept** migration test green; existing stores open unchanged.
- **Verify** `go test -race ./internal/history -run 'Migrat|ProcessKill|Interrupted'`

#### T-017 - feat(history): schema 8 indexed author/reply columns; targeted moderation (behavior: on-disk schema)
- **Phase** 1 | **Lane** LF | **Effort** M | **Depends on** T-016
- **Findings** PERF-001 (step 3), PERF-002 (steps 3-6), DATA-034
- **Files** `internal/history/migrate.go`, `internal/history/store.go`, `internal/history/moderation_perf_test.go`, `docs/history-performance.md`, `CHANGELOG.md`
- **Steps**
  1. Enable `TestModerationCostIsIndexed` (ban < 50 ms at 50k rows, skip under `-short`) and `BenchmarkModerationOnLargeChannel` (200k messages, 100 bans, 100 deletes; record p99).
  2. Migration v8: columns `author_id`, `author_login`, `reply_parent_id TEXT NOT NULL DEFAULT ''`, populated in the INSERT at `store.go:441` and backfilled in the migration; partial indexes `(channel,author_id) WHERE author_id<>''`, `(channel,author_login) WHERE author_login<>''`, `(channel,reply_parent_id) WHERE reply_parent_id<>''`; `CREATE INDEX event_deleted_notice ON events(channel,event_at) WHERE kind='user_notice' AND deleted=1`. Bump the version guard (`store.go:153`) via `schemaCurrent = 8`.
  3. Predicates at `:484`/`:490` use the new columns (`author_id=? AND author_id<>''`).
  4. Replace the blanket `:509` UPDATE with targeted statements (by `TargetMessageID` for deletes; by `reply_parent_id IN (message ids of the moderated user)` for user moderation; blank `$.reply.text` inside the `:505` json_set when reply is an object, keep null replies null).
  5. Optional reply UPDATE narrowing per DATA-034 step 2 if the benchmark still shows a scan.
  6. Extend `TestMigrationsFromEveryVersion` to v8. CHANGELOG: "history store schema 8 (automatic, one-way)".
- **Accept** perf tests pass; redaction tests (`store_test.go`, `redaction_migration_test.go`) unchanged; a v7 store upgrades and an old binary refuses v8 with today's error text.
- **Verify** `go test -race ./internal/history && go test ./internal/history -run Moderation -bench Moderation -benchtime=1x`

#### T-018 - perf(app): skip backlog rebuild in clampScroll at bottom; one row delta per reveal batch
- **Phase** 1 | **Lane** LA | **Effort** S | **Depends on** T-007, T-010
- **Findings** PERF-003 (steps 1-2), SHELL-014 (steps 1, 3)
- **Files** `internal/app/shell.go`, `internal/app/workload_bench_test.go`
- **Steps**
  1. In `clampScroll` (`shell.go:2066`): after reading `active`, `if active.scrollOffset <= 0 { active.scrollOffset = 0; return }`.
  2. `completeReveals` (`shell.go:2404`): compute `beforeRows` once before the loop and `afterRows` once after.
  3. Add `BenchmarkIngestScrolled` to `workload_bench_test.go`.
- **Accept** goldens and Scroll tests identical; busy-one allocs/op drop (benchstat, record in PR).
- **Verify** `go test ./internal/app -run 'Scroll|Golden' && GOMAXPROCS=2 go test -run '^$' -bench BenchmarkTUIWorkload -benchmem -count 5 ./internal/app`

#### T-019 - fix(security): register rotated tokens with the debug logger
- **Phase** 1 | **Lane** LL | **Effort** S | **Depends on** none
- **Findings** SEC-005
- **Files** `internal/debuglog/secrets.go` (new), `internal/debuglog/debuglog.go`, `internal/cli/credential_holder.go`, `internal/cli/cli.go` (`liveIRCConfig` wiring) or `internal/cli/runtime_auth.go`, tests
- **Steps**
  1. Failing test: open logger, `holder.applyRefresh(new token)`, log an error containing the bare token; assert absent.
  2. `debuglog.SecretSet{mu; secrets; redactor}` with `Add(...secret)` and `Redact(s)`; the Logger holds a shared `*SecretSet`; `WithSecrets` calls `Add`.
  3. `credentialHolder` gets `onRotate func(...auth.Secret)`, wired to the logger where the holder is built; `applyRefresh` calls it.
  4. Add an OAuth header pattern limited to `Authorization:\s*OAuth\s+\S+` context so prose like "OAuth token invalid" (`runtimeauth/manager.go:97`) is not redacted; test both.
- **Accept** test passes; existing debuglog tests unchanged. `race`.
- **Verify** `go test -race ./internal/debuglog ./internal/cli -run 'Debug|Refresh|Secret'`

#### T-020 - fix(security): delete/replace a too-open credential file; remediation messages (behavior)
- **Phase** 1 | **Lane** LG | **Effort** S | **Depends on** none
- **Findings** SEC-006, SEC-025 (step 1)
- **Files** `internal/storage/credentials.go`, `internal/storage/credentials_test.go`, `CHANGELOG.md`
- **Steps**
  1. Failing tests: a 0644 file in a 0700 dir is removed by `DeleteCredentials` and replaced by `SaveCredentials` (0600 after); a 0400 file loads.
  2. `DeleteCredentials` (`:386-413`): keep not-symlink/regular checks, drop the mode check.
  3. `validateCredentialReplacementTarget` (`:695`): allow replacing a too-open regular file.
  4. `ValidateCredential*Mode` (`:186-206`): `perm &^ Credential*Mode != 0` instead of `!=`; keep the special-bit check.
  5. One helper for errors: `"%w: %s has mode %s; run: chmod 600 %s"` (dirs: `chmod 700`), paths sanitised with the existing redaction.
- **Accept** new tests pass; symlink tests unchanged.
- **Verify** `go test -race ./internal/storage ./internal/cli`

#### T-021 - fix(security): warn when config.toml holding secrets is group/other readable (behavior)
- **Phase** 1 | **Lane** LL | **Effort** S | **Depends on** none
- **Findings** SEC-004
- **Files** `internal/config/config.go`, `internal/config/config_test.go`, `internal/doctor/doctor.go` (configPathCheck), `internal/cli/cli.go` (two stderr prints), `CHANGELOG.md`
- **Steps**
  1. Failing test: 0644 file with `twitch_client_secret` yields a warning naming the path; 0600 yields none.
  2. `Config.Warnings []string`. In `applyFile`, `file.Stat()`; if a secret key was applied and `perm&0o077 != 0`, append `config file <path> holds credentials but is readable by group/other; run: chmod 600 <path>` (path through `RedactDisplayValue`). Warn, never fail.
  3. `doctor.configPathCheck` returns `StatusWarn` with the message. Print once to stderr in `runLiveChatSessionContext` and `runLoginContext`.
  4. T-075 later swaps the perm check for `privatefs.GroupOrOtherReadable`.
- **Accept** tests pass; no warning for files without secrets.
- **Verify** `go test ./internal/config ./internal/doctor ./internal/cli -run 'Config|Doctor'`

#### T-022 - fix: login browser survives `twi login` returning (behavior)
- **Phase** 1 | **Lane** LC | **Effort** S | **Depends on** none
- **Findings** CLI-034, SEC-028
- **Files** `internal/cli/login_browser.go` (new, from `login.go:538-593`), `internal/cli/login_browser_unix.go` (new), `internal/cli/login_browser_other.go` (new), `internal/cli/login.go`, `internal/cli/dependencies.go`, `internal/cli/login_browser_unix_test.go`
- **Steps**
  1. Failing unix test (`//go:build unix`): `BROWSER` points to a temp script that sleeps and writes its PID; call `r.openBrowser` with a short grace period; cancel ctx; assert `syscall.Kill(pid, 0) == nil`; clean up the process.
  2. Move `openBrowser` to `login_browser.go`. Use `exec.Command` (no ctx). `login_browser_unix.go` sets `SysProcAttr{Setsid: true}`; `_other.go` no-op.
  3. ctx only bounds the grace-period select; after the grace period call `cmd.Process.Release()` instead of a Wait goroutine.
  4. Reattach the dangling comment to the `browserExitGracePeriod` field (`dependencies.go:42`).
- **Accept** test passes; existing OpenBrowser tests pass.
- **Verify** `go test -race ./internal/cli -run 'OpenBrowser|Login'`

#### T-023 - fix: `chat --allow-send` resolves stored credentials once (behavior)
- **Phase** 1 | **Lane** LC | **Effort** S | **Depends on** T-013
- **Findings** CLI-005
- **Files** `internal/cli/cli.go`, `internal/cli/producer_bootstrap.go`, `internal/cli/cli_test.go` (or `credential_status_test.go` after T-061)
- **Steps**
  1. Failing test: fake `newCredentialStore` with a record; call `r.applyStoredCredentials` twice on the same cfg; assert second `AccessTokenShadowed == false`.
  2. `newAcknowledgedSender(ctx, cfg, status credentialLoadStatus)`: live chat passes its first status; `runHistoryChat`/`runServiceChat` resolve once and pass the status.
  3. Test that the sender's runtimeauth config has `Reload`/`Persist` set.
- **Accept** both tests pass.
- **Verify** `go test -race ./internal/cli`

#### T-024 - fix(app): late async results do not resurrect closed channels (behavior)
- **Phase** 1 | **Lane** LB | **Effort** S | **Depends on** T-008
- **Findings** FEAT-029
- **Files** `internal/app/channel_state.go`, `internal/app/status_metrics.go`, `internal/app/command_palette.go` (`completeReconnect`), `internal/app/shell.go` (ensure callers only), `internal/app/channel_open_test.go`
- **Steps**
  1. Failing tests: `TestStreamStatusResultAfterCloseDoesNotResurrectChannel`, `TestReconnectCompletionAfterCloseDoesNotResurrectChannel` (nil and `ErrReconnectUnavailable`).
  2. `(s *channelStateSet) lookup(channel) (*channelState, bool)`.
  3. `applyStreamStatusResults`: lookup, continue when missing.
  4. `completeReconnect`: clear `reconnectInFlight`, log, return early on miss.
  5. Split `applyConnectionState` into the broadcast branch and lookup-based `applyConnectionStateTo`.
  6. Audit other async `ensure` callers (`composer_send.go:177,233`; `shell.go:2204,2243,2299,2426`): only transport message/membership arrival may create a channel. Document each kept `ensure` with a one-line reason.
- **Accept** tests pass; goldens unchanged.
- **Verify** `go test ./internal/app -run 'ChannelOpen|Reconnect|StreamStatus'`

#### T-025 - fix(app): form rows coloured by kind, not substring (behavior)
- **Phase** 1 | **Lane** LB | **Effort** M | **Depends on** T-007
- **Findings** FEAT-006
- **Files** `internal/app/components.go`, `internal/app/stream_info.go`, `internal/app/misc.go`, `internal/app/components_test.go`
- **Steps**
  1. Failing test: title `run failed`, not selected; the styled Title row equals `renderRuns` with `tokens.Text`.
  2. `formLineKind` (header, field, selected, error, success, quiet) and `formLine{text, kind}`.
  3. `streamInfoLines`/`streamInfoFieldLines` and the marker lines return `[]formLine`; every wrapped error line is `formError`.
  4. `styleFormLines` switches on kind only; delete `isQuietFormLine` and substring cases.
- **Accept** test passes; goldens for stream info/markers identical except the bug case.
- **Verify** `go test ./internal/app -run 'StreamInfo|Misc|Form|Screenshot|Polish|ViewGolden'`

#### T-026 - fix(app): status bar hides OFFLINE when status unknown; own metrics only on own channel (behavior)
- **Phase** 1 | **Lane** LB | **Effort** S | **Depends on** T-007
- **Findings** FEAT-015
- **Files** `internal/app/status_metrics.go`, `internal/app/status_bar_metrics.go` (new), `internal/app/channel_metrics.go`, `docs/architecture.md`, tests
- **Steps**
  1. Failing tests: `liveStatusKnown=false` gives no `OFFLINE`; active channel != Username gives no bare `followers=`.
  2. `switch { case !active.liveStatusKnown: omit; case active.live: ...; default: OFFLINE }`.
  3. Show follower/sub counts only when the active channel is the user's own; document in `docs/architecture.md`.
  4. Move `statusMetricParts`, `formatElapsed`, `statusPulse`, `liveElapsed`, `pulseLabel` to `status_bar_metrics.go`.
- **Accept** tests pass; goldens updated only for these states (flagged `behavior` in commit).
- **Verify** `go test ./internal/app -run 'Status|ViewGolden'`

#### T-027 - fix(app): mention completion inserts the login (behavior)
- **Phase** 1 | **Lane** LB | **Effort** S | **Depends on** none
- **Findings** FEAT-023
- **Files** `internal/app/mention_autocomplete.go`, `internal/app/roster.go`, `internal/app/mention_autocomplete_test.go`
- **Steps** Failing test: draft `hi @ta` plus accept gives `hi @tanaka ` for display name `田中`. Add `chatterEntry.mentionName()` (DisplayName if `strings.EqualFold` with Login, else Login); use it in accept. Optionally show `DisplayName (login)` in the strip.
- **Accept** test passes.
- **Verify** `go test ./internal/app -run Mention`

#### T-028 - fix(app): one grapheme-aware line editor for all inputs; enforce draft caps (behavior)
- **Phase** 1 | **Lane** LB (touches shell.go composer funcs) | **Effort** M | **Depends on** T-007, T-018
- **Findings** FEAT-012, SHELL-019, FEAT-030
- **Files** `internal/app/line_editor.go` (new), `internal/app/line_editor_test.go`, `internal/app/shell.go` (composer funcs 2663-2719), `internal/app/keyboard.go`, `internal/app/misc.go`, `internal/app/stream_info.go`, `internal/app/filter_list.go`, `internal/app/paste.go`, `internal/app/emote_picker.go`, `internal/app/mention_autocomplete.go`, `internal/app/channel_state.go`
- **Steps**
  1. Pin current behaviour per widget (commit 1, `test:`).
  2. `line_editor.go`: `lineEditor{text string; maxRunes int}` with `Insert` (sanitize via merged `sanitizeTypedText` from `paste.go:14-22` and `shell.go:2670-2678`; cap at a cluster boundary using `truncateRunesAtClusterBoundary` moved here), `Backspace` (last grapheme via `uniseg`), `Clear`, `String`; `deleteLastGrapheme(s)`.
  3. Failing table test `TestDeleteLastGrapheme`: `a👍🏽`->`a`, `x🇺🇦`->`x`, ZWJ family->``, `é` (combining)->``, ``->``; space at 500 runes is capped.
  4. Behaviour commit: composer, markers buffer (cap 140, needs-check against Twitch limit), stream-info buffer (needs-check cap), `filterList.query` all use `lineEditor`; delete `deleteComposerRune` and the space special cases; fix the `filter_list.go` comment.
  5. `channelState.appendDraft(text) (capped bool)` and `setDraft(text)` through the editor; replace the four bypassing writers (`emote_picker.go:70`, `mention_autocomplete.go:152`, `keyboard.go:313`, `channel_state.go:488-501`). Failing test: 498-rune draft + 5-rune emote stays <= 500 with cap feedback.
- **Accept** all tests pass; `grep -n 'composerText =' internal/app/*.go | grep -v _test` shows only `composer_draft`/`channel_state` setters.
- **Verify** `go test ./internal/app -run 'FilterList|StreamInfo|Misc|Composer|Emote|Mention|LineEditor'`

#### T-029 - fix(security): EventSub display-safe at ingest; textsafe C1/ALM; ADR 0012 (behavior)
- **Phase** 1 | **Lane** LE (+LH for textsafe) | **Effort** M | **Depends on** none
- **Findings** NET-001, SEC-014, SEC-013
- **Files** `internal/twitch/eventsub/sanitize.go` (new), `normalize.go`, `control.go`, `moderation_data.go`, `normalize_escape_test.go` (new), `internal/twitch/adaptertest/display_safe.go` (new), `internal/twitch/irc/*escape*_test.go`, `internal/textsafe/textsafe.go`, `internal/textsafe/textsafe_test.go`, `docs/adr/0012-terminal-text-sanitisation.md` (new)
- **Steps**
  1. ADR 0012: normalized `twitch.Event` text is display-safe (ingest rule); render strip stays as defence in depth.
  2. textsafe: failing tests `Display("a\x9b2Jb")` contains no 0x9b and is valid UTF-8; `Display("؜") == ""`; ASCII fast path 0 allocs. Iterate with `utf8.DecodeRuneInString`; `(RuneError, 1)` is unsafe and dropped; add U+061C; document the U+2028/2029 decision. Update the package doc (`textsafe.go:12-15`).
  3. `adaptertest.AssertDisplaySafe(t, ev)`: reflect walk asserting `textsafe.NeedsSanitizing` is false for every string field.
  4. Failing `eventsub/normalize_escape_test.go` with `\x1b[2J` and U+202E in every display field.
  5. `eventsub/sanitize.go`: `sanitizeChatMessage`, `sanitizeUserNotice`, `sanitizeModeration`, `sanitizeBadges` covering DisplayName, AuthorLogin, Text, SystemText, Reply.*, Fragments[].Text, Badges[].Info, Reason, Target*/Moderator*, Parameters/Params values. Call at `normalize.go:87`, `control.go:76`, `moderation_data.go:133`.
  6. Use `AssertDisplaySafe` in the irc escape test too (parity).
- **Accept** escape tests pass for both adapters; render tests unchanged.
- **Verify** `go test ./internal/textsafe ./internal/twitch/... -run 'Escape|Display|Sanitize'`

#### T-030 - fix(irc): emote ranges cut from raw text, then sanitized per fragment (behavior)
- **Phase** 1 | **Lane** LD | **Effort** S | **Depends on** none
- **Findings** NET-002
- **Files** `internal/twitch/irc/normalize.go`, `internal/twitch/irc/irc_test.go`
- **Steps** Failing `TestEmoteRangesSurviveStrippedControls` (Message `"‎Kappa hi"`, emote `{1,5}` -> `[emote Kappa][text " hi"]`, Text `"Kappa hi"`), plus UserNotice. Cut fragments from raw `message.Message` in both normalizers (`:283-311`, `:106-130`); apply `textsafe.Display` to each fragment Text incl. fallback at `:444`; keep `Text: textsafe.Display(message.Message)`; fix the comment (indices are code-point offsets into raw text).
- **Accept** tests pass.
- **Verify** `go test ./internal/twitch/irc -run 'Emote|Normalize'`

#### T-031 - refactor(irc): wire.go owns IRC dial, registration, auth notices, reply-id validation
- **Phase** 1 | **Lane** LD | **Effort** S | **Depends on** T-030 (normalize.go), T-011 (producer_test.go)
- **Findings** NET-014
- **Files** `internal/twitch/irc/wire.go` (new), `managed_session.go`, `producer.go`, `normalize.go`, `producer_test.go`
- **Steps**
  1. Failing test: server sends `NOTICE * :Login unsuccessful` and keeps the socket open; producer returns `ErrAuthFailed` quickly.
  2. `wire.go`: `twitchIRCAddr`, `dialTimeout`, `writeTimeout`, `maxLineBytes`, `dialTwitchIRC(ctx)`, `registrationLines(caps, token, nick)`, `validateReplyParentID` (UTF-8, <= 512 bytes, none of space `;` `\` tab CR LF, no `unicode.IsControl`), `newLineScanner(r)`, `authNoticeTexts`/`isAuthNoticeText` (moved from `normalize.go:82-104`).
  3. `producer.go:256` parses the NOTICE trailing parameter and calls `isAuthNoticeText`.
  4. Replace both dialers, both registration loops, three reply checks.
- **Accept** test passes; managed_session and producer tests unchanged.
- **Verify** `go test -race ./internal/twitch/irc`

#### T-032 - fix(irc): Send rejects invalid lines without killing the session; nil means queued (behavior)
- **Phase** 1 | **Lane** LD | **Effort** M | **Depends on** T-031
- **Findings** NET-003
- **Files** `internal/twitch/irc/client.go`, `managed_session.go`, `irc_client_test.go`, `managed_session_test.go`, `internal/twitch/errors.go`
- **Steps**
  1. Failing `TestSendRejectsInvalidReplyIDWithoutClosingSession` (reply id `"a b"` -> error; session stays up).
  2. Call `validateReplyParentID` before the limiter in `Send`.
  3. `chatSession.Say/Reply` return `error`; `managedSession.offer(queue, line) error` returns `errOutboundQueueFull` without `s.fail`; keep fail-fast for control and join queues.
  4. `Client.Send` wraps queue-full as new `twitch.ErrSendQueueFull` (or `ErrRateLimited`; pick `ErrSendQueueFull` and document).
  5. Doc on `Send`: nil means queued on a registered session.
- **Accept** test passes. `race`.
- **Verify** `go test -race ./internal/twitch/irc`

#### T-033 - fix(irc): duplicate guard commits only after the cross-process permit (behavior)
- **Phase** 1 | **Lane** LD | **Effort** S | **Depends on** T-032
- **Findings** NET-004
- **Files** `internal/twitch/irc/duplicate_guard.go` (rename of `rate_limit.go`), `client.go`, `rate_limit_test.go` -> `duplicate_guard_test.go`, `roles_test.go`
- **Steps** Failing test: `ReservePermit` returns `ErrLimited` once then nil; first `Send("hi")` -> `ErrRateLimited`, second -> nil. Replace `sendLimiter` with `duplicateGuard{mu; now; last}` (`check(key,text) error`, `commit(key,text)`); delete `sent`, `limit`, `chatSendLimit`, `chatSendWindow`, the privileged branch and `allow` (`rate_limit.go:46-48`). Send order: check -> reserveSend -> Say/Reply -> commit on success. Port tests.
- **Accept** test passes; sendquota stays the single 20/100 owner.
- **Verify** `go test -race ./internal/twitch/irc ./internal/sendquota`

#### T-034 - fix(irc): producer drops failed rooms and fails fast on channel NOTICE (behavior)
- **Phase** 1 | **Lane** LD | **Effort** S | **Depends on** T-031
- **Findings** NET-013
- **Files** `internal/twitch/irc/producer.go`, `producer_test.go`
- **Steps** Failing tests: first JOIN write fails, second Send re-JOINs and succeeds; tagged NOTICE for `#alpha` yields a typed error immediately. Write JOIN first, then commit; on error close the lease. Reader records tagged NOTICE errors for pending rooms (`roomErr` map) and closes `ready`. `const roomReadyTimeout = 10 * time.Second`. Extract `ensureRoom(ctx, s, channel) error` (Send about 40 lines). Delete the `:137` check.
- **Accept** tests pass. `race`.
- **Verify** `go test -race ./internal/twitch/irc -run Producer`

#### T-035 - fix: transport errors keep their cause chain (redacted text, wrapped cause)
- **Phase** 1 | **Lane** LE | **Effort** S | **Depends on** none
- **Findings** NET-009
- **Files** `internal/twitch/helix/credentials.go`, `internal/twitch/eventsub/client.go` (error sites only), `internal/twitch/irc/producer.go` (:221, :231), `internal/twitch/helix/app_auth.go`, tests
- **Steps** Failing test: RoundTripper returns `fmt.Errorf("dial %s: %w", token, errSentinel)`; `errors.Is(err, errSentinel)` from `UsersClient.GetUsers` and token absent from `err.Error()`. Change `credentials.go:30` to `twitch.NewSafeError(action+": "+redactCredentials(...), err)` keeping ctx passthrough; confirm `NewSafeError.Error()` omits the cause text (`errors.go:45-58`). Wrap the eventsub, producer and app_auth sites the same way. Source-grep guard test against `errors.New(action` in `credentials.go`.
- **Accept** tests pass; no token in any error string test.
- **Verify** `go test ./internal/twitch/...`
- **Note** coordinate with T-034 on `producer.go` (serial).

#### T-036 - fix(helix): rate-limit waits respect the caller deadline and keep the HTTP cause (behavior)
- **Phase** 1 | **Lane** LE | **Effort** S | **Depends on** T-035
- **Findings** NET-020
- **Files** `internal/twitch/helix/transport.go`, `http_error.go`, `send_chat.go`, tests
- **Steps** Failing test: 429 with `Ratelimit-Reset` now+30s and a 1s ctx returns `*HTTPError` status 429 in < 200 ms. `RetryPolicy.next(ctx, failure, attempt, retryable) (time.Duration, bool)` refuses when now+delay > `ctx.Deadline()`; use in `getJSON` and `SendChatClient.Send`; on wait failure return `errors.Join(failure, err)`.
- **Accept** test passes.
- **Verify** `go test ./internal/twitch/helix`

#### T-037 - fix(eventsub): one malformed notification does not kill the session (behavior)
- **Phase** 1 | **Lane** LE | **Effort** S | **Depends on** T-029 (same package)
- **Findings** NET-029
- **Files** `internal/twitch/eventsub/client.go` (run loop error path), `normalize.go`, `control.go`, `moderation_data.go`, `client_test.go`
- **Steps** Failing test: notification with wrong-typed `chatter_user_name`, then a valid message; second arrives and a non-terminal event is emitted. Wrap normalize errors as `errMalformedNotification`; `run` emits a non-terminal Notice (ID `eventsub_malformed`), counts it, continues; revocation and handover failures stay fatal. Truncate moderation params to 2048 bytes and lists to 64 items instead of failing.
- **Accept** test passes. `race`.
- **Verify** `go test -race ./internal/twitch/eventsub`

#### T-038 - fix(app): moderation delivery cannot stall durable capture (behavior)
- **Phase** 1 | **Lane** LK (file in app until T-095) | **Effort** S | **Depends on** T-008
- **Findings** SHELL-007
- **Files** `internal/app/service_chat.go`, `internal/app/service_chat_test.go`, `docs/architecture.md`
- **Steps** Document the policy (bounded wait). Add `moderationDeliveryTimeout = 250 * time.Millisecond`; timeouts count into dropped. Add generic `offer[T](ch, v) bool` for users, memberships, messages. Test: moderations never read; 129 moderation events + 1 message; `handle` returns quickly and the recorder saw all 130.
- **Accept** test passes. `race`.
- **Verify** `go test -race ./internal/app -run Service`

#### T-039 - fix(app): ServiceIRCClient rejoins asynchronously on the source lifetime; no shadow fields; rejoin errors surface (behavior)
- **Phase** 1 | **Lane** LK | **Effort** M | **Depends on** T-038
- **Findings** SHELL-028, SHELL-008, ARCH-019 (steps 4-6)
- **Files** `internal/app/service_irc.go`, `internal/app/chat_runtime_channels.go` (new), `internal/app/service_irc_test.go`, `internal/chatservice/service.go` (doc comment on `ReaderChanged`: must not block), `internal/cli/dependencies.go:53` (logger arg)
- **Steps**
  1. Rename shadowing fields to `ircMu`, `ircTransport`, `lifetime` (or replace embedding with a named `source` field and delegating methods; pick embedding-free).
  2. `runtimeChannels{recordJoin, recordPart, snapshot (sorted)}` in `chat_runtime_channels.go`.
  3. `readerChanged` stores the transport and starts `go c.rejoin(...)` tracked by a WaitGroup that `Close` waits on, bounded by `source.parent`; `rejoinTimeout` const.
  4. Rejoin failures emit `ConnectionFailed` per channel with `"rejoin failed: " + credentialSafeDetail(err)`; optional `debuglog.Logger` logs `live_chat.rejoin_failed`.
  5. Tests: blocking fake joiner -> `Close` returns within 1s and events keep flowing (EventReceived not delayed); failing joiner -> state arrives.
- **Accept** tests pass. `race`.
- **Verify** `go test -race ./internal/app ./internal/chatservice -run 'ServiceIRC|Rejoin|ReaderChanged'`

#### T-040 - fix(security): sanitise remote text in OAuth errors (behavior)
- **Phase** 1 | **Lane** LG | **Effort** S | **Depends on** none
- **Findings** SEC-026
- **Files** `internal/auth/oauth.go` (:496-556), `internal/auth/oauth_test.go`
- **Steps** Failing test: httptest 400 body containing ESC yields error text with no `\x1b`. Cap the detail at 256 runes and apply `textsafe.Display`; sanitise `callback.Error`/`ErrorDescription` too.
- **Accept** test passes.
- **Verify** `go test ./internal/auth`

#### T-041 - fix(security): loopback callback validates state before consuming; hardened server (behavior)
- **Phase** 1 | **Lane** LC | **Effort** S | **Depends on** T-022 (login.go)
- **Findings** SEC-008 (and merged SEC-020)
- **Files** `internal/cli/login.go` (waiter, later `login_callback.go`), `internal/auth/login.go`, tests
- **Steps** Failing waiter test: wrong state gets 400 and does not consume the slot; correct state then completes. Waiter receives expected state before the browser opens; handler compares with `subtle.ConstantTimeCompare` and forwards only matches (including matching `error=` denials). Send `url.Values` through the channel; add `auth.LoginCallbackFromQuery(values, expected)`; remove the `http.NewRequest` round-trip. Read/Write/Idle timeouts 10s; `Cache-Control: no-store`; `Referrer-Policy: no-referrer`; reject unexpected Host. Comment the accepted argv risk.
- **Accept** tests pass.
- **Verify** `go test -race ./internal/cli ./internal/auth -run 'Callback|Login'`

#### T-042 - fix(cli): `profile set` accepts exactly the colours the theme parser accepts (behavior)
- **Phase** 1 | **Lane** LC | **Effort** S | **Depends on** none
- **Findings** CLI-031
- **Files** `internal/theme/palette.go`, `internal/cli/cli.go` (`runProfileSet`, `validHexColor`), tests
- **Steps** Pin test with `#fff`, `fff`, `#ffffff`, `#+fffff`. Export `theme.ValidHex(value) bool` wrapping `parseHexColor`; use it in `runProfileSet`; decide on `#rgb` (accept if the parser does) in the behaviour commit; update the error text (`cli.go:964`).
- **Accept** test passes.
- **Verify** `go test ./internal/theme ./internal/cli -run Profile`

#### T-043 - fix(cli): setup wizard validates channels through twitch.ParseChannel (behavior)
- **Phase** 1 | **Lane** LC | **Effort** S | **Depends on** none
- **Findings** SEC-022
- **Files** `internal/cli/setup.go`, `internal/cli/setup_test.go`
- **Steps** Failing test: `" #beta, Bad Name!"` yields `beta` and re-prompts on `Bad Name!`. Delete `normalizeSetupChannels`; use `twitch.NormalizeChannels` + `ParseChannel` with re-prompt. `setup.go:233` prints `RedactDisplayValue(cfg.Path)`.
- **Accept** test passes.
- **Verify** `go test ./internal/cli -run Setup`

#### T-044 - fix(emoji): text-presentation symbols are not emoji chips (behavior)
- **Phase** 1 | **Lane** LH | **Effort** S | **Depends on** T-009
- **Findings** UI-015
- **Files** `internal/emoji/emoji.go`, `internal/emoji/emoji_test.go`, `CHANGELOG.md`
- **Steps** Table test: false for ★ ✓ © ™ ☺+FE0E 🄰 bare ❤; true for ☺+FE0F, ❤+FE0F, 😀, ⚡, 👍🏽, 🇺🇦, 1+FE0F+20E3, #+20E3, ZWJ family. In `isStandardCluster` after keycap/flag checks: any FE0E -> not emoji; a single base (optional FE0F) counts only with FE0F or `uniseg.StringWidth == 2`; multi-rune sequences unchanged. Note in CHANGELOG that bare ❤ stops being a chip.
- **Accept** test passes; render golden updated deliberately for affected rows.
- **Verify** `go test ./internal/emoji ./internal/render`

#### T-045 - fix(app): group stripe parity stable when old messages are trimmed (behavior)
- **Phase** 1 | **Lane** LA | **Effort** S | **Depends on** T-018
- **Findings** PERF-013
- **Files** `internal/app/channel_state.go`, `internal/app/shell.go` (`messageGroupBackground`, `assignChatAuthorGroups`), tests
- **Steps** Failing test: a group's background is unchanged after trimming an odd number of older groups. Assign `groupSeq uint64` on `channelState` at ingest (increment when `chatGroupIdentityEqual` is false vs previous); store in a parallel slice trimmed with messages; parity = `groupSeq % 2` (with filters on, the first visible message's seq). `assignChatAuthorGroups` keeps separator/continues/groupEnd only.
- **Accept** test passes; goldens identical.
- **Verify** `go test ./internal/app -run 'Group|ViewGolden'`

#### T-046 - fix(doctor): read-only cache check (behavior)
- **Phase** 1 | **Lane** LL | **Effort** S | **Depends on** none
- **Findings** DATA-030
- **Files** `internal/doctor/doctor.go` (`cacheCheck` :323-336), `internal/doctor/doctor_test.go`
- **Steps** Pin: today the directory gets created. Change: missing dir -> report "will be created" (ok) without creating; existing dir -> `unix.Access(W_OK)` (or `CreateTemp` probe only if Access is unavailable on the platform; document). Fix the package doc (`doctor.go:1-10`).
- **Accept** doctor never creates directories (test with temp HOME).
- **Verify** `go test ./internal/doctor`

#### T-047 - ci: build provenance attestation for releases
- **Phase** 1 | **Lane** LI | **Effort** S | **Depends on** T-004
- **Findings** SEC-024
- **Files** `.github/workflows/release.yml`, `docs/release.md`, optionally `scripts/install.sh`
- **Steps** In the `publish` job add `id-token: write`, `attestations: write` and `actions/attest-build-provenance@<sha>` over `twi_*` and `SHA256SUMS`; document `gh attestation verify` in `docs/release.md`; keep the pin checker covering the new action.
- **Accept** pin checker passes; workflow permissions script passes.
- **Verify** `python3 scripts/verify-action-pins.py && python3 scripts/check-workflow-permissions.py`

### Checkpoint C1 (hard)
- [ ] All phase-1 failing-first tests green
- [ ] History scaling/moderation tests pass in non-short mode
- [ ] busy-one improved vs C0 (benchstat in PR)
- [ ] CHANGELOG "Unreleased" lists every `behavior` task
- [ ] Full gates incl. race, staticcheck, govulncheck


### Phase 2 - Dead code and production test doubles

#### T-048 - refactor(app): delete dead LiveChatClient; keep shared helpers
- **Phase** 2 | **Lane** LA + LC | **Effort** M | **Depends on** T-008, T-039
- **Findings** SHELL-003, ARCH-003, TEST-005, FEAT-027
- **Files** `internal/app/live_chat.go` (deleted), `internal/app/chat_event_mapping.go` (new), `internal/app/chat_errors.go` (new), `internal/app/chat.go`, `internal/app/debug.go`, `internal/app/live_chat_test.go`, `internal/app/live_recording_test.go`, `internal/app/moderation_test.go`, `internal/app/message_drop_test.go`, `internal/cli/dependencies.go`, `internal/cli/cli_test.go`, `docs/architecture.md`
- **Steps** (follow map 4.4)
  1. Confirm T-008 ported the behaviour assertions to `service_irc_test.go`/`service_chat_test.go`.
  2. Move surviving helpers to `chat_event_mapping.go` and `chat_errors.go`, including the three exported error variables (`live_chat.go:92-96`, used by `command_palette.go` and `service_chat.go`); `LiveChatTransportFactory` -> `ChatTransportFactory` in `chat.go` with a one-commit type alias; `cloneAppStringMap` -> `maps.Clone`; rename the shadowing local at `live_chat.go:1213`.
  3. Delete `LiveChatClient`, options, session, constructors, consts, `stateFromNotice`, `isTerminalEvent`, `debug.go:83-101`, dead-only tests (`moderation_test.go:173-180`, LiveChatClient cases in `message_drop_test.go`), `live_chat_test.go` and `live_recording_test.go` remains.
  4. FEAT-027: replace the 5 `err.Error()` debug sites with `debuglog.Err(debugKeyError, err)`; event names into a const block; move surviving transport attrs to `live_chat_debug.go` only if a non-test caller remains.
  5. cli: replace 18 test uses with `NewServiceIRCClient` or the fake; rename runner hook `newLiveChatClient` -> `newChatSource`.
  6. Remove `docs/architecture.md:151` reference; lower budgets; drop archtest entries referencing live_chat.
- **Accept** `grep -rnE '\b(New)?LiveChatClient(Options)?\b|liveChatSession' internal` empty (the plain `grep LiveChatClient` would still match the kept `ErrLiveChatClientClosed`); `internal/app/live_chat.go` does not exist; staticcheck U1000 clean; coverage of `service_*` not lower than C0.
- **Verify** `go vet ./... && go test -race ./internal/app ./internal/cli && go tool staticcheck ./internal/app/...`

#### T-049 - refactor: move test doubles out of production packages
- **Phase** 2 | **Lane** LJ (touches LG, LA, LE, LK files) | **Effort** M | **Depends on** T-048, T-020 (storage file)
- **Findings** ARCH-021, TEST-010, SHELL-029, FEAT-016 (steps 1-3), SEC-015, DATA-026, NET-022 (step 1)
- **Files** `internal/app/fake_chat.go` -> `internal/app/fake_chat_test.go`, `internal/cli/stub_chat_source_test.go` (new), `internal/storage/storagetest/fakes.go` (new), `internal/storage/credentials.go`, `internal/auth/fake_login.go` -> `internal/auth/authtest/fake_login.go`, `internal/twitch/fake_token_validator.go` -> `internal/twitch/twitchtest/fake_token_validator.go`, `internal/app/helpers_test.go`, `internal/app/emoji_builtin.go` (new), affected `_test.go` files, `docs/code-style.md`, `internal/app/doc.go`
- **Steps**
  1. app: rename `fake_chat.go` to `fake_chat_test.go`; give cli a minimal `app.ChatSource` stub in `stub_chat_source_test.go` (check none of the 6 cli uses need `FeedMessage`/`SentRequests`; if they do, copy only that). After T-095, both move to `livechat/livechattest`.
  2. Move `newLiveModelWithClock`, `newMockModel`, `chatRows`, `formatStatusMetrics`, `documentedKeys` to `helpers_test.go`; move `builtInEmojiEntries` to `emoji_builtin.go`.
  3. storage: `storagetest` gets the memory/failing stores (use `CredentialRecord.Clone`); in-package tests that need a fake use package `storage_test` or a small unexported copy; add `RunCredentialStoreContract` run against the file store and the memory fake.
  4. auth -> `authtest`; twitch -> `twitchtest` (convert `token_validation_test.go` to package `twitch_test` or a private fake to avoid a cycle).
  5. Update `docs/code-style.md:24`, `app/doc.go:4`.
- **Accept** `go list -deps ./cmd/twi | grep -E '(storagetest|authtest|twitchtest|apptest)'` empty; `go build -o /tmp/twi ./cmd/twi && go tool nm /tmp/twi | grep -E 'Fake|MemoryCredentialStore'` empty.
- **Verify** `go vet ./... && go test ./...`

#### T-050 - refactor(irc): delete the production-unreachable IRC OAuth refresh; auth.RefreshResult
- **Phase** 2 | **Lane** LD + LC | **Effort** M | **Depends on** T-033, T-023
- **Findings** NET-008, ARCH-007, CLI-006 (and SEC-002 step 4)
- **Files** `internal/auth/refresh.go` (new), `internal/twitch/irc/client.go`, `internal/twitch/irc/limits.go` (deleted), `internal/twitch/irc/*_test.go`, `internal/cli/cli.go` (`liveIRCConfig`, `persistRefreshedIRCCredentials`, `refreshedCredentialRecord`), `internal/cli/runtime_auth.go`, `internal/cli/credential_holder.go`, `internal/cli/live_data.go`, `internal/runtimeauth/manager.go` (URL constants), `internal/twitch/helix/{app_auth,token_validator}.go`
- **Steps**
  1. Pin: keep the RefreshOAuth-path irc tests; port/delete HTTP-exchange tests; ensure runtimeauth has a 400 -> `ErrAuthFailed` test.
  2. `auth.RefreshResult` (fields of `irc.OAuthRefresh` + `Redactor()`); `type OAuthRefresh = auth.RefreshResult` in irc for one commit.
  3. Refresh is available iff `Config.RefreshOAuth != nil` (callers set it only when `TokenCredentials.RefreshAvailable()`); add `Config.Secrets []secret` for redaction.
  4. Delete `ClientID`, `ClientSecret`, `TokenURL`, `HTTPClient`, `RefreshToken` from `irc.Config`; delete `oauthRefreshConfig.refresh`, `oauthRefreshResponse`, `defaultOAuthTokenURL`, `oauthRefreshTimeout`, `eventOAuthRefreshFailed`, `limits.go`. irc drops `net/http`, `net/url`, `jsonbody`.
  5. cli: delete `refreshedByManager`, `persistRefreshedIRCCredentials`, `refreshedCredentialRecord`, `credentialHolder.configWithCurrentCredentials` and `TestPersistRefreshedIRCCredentials*`; `RefreshOAuth = refresh`, `OnOAuthRefresh = sharedCallback`; keep one `holder.applyRefresh` (in the Persist wrapper) taking `auth.RefreshResult`.
  6. Use `auth.DefaultTwitchOAuthTokenURL`/`ValidateURL` in runtimeauth and helix.
  7. Remove the alias in a final commit. archtest rule: irc must not import `net/url`.
- **Accept** `go list -f '{{.Imports}}' ./internal/twitch/irc` has no `net/http`, `net/url`; CLI-006 "two persistence rules" reduced to one.
- **Verify** `go build ./... && go test -race ./internal/cli/... ./internal/twitch/irc/... ./internal/runtimeauth/...`

#### T-051 - refactor: remove test-only production API
- **Phase** 2 | **Lane** LF + LH + LD | **Effort** S | **Depends on** T-009
- **Findings** DATA-018, UI-021, NET-011 (step 1 only)
- **Files** `internal/history/query.go` (`Snapshot`), history tests, `internal/app/gradient.go`, `internal/app/visual_polish_test.go`, `internal/animation/{reveal,text}.go`, `internal/twitch/client.go` (`RawEvent.TODO`), `internal/twitch/irc/normalize.go` (`rawEventTODO`), `internal/app/debug.go:212`
- **Steps** Rewrite the 7 `Snapshot` assertions with `TailBoundary`+`ReadThrough`, delete `Snapshot` (keep `Append`); delete `gradientBackgroundLine` (re-point its test at `gradientForegroundText`); move `TextPlain`/`TextWidth` to a `_test.go` helper; keep `OverflowCount`; delete `RawEvent.TODO`, `rawEventTODO` (`normalize.go:18,53,265`) and the debug field (or replace with `Unhandled bool` if a caller needs the signal; needs-check by compiler).
- **Accept** staticcheck clean; goldens unchanged.
- **Verify** `go build ./... && go test ./internal/history/... ./internal/animation/... ./internal/app/... ./internal/twitch/...`

### Phase 3 - Mechanical god-file splits (pure moves)

All tasks in this phase: commit type `refactor`, one destination file per commit, no test changes except package/helper renames, `git diff -M --color-moved` reviewable, budgets lowered in the same commit.

#### T-052 - refactor(app): fix misattached comments; rename mock reveal machinery
- **Phase** 3 | **Lane** LA | **Effort** S | **Depends on** C1
- **Findings** SHELL-016
- **Files** `internal/app/shell.go`, `internal/app/keyboard.go`
- **Steps** Move/delete the misplaced paragraphs (`shell.go:845-857`, `:2233-2238`, `live_chat.go:401-406` already deleted by T-048); rename `mockRevealDelay` -> `revealTickInterval`, `mockAnimationTickMsg` -> `revealTickMsg`, `"mock-message"` -> `"message"`; fix the `shell.go:108` comment.
- **Accept** pure rename; no test asserts `mock-message`.
- **Verify** `go test ./internal/app`

#### T-053 - refactor(app): split shell.go part A (run, model, update, stream, ingest, reveal, clock)
- **Phase** 3 | **Lane** LA | **Effort** M | **Depends on** T-052, T-048, T-028
- **Findings** SHELL-002 (part), ARCH-005
- **Files** `internal/app/shell.go` and new `run.go`, `model.go`, `update.go`, `chat_stream.go`, `chat_ingest.go`, `reveal.go`, `animation_clock.go`, `stream_status.go`, plus additions to `splash.go`, `channel_metrics.go`, `status_metrics.go`, `activity.go`, `emote_lookup.go`, `display_toggles.go`, `pane_size.go`, `tabs.go`, `composer_send.go`, `mock_source.go`, `system_notification.go`, `helpers_test.go`
- **Steps** Follow map 4.1 rows tagged T-053, one destination file per commit, in table order.
- **Accept** shell.go shrinks by the moved symbols; `go test -list . ./internal/app | wc -l` unchanged.
- **Verify** `go build ./... && go test ./internal/app && go test ./internal/archtest`

#### T-054 - refactor(app): split shell.go part B (chat row pipeline); one grouping rule
- **Phase** 3 | **Lane** LA | **Effort** M | **Depends on** T-053, T-045
- **Findings** UI-032, SHELL-015, UI-028
- **Files** `internal/app/shell.go`, new `chat_blocks.go`, `chat_grouping.go`, `chat_row_paint.go`, `chat_view.go`, `chat_empty_state.go`, `message_group_view.go` (if needed), `helpers_test.go`, `chat_grouping_test.go`
- **Steps**
  1. Pure moves per map 4.1 rows tagged T-054.
  2. Separate `refactor` commit (not a move): table test that `continuesActiveGroup` equals `assignChatAuthorGroups`' `continuesGroup` for login, ID-only, display-only, case variants, anonymous and notice pairs; change `shell.go:2620` logic to `chatGroupIdentityEqual(chatGroupIdentityOf(prev), chatGroupIdentityOf(msg))`; delete `chatAuthorGroupKey` and fix its comments.
- **Accept** goldens identical; grouping test passes.
- **Verify** `go test ./internal/app -run 'Group|ViewGolden|Message'`

#### T-055 - refactor(app): split shell.go part C and delete shell.go
- **Phase** 3 | **Lane** LA | **Effort** M | **Depends on** T-054
- **Findings** SHELL-002 (completion)
- **Files** `internal/app/shell.go` (deleted), new `status_line.go`, `sidebar_view.go`, `activity_view.go`, `help.go`, `scroll.go`, `focus.go`, `reply.go`, `text_cells.go`, additions to `message_filter.go`
- **Steps** Follow map 4.1 rows tagged T-055; delete `shell.go` when empty.
- **Accept** `internal/app/shell.go` does not exist; no file in `internal/app` over 600 lines (most under 400); budgets lowered.
- **Verify** `go build ./... && go test ./internal/app && wc -l internal/app/*.go | sort -rn | head -5`

#### T-056 - refactor(test): split shell_test.go by feature
- **Phase** 3 | **Lane** LA | **Effort** L | **Depends on** T-055, T-006
- **Findings** TEST-003, SHELL-030
- **Files** `internal/app/shell_test.go` (deleted), the feature test files listed in TEST-003 (shell_mock, inspect, composer_send, composer_reply, sidebar, system_notification, reveal_animation, layout_bounds, theme_settings, emote_picker, emote_index, command_palette, message_filter, reconnect, splash_chat, broadcaster_lookup, status_metrics)
- **Steps** Move ranges per TEST-003 (line ranges in tests-site.md), one destination per commit; each moved test may switch to the harness (T-006) only in a separate commit.
- **Accept** each test file <= 800 lines; same `go test -list` count.
- **Verify** `go test -list . ./internal/app | wc -l && go test ./internal/app`

#### T-057 - refactor(app): misc.go becomes stream_markers.go
- **Phase** 3 | **Lane** LB | **Effort** S | **Depends on** T-055, T-025
- **Findings** SHELL-020
- **Files** `internal/app/misc.go` -> `stream_markers.go`, `misc_test.go` -> `stream_markers_test.go`, `broadcaster.go`, `shell_view.go`, `model.go`, `tabs.go`
- **Steps** Internal rename table: `miscState` -> `streamMarkersState`, `m.misc` -> `m.markers`, msgs/appliers/handler/view, `scheduleMiscLoad` -> `scheduleMarkersLoad`, `tabMisc` -> `tabMarkers`. Keep the user-visible label and shortcut. Move `selfBroadcasterID` into `broadcaster.go`.
- **Accept** only renames in tests.
- **Verify** `go test ./internal/app`

#### T-058 - refactor(app): reconnect lifecycle out of command_palette.go
- **Phase** 3 | **Lane** LB | **Effort** S | **Depends on** T-024
- **Findings** FEAT-009
- **Files** `internal/app/command_palette.go`, `internal/app/reconnect.go` (new), `internal/app/channel_open.go`, `internal/app/channel_state.go`, `internal/app/reconnect_test.go`
- **Steps** Pin `TestCompleteReconnectOutcomes` (nil, `ErrReconnectUnavailable`, `ErrReconnectInProgress`, `context.Canceled`, generic error; Status and Detail). Move `reconnectingChatClient`, `debugEventReconnectCompleted`, `requestReconnect`, `completeReconnect` to `reconnect.go`; extract pure `reconnectOutcome(err) (status, detail, keepPrevious)` and `applyReconnectState`. Move `switchChannelBy`/`switchChannel`/`asyncAssetCommand` to `channel_open.go`; `clearLocalChat` body -> `channelState.clearLocal(cfg, clock)`.
- **Accept** test passes; palette file shrinks below 400.
- **Verify** `go test ./internal/app -run 'Reconnect|Palette|ChannelOpen'`

#### T-059 - refactor(app): stream info state machine, commands and view split
- **Phase** 3 | **Lane** LB | **Effort** M | **Depends on** T-057
- **Findings** FEAT-011
- **Files** `internal/app/stream_info.go` -> `stream_info_state.go`, `stream_info_commands.go`, `stream_info_view.go`; `internal/app/helix_messages.go` (new); `clip.go`, `stream_markers.go`, `channel_picker.go`, `category_picker.go`
- **Steps** Pin with `stream_info_test.go`. `asyncStatus` (idle, inFlight, succeeded, noChange, failed) + `asyncResult{status, err}` replace the bools; `values [streamInfoFieldCount]string` replaces fields and accessors; pure `diffChannelInfo(original, values, gameID) (update, next)` with a table test. `helixUserMessage(err, scope, retryHint, extra ...matcher)` falling back to `credentialSafeDetail`, used by stream info, clip, markers and both pickers (replaces the 3 copies).
- **Accept** stream info tests unchanged; error strings identical.
- **Verify** `go test ./internal/app -run 'StreamInfo|Clip|Markers|Picker'`

#### T-060 - refactor(cli): split cli.go; fix detached comments
- **Phase** 3 | **Lane** LC | **Effort** M | **Depends on** T-023, T-050, T-042
- **Findings** CLI-001, ARCH-012, CLI-033
- **Files** `internal/cli/cli.go` (deleted) and new files from map 4.5; `internal/cli/data_options.go`, `setup.go`, `login.go`, `accounts.go`, `dependencies.go`, `producer_bootstrap.go`, `runtime_auth.go`, `record.go`, `internal/chatservice/service.go` (comment only), `cmd/twi/main.go` (imports)
- **Steps** Follow map 4.5 one file per commit. CLI-033: attach or delete detached comments (`cli.go:131-138` onto `newLiveClientOptions`, `:166-169`, `:459-462`, `:482-485`, `:565-569`, `login.go:538-542`), fix "eight", move the misplaced `chatservice/service.go:89-90` comment, rename shadowing locals at `record.go:108,222` to `rec`, regroup imports (`runtime_auth.go:3-13`, `main.go:3-10`).
- **Accept** `cli.go` deleted; no cli file > 400 lines except `produce.go`, `consume_history.go`.
- **Verify** `go build ./... && go test ./internal/cli`

#### T-061 - refactor(test): split cli_test.go
- **Phase** 3 | **Lane** LC | **Effort** M | **Depends on** T-060, T-013
- **Findings** CLI-029, TEST-007
- **Files** `internal/cli/cli_test.go` (deleted), files per map 4.11
- **Steps** Move per TEST-007 ranges (tests-site.md); `TestMain` + helpers (2328-2520) to `cli_testsupport_test.go`; each file <= 500 lines.
- **Accept** same `go test -list` count.
- **Verify** `go test ./internal/cli -count=1`

#### T-062 - refactor(cli): split login.go
- **Phase** 3 | **Lane** LC | **Effort** M | **Depends on** T-022, T-041, T-060
- **Findings** SEC-010
- **Files** `internal/cli/login.go`, `login_callback.go`, `login_output.go` (new), `login_device.go`
- **Steps** Move the waiter to `login_callback.go` (later `internal/auth/loopback` with `Listen`/`Wait` if bootstrap needs it); `print*` and `presentMissing` to `login_output.go`; replace variadics with explicit params (`loginCapabilityScopes(capability string) ([]auth.Scope, error)` mapped to exit 2, `printLoginDryRun(..., capability string)`, `printLoginSuccess(..., account string)`). Step 6 of SEC-010 (LoginService) happens in T-107.
- **Accept** login.go < 300 lines; login tests unchanged except signatures.
- **Verify** `go test ./internal/cli -run Login`

#### T-063 - refactor(storage): split credentials.go; reduce plan
- **Phase** 3 | **Lane** LG | **Effort** M | **Depends on** T-020, T-049, T-060 (edits the `internal/cli/credentials.go` that T-060 creates)
- **Findings** SEC-003, DATA-025, ARCH-020, DATA-027
- **Files** `internal/storage/credentials.go` (deleted), files from map 4.6, `internal/cli/cli.go`-successor `credentials.go` (describer), tests
- **Steps** Follow map 4.6. DATA-027 (separate commits): reduce `CredentialFilePlan` to `{Path}`; delete `CredentialMigration` and the T009/T010 comment, move the explicit-only migration rule to the package doc; declare `credentialStoreDescriber` interface in cli replacing three ad-hoc assertions (`cli.go:1136-1161`).
- **Accept** no storage file > 300 lines; storage tests unchanged except plan tests.
- **Verify** `go test -race ./internal/storage/... ./internal/cli/... ./internal/doctor/...`

#### T-064 - refactor(render): split message.go
- **Phase** 3 | **Lane** LH | **Effort** M | **Depends on** T-009, T-044
- **Findings** UI-001, ARCH-025
- **Files** `internal/render/message.go` -> `rows.go`, `options.go`, `author.go`, `prefix.go`, `body.go`, `timestamp.go`, `assets.go`; `badges.go`; `message_test.go` split
- **Steps** Follow map 4.7; extract `Options.normalized()` from `Rows` lines 160-169 in its own commit.
- **Accept** every render file < 300 lines; `rows.golden` byte-identical.
- **Verify** `go test ./internal/render/... && wc -l internal/render/*.go`

#### T-065 - refactor(config): split config.go
- **Phase** 3 | **Lane** LL | **Effort** M | **Depends on** T-021, T-011
- **Findings** DATA-019
- **Files** `internal/config/config.go` -> `types.go`, `load.go`, `env.go`, `parse.go`, `write.go`, `redact.go`, `paths.go`; `config_test.go` split
- **Steps** Symbol lists per file in data.md DATA-019. No API change.
- **Accept** each file < 250 lines.
- **Verify** `go test ./internal/config`

#### T-066 - refactor(doctor): checks registry and per-area files
- **Phase** 3 | **Lane** LL | **Effort** M | **Depends on** T-046, T-021
- **Findings** DATA-029, SEC-017, DATA-028
- **Files** `internal/doctor/doctor.go` -> `registry.go`, `checks_*.go`, `redact.go`, `probe.go`; `internal/storage/filesystem.go` (probes moved), `internal/storage/doc.go`
- **Steps** Pin `TestReportCheckOrder`. `checkEnv` and `checker` types with an ordered `checks` slice; split files per map 4.10; replace token closures with a `tokenReport` struct. DATA-028: rewrite `storage/doc.go` (credential store only), move `ProbeWritableDir`/`CheckReadableFile` to `doctor/probe.go` (or `privatefs` in T-074) with an explicit 0o700 cache-dir constant. SEC-017 dependency removal is done by T-078; verify afterwards with `go list -deps ./internal/doctor | grep -E 'bubbletea|lipgloss'` empty.
- **Accept** doctor.go < 200 lines; check order test passes.
- **Verify** `go test ./internal/doctor ./internal/cli -run Doctor`

#### T-067 - refactor(irc): split normalize.go by family
- **Phase** 3 | **Lane** LD | **Effort** M | **Depends on** T-030, T-031, T-051
- **Findings** NET-006
- **Files** `internal/twitch/irc/normalize.go` -> files in map 4.9; `wire.go`
- **Steps** Follow map 4.9. Make `normalizeMessage(msg, now)` production code (used by T-115). Replace hand-written clone helpers with a generic `cloneNonEmpty` that keeps nil-for-empty (separate commit with a test that empty stays nil).
- **Accept** files <= 250 lines; irc tests unchanged.
- **Verify** `go test -race ./internal/twitch/irc`

#### T-068 - refactor(chatservice): split Service.run into run state, reconnect and handlers
- **Phase** 3 | **Lane** LK | **Effort** L | **Depends on** T-039
- **Findings** CLI-014, ARCH-019 (steps 1-3)
- **Files** `internal/chatservice/service.go`, `run_state.go`, `reconnect.go`, `capabilities.go` (new), `service_test.go`
- **Steps**
  1. Pin: table tests driving a fake Reader through connect/ready/disconnect/reconnect/auth failure/deadline-partial/overflow asserting the exact Event sequence.
  2. `runState{ready, excluded, initialComplete, observed, retries, loss lossCounter}` with `markReady`, `excludeUnready`, `resetForReconnect`; `lossCounter.check(client, now) (Event, bool)`.
  3. `(s *Service) reconnect(ctx, st, deadline, initialDeadline) (*Session, bool)` in `reconnect.go`.
  4. `handleUpstream(st, e) ([]Event, loopAction)`; `run` <= 40 lines.
  5. `capabilities.go`: named `UnavailableReporter`, `TerminalErrorReporter` replacing the anonymous assertions at `service.go:155,308` (ARCH-011 part).
- **Accept** event-sequence tests identical before/after. `race`.
- **Verify** `go test -race ./internal/chatservice -count=3`

#### T-069 - refactor(eventsub): split client run loop
- **Phase** 3 | **Lane** LE | **Effort** M | **Depends on** T-037
- **Findings** NET-026
- **Files** `internal/twitch/eventsub/client.go`, `session.go`, `handover.go`, `dedupe.go` (new)
- **Steps** `deliveryDeduper` (fixed ring, `firstSeen(id)`); `session.go` (welcome + `readFrames`); `handover.go` (`validateReconnectURL(raw, base)` + dial goroutine); `Config.Now`; name constants. Bounded-concurrency subscribe waits for T-090.
- **Accept** client.go < 250 lines; tests unchanged. `race`.
- **Verify** `go test -race ./internal/twitch/eventsub`

#### T-070 - refactor(history): Store.open becomes a sequence of named steps
- **Phase** 3 | **Lane** LF | **Effort** M | **Depends on** T-017
- **Findings** DATA-002
- **Files** `internal/history/store.go`, `internal/history/open.go` (new), `open_test.go`
- **Steps** Pin `TestOpenModesTable` (three constructors x {missing, schema 0, 5, 8}, exact error text) and the process-kill recovery test. `openMode` (`modeReader`, `modeWriterCreate`, `modeWriterExisting`) with `writes()`, `mayCreate()`, `sqliteMode()`; extract `resolvePath`, `prepareFiles`, `acquireWriter`, `sqliteDSN`, `recoverUncleanCaptures` (document the rule), `loadIdentity`, `tightenFileModes`. `open` is about 12 calls.
- **Accept** open < 40 lines; tests unchanged.
- **Verify** `go test -race ./internal/history`

#### T-071 - refactor(history): appendRecord split; typed record kinds
- **Phase** 3 | **Lane** LF | **Effort** M | **Depends on** T-070
- **Findings** DATA-006, DATA-007
- **Files** `internal/history/store.go`, `record.go`, `append.go`, `kinds.go` (new), tests
- **Steps** Pin `TestAppendRecordRedactionOutcomes` and one append test per handled ModerationType. `kinds.go`: `kindMessage`, `kindUserNotice`, `isModerationKind`, `isMessageDeletion`, `isUserScopedModeration` from twitch constants; remove `delete`/`clear` after `git log -S'"clear"' -- internal/history` confirms no store ever wrote them (else keep as commented legacy kinds with a test). Extract pure `normalizeObserved(r, now)` into `record.go`; `moderationLookup{tx}` with `isTombstoned`, `predatesBoundary`, `legacyNoticeErased`, `replyParentRedacted`; `insertEvent` checking the marshal error first, `maxPayloadBytes = 1 << 20`; rename `hasModeration` to `needsRefresh` set only for `isModerationKind` (needs-check: only `moderate()` mutates earlier rows).
- **Accept** benchmark `BenchmarkRecordedWorkload` not worse (benchstat).
- **Verify** `go test -race ./internal/history && go test -run '^$' -bench BenchmarkRecordedWorkload -count 5 ./internal/history`

#### T-072 - refactor(history): Prune and Status split; output DTOs move to output
- **Phase** 3 | **Lane** LF + LK | **Effort** M | **Depends on** T-070, T-012
- **Findings** DATA-014, DATA-015
- **Files** `internal/history/retention.go`, `coverage.go`, `status.go` (new), `internal/output/history_status.go` (new), `internal/cli/history.go`, tests
- **Steps** Prune: `planPrune`, `applyRetention` (calls extracted `SetPolicy(ctx, tx, r)`), `reclaimSpace`; dry-run equality test. Status: rename domain types `StoreStatus`, `PruneReport` (no json tags); `output.HistoryStatusV1`/`HistoryPruneV1` + mappers; cli uses them; split `Status` into `privateFilesOK`, `policy`, `listCaptures`, `listGaps` with `LIMIT n+1` and deferred Close. Golden JSON test (T-012 contract) proves identical output.
- **Accept** JSON byte-identical; contract tests pass.
- **Verify** `go test ./internal/history ./internal/output ./internal/cli -run 'History|Contract|Prune|Status'`

#### T-073 - refactor(site): extract CSS and JS; add CSP
- **Phase** 3 | **Lane** LI | **Effort** S | **Depends on** T-004
- **Findings** TEST-022
- **Files** `site/index.html`, `site/styles.css` (new), `site/walkthrough.js` (new), `scripts/build-site.sh`
- **Steps** Move CSS (16-314) to `styles.css` keeping comment sections; move the IIFE (741-1007) to `walkthrough.js` loaded with `defer`; replace swatch `style` attributes with `data-c` + JS loop or per-theme classes, margins with `.note--spaced`; add CSP meta (`default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'none'`) and referrer meta (needs-check: no external origins); ensure `build-site.sh:27` copies the new files.
- **Accept** built site loads with no console CSP violations; `check-site.py` passes.
- **Verify** `scripts/build-site.sh && python3 scripts/check-site.py site/index.html`

### Checkpoint C3 (hard)
- [ ] No non-test file > 600 lines except allowlisted (`theme/presets.go`) and phase-5 scheduled (`produce.go`, `irc/client.go`, `consume_history.go`, `history/store.go`)
- [ ] Test count equals C1 + new tests
- [ ] budgets.json lowered for every split file
- [ ] Release dry run green


### Phase 4 - Shared kernels and value types

Pattern for every kernel task: (1) create the package with tests, (2) add forwarders/aliases in the old location, (3) migrate callers one package per commit, (4) delete forwarders, (5) tighten archtest.

#### T-074 - feat(privatefs): one private-file policy package; migrate storage
- **Phase** 4 | **Lane** LL + LG | **Effort** M | **Depends on** T-063
- **Findings** SEC-007, ARCH-022 (and DATA-023 part)
- **Files** `internal/privatefs/{policy.go,atomic.go,nofollow_unix.go,nofollow_other.go,lock_unix.go,lock_other.go,privatefs_test.go}` (new), `docs/adr/0013-private-file-policy.md` (new), `internal/storage/credential_fsguard.go` (deleted), `internal/storage/*`
- **Steps**
  1. Contract table test built from the storage/history/sendquota symlink and mode tests plus a symlinked-ancestor case.
  2. API: `Policy{ExactFileMode, ExactDirMode, RequireOwner, CheckAncestors}` with `CheckFile`, `CheckDir`, `EnsureDir`, `WriteAtomic`; `OpenNoFollow`, `ReadFileNoFollow`, `GroupOrOtherReadable`, `SyncDir`, `Owned`, `WithLock(ctx, dir, name, fn)`. Predeclare `CredentialPolicy` and `HistoryPolicy` reproducing today's rules exactly. One documented non-unix policy (history returns false, sendquota true today: pick and record).
  3. ADR 0013: leaf must be non-symlink, owned, 0700; ancestor rule decided in T-075.
  4. Migrate storage (`credential_fsguard.go` replaced); move `ProbeWritableDir`/`CheckReadableFile` here if T-066 did not.
- **Accept** storage tests unchanged; archtest Flock rule allows only privatefs + sites scheduled in T-075. `race`.
- **Verify** `go test -race ./internal/privatefs ./internal/storage/... ./internal/cli/...`

#### T-075 - refactor: migrate sendquota, runtimeauth lock, history and checkpoint to privatefs; decide ancestor rule (behavior: history symlink ancestors)
- **Phase** 4 | **Lane** LL + LF + LK | **Effort** M | **Depends on** T-074, T-072
- **Findings** DATA-023, DATA-035, DATA-010 (step 4)
- **Files** `internal/sendquota/{quota,connection,leases,lock_unix,lock_other}.go`, `internal/runtimeauth/manager.go` (lock call), `internal/history/{files,lock_unix,lock_other,retention}.go`, `internal/history/checkpoint.go` (new), the `internal/config` file that holds the T-021 perm check after T-065 split `config.go` (expected `load.go`; locate with `grep -n Perm internal/config/*.go`) (-> `GroupOrOtherReadable`), tests
- **Steps**
  1. sendquota: replace the 3-4 copied private JSON read/write helpers with `privatefs` (`readPrivateJSON`/`writePrivateJSONAtomic` become thin wrappers or disappear); `WithAccountLock` -> `privatefs.WithLock` (runtimeauth uses it directly).
  2. history: `validateDirectory`, lock, checkpoint I/O on `privatefs`; move checkpoint code from `retention.go:162-233` to `history/checkpoint.go` (closes the ReadCheckpoint TOCTOU via `ReadFileNoFollow`).
  3. DATA-035 decision (behaviour commit): pin `TestOpenWriterThroughSymlinkedAncestor` (today rejects); new rule in `HistoryPolicy`: reject a symlinked ancestor only inside group/other-writable or foreign-owned directories, otherwise `EvalSymlinks` and validate the leaf; flip the test and add a rejecting case; record in ADR 0013.
  4. config gains directory fsync on write (note in commit message).
- **Accept** `grep -rn 'Flock' internal --include='*.go' | grep -v privatefs | grep -v _test` empty; archtest Flock allowlist empty. `race`.
- **Verify** `go test -race ./internal/sendquota ./internal/history/... ./internal/runtimeauth ./internal/config`

#### T-076 - refactor(debuglog): secure debug-log file open moves from cli to debuglog
- **Phase** 4 | **Lane** LL | **Effort** S | **Depends on** T-074, T-060
- **Findings** CLI-024, DATA-032
- **Files** `internal/debuglog/{file.go,file_unix.go,file_other.go,file_test.go}` (new), `internal/cli/{debug.go,debug_open.go,debug_open_unix.go,debug_open_other.go}`, `internal/debuglog/{debuglog.go,doc.go}`, `docs/architecture.md:63`
- **Steps** `debuglog.OpenFile(path)` / `Open(cfg, path)` on `privatefs`; move validation/error helpers and their tests; move test-only platform constants into `_test.go` files or assert behaviour (ELOOP); inline `withDebugLogger`; keep only `openDebugLoggerOrReport` in cli. Fix the stale cross-reference (`debuglog.go:223-232`, `doc.go:4`, `config.go:599-603`).
- **Accept** cli debug tests pass from their new location.
- **Verify** `go test ./internal/debuglog ./internal/cli -run Debug`

#### T-077 - feat(termtext): one terminal cell arithmetic package
- **Phase** 4 | **Lane** LH (+LA, LB callers) | **Effort** M | **Depends on** T-055, T-064
- **Findings** UI-017, FEAT-008
- **Files** `internal/termtext/{termtext.go,termtext_test.go}` (new), `internal/render/text.go`, `internal/app/{text_cells,splash,composer,tabs,splash_chat,components,stream_info_view}.go`, `internal/animation/text.go`
- **Steps** API: `Width`, `Take`, `TakeTail`, `Fit` (pad, no ellipsis), `FitEllipsis`, `Truncate`, `TruncateToFraction`, `WrapIndented`, `Clusters iter.Seq2[string,int]`. Shared table test: ASCII, CJK, ZWJ, flag, combining mark, wide cluster at boundary, limit <= 0, width 0/1. Move render bodies with wrappers for one commit; replace app copies one file per commit (`fitLine`->`Fit`, `revealDisplayCells`->`Take`, `tailDisplayCells`->`TakeTail`, `truncateDisplayWidth`->`TrimRight(Fit)`, `splitCells`, `wrapIndentedText`, `clampFraction`); `animation.textClusters` uses `Clusters`. Keep `widestLine`/`centered*` in `splash.go`. Needs-check that `lipgloss.Width` and `uniseg.StringWidth` agree on the test table before switching any measure.
- **Accept** `text_cells.go` deleted; goldens identical.
- **Verify** `go test ./internal/termtext ./internal/render/... ./internal/app ./internal/animation`

#### T-078 - feat(display): mode vocabularies leave UI packages; doctor drops UI imports
- **Phase** 4 | **Lane** LH + LL | **Effort** S | **Depends on** T-066
- **Findings** UI-002, ARCH-016 (and SEC-017 dependency part)
- **Files** `internal/display/{display.go,display_test.go}` (new), `internal/render/{layout,badges}.go`, `internal/animation/reveal.go`, `internal/config/{settings.go,validate.go}`, `internal/doctor/checks_config.go`, `internal/cli/setup.go`, `internal/app/theme_settings.go`, `internal/theme/*.go`
- **Steps**
  1. `display`: `LayoutMode` + consts + `DefaultLayoutMode` + `LayoutModes` + `NormalizeLayoutMode`; same for `BadgeMode`; `MotionMode` (off/reduced/fast, default fast).
  2. Aliases in render (`type LayoutMode = display.LayoutMode`) and animation (`type Mode = display.MotionMode`).
  3. `setting.allowed func() []string` in `config/settings.go` filled from display; `Config.Validate() []Problem` in `config/validate.go`.
  4. `doctor.unknownFeatureModes` calls `cfg.Validate()`; drop doctor's `animation`/`render`/`theme` imports. `setup.go:47` uses display.
  5. `theme.ThemeCustom` const replaces the 3 `"custom"` literals (`cli.go:818`, `setup.go:46-47`, `theme_settings.go:38`).
  6. archtest drift test: config allowed values == render/animation/theme lists. Delete aliases in a later commit.
- **Accept** `go list -deps ./internal/doctor | grep -E 'charm.land|internal/(render|animation)'` empty; archtest entry removed.
- **Verify** `go test ./internal/display ./internal/config ./internal/doctor ./internal/archtest`

#### T-079 - refactor(secret): Secret/Redactor kernel out of auth; one credential-marker vocabulary
- **Phase** 4 | **Lane** LG | **Effort** S | **Depends on** T-019
- **Findings** ARCH-023, SEC-016
- **Files** `internal/secret/{secret.go,secret_test.go,markers.go}` (new), `internal/auth/secret.go` (aliases then deleted), callers in debuglog, storage, app, helix, irc, doctor, runtimeapp, cli, config
- **Steps** Move `auth/secret.go` to `internal/secret`; aliases in auth for one commit; migrate callers per package; delete aliases. SEC-016: pin a table over the 4 redactors (`access_token=x`, `oauth:"x"` redact; `unicode: y`, `status code: 500`, `statuscode=500` do not); `secret.CredentialKeys` and `credentialKeyPattern` with a `(?:^|[^a-z0-9_])` prefix; `secret.ContainsCredentialMarker(s, MarkerStrict|MarkerLoose)` used by config and debuglog; delete `doctor.sensitiveValues` (use `secret.NewRedactor`).
- **Accept** debuglog no longer imports auth (archtest entry removed); table test passes.
- **Verify** `go test ./internal/secret ./internal/debuglog ./internal/config ./internal/doctor ./... -run 'Redact|Secret'`

#### T-080 - refactor(chatservice): typed GapReason; readiness rule owned by chatservice
- **Phase** 4 | **Lane** LK | **Effort** S | **Depends on** T-068
- **Findings** CLI-015, SHELL-006 (step 2)
- **Files** `internal/chatservice/gap.go` (new), `service.go`, `internal/cli/{consume,record}.go`, `internal/app/service_chat.go`, `internal/history/attachment.go` (comment/const only)
- **Steps** `type GapReason string` with `GapUpstreamOverflow`, `GapAuthorizationFailed`, `GapDisconnected`, `GapReconnecting` (same wire values); typed `Event.Gap` field; `GapReason.InvalidatesReadiness()` used by the 3 consumers; optional `chatservice.Readiness` helper; `map[string]bool` channel filter in `consumeLive`. History keeps its persisted `Gap.Cause` literal via a history-local const (history must not import chatservice).
- **Accept** `grep -rn '"upstream_overflow"\|"authorization_failed"' internal --include='*.go' | grep -v _test` hits only `chatservice/gap.go` and the history const.
- **Verify** `go test -race ./internal/chatservice ./internal/cli ./internal/app ./internal/history`

#### T-081 - refactor(automation): typed Transport and record constants
- **Phase** 4 | **Lane** LK | **Effort** S | **Depends on** T-012
- **Findings** ARCH-026 (step 2), ARCH-009 (step 4)
- **Files** `internal/automation/transport.go` (new), `records.go`, callers in cli, app, history, output, chatservice
- **Steps** `type Transport string` with `TransportIRC`, `TransportEventSub`, `TransportHelix`; `RecordTypeSendResult`, `SourceLocal`, `SourceHistory`, `TimeSourceReceived`; replace literals (same wire values).
- **Accept** contract tests (T-012) unchanged.
- **Verify** `go test ./internal/automation ./internal/cli ./internal/history ./internal/output`

#### T-082 - refactor(twitch): channel cap in the domain; adopt twitch.Channel at application boundaries
- **Phase** 4 | **Lane** LE (+LD, LK, LC callers) | **Effort** L | **Depends on** T-067, T-001
- **Findings** NET-017, ARCH-017
- **Files** `internal/twitch/channel_name.go`, `internal/twitch/irc/{client,managed_session,producer}.go`, `internal/sendquota/leases.go`, `internal/twitch/helix/moderated_channels.go`, `internal/cli/{record,consume_options}.go`, `internal/chatservice/service.go`, `internal/producer/service.go`, `internal/app/channel_state.go`, the `internal/config` file that parses channels after T-065 (`parse.go` or `types.go`; `config.go` no longer exists)
- **Steps**
  1. Commit A: `twitch.MaxJoinedChannels = 100`, `twitch.ErrTooManyChannels`; replace the literals (sendquota may import twitch); `leases.go:203` uses `twitch.ChannelKey`. Verify `grep -rn '> 100\|>= 100' internal | grep -v _test` shows none for channel counts.
  2. Commit B: rename `IsLoginRune` to `IsMentionRune` if Unicode is intended (else a separate behaviour commit makes it ASCII-only with tests).
  3. Commits C..: adopt `twitch.Channel` in `chatservice.Config.Channels`, `producer.Request.Channel`, history query channels, capture selection; parse once in cli/config; delete `app.channelKey`/`normalizeChannelName`; keep irc control-char stripping.
- **Accept** each commit green; error-text tests unchanged.
- **Verify** `go test ./...`

#### T-083 - refactor(twitch): typed AssetKind; adapters agree on asset refs (behavior: EventSub refs)
- **Phase** 4 | **Lane** LE + LH | **Effort** S | **Depends on** T-064
- **Findings** NET-023
- **Files** `internal/twitch/asset_kind.go` (new) or `messages.go`, `internal/twitch/irc/normalize_fragments.go`, `internal/twitch/eventsub/message_data.go`, `internal/assets/kind.go`, `internal/render/{assets,badges}.go`, tests
- **Steps** Pin: render test where IRC and EventSub messages with the same emote and badge expect identical `Fragment.Ref`. `twitch.AssetKind` constants (TwitchEmote, Badge, Avatar, Emoji, User, Cheermote, GIF); `AssetRef.Kind` typed; assets/render alias the domain constants; EventSub uses `AssetKindTwitchEmote` + CDN URL (template beside `StaticEmoteCDNURL`); badge refs empty or `SetID+"/"+ID`.
- **Accept** pin test passes.
- **Verify** `go test ./internal/twitch/... ./internal/assets ./internal/render`

#### T-084 - refactor(twitch): author identity methods on ChatMessage (behavior: login-less colour key)
- **Phase** 4 | **Lane** LE + LH + LA | **Effort** S | **Depends on** T-054, T-064
- **Findings** UI-030
- **Files** `internal/twitch/messages.go`, `internal/render/author.go`, `internal/app/{chat_grouping,chat_row_paint,roster,activity}.go`
- **Steps** Pin today's key, colour identity and label per case (login only, ID only, display only, all, whitespace login, notice, system, anonymous). Add `AuthorKey()`, `AuthorLabel()`, `HasAuthor()`. Replace callers one per commit; check `roster.lookup` normalization before switching the roster. Approve in PR: colour identity for login-less rows moves from display-first to ID-first.
- **Accept** pins pass except the approved change.
- **Verify** `go test ./internal/twitch ./internal/render ./internal/app`

#### T-085 - feat(twitch): Role from badges; chatterEntry uses Roles
- **Phase** 4 | **Lane** LE + LB | **Effort** S | **Depends on** T-055
- **Findings** FEAT-019 (steps 1-2)
- **Files** `internal/twitch/role.go` (new), `role_test.go`, `internal/app/{roster,message_filter,mention_autocomplete}.go`
- **Steps** `Role` bit flags, `RoleFromBadgeSet`, `Highest`, `BadgeSetID`; table test; use in the three app sites; `chatterEntry` gets `Roles` instead of 5 bools; delete the two rune aliases.
- **Accept** roster/filter tests unchanged.
- **Verify** `go test ./internal/twitch ./internal/app -run 'Roster|Filter|Mention|Role'`

#### T-086 - refactor(auth): scope constants replace literals
- **Phase** 4 | **Lane** LG | **Effort** S | **Depends on** none
- **Findings** CLI-025 (steps 1-2), ARCH-030 (step 1)
- **Files** `internal/auth/scope.go`, `internal/runtimeapp/manager.go`, `internal/cli/{producer_bootstrap,eventsub_data,live_data}.go`
- **Steps** Add `ScopeUserReadModeratedChannels`, `ScopeUserBot`, `ScopeChannelBot`, `ScopeUserReadChat` if missing; replace the 4+1 literals; delete `has`/`hasGrantedScope`, use `slices.Contains`.
- **Accept** `grep -rn '"user:read:moderated_channels"\|"user:bot"\|"channel:bot"' internal | grep -v _test | grep -v scope.go` empty.
- **Verify** `go test ./internal/auth ./internal/runtimeapp ./internal/cli`

#### T-087 - refactor(cli): named exit codes and one classifier per family (then behavior: consistent login/TUI codes)
- **Phase** 4 | **Lane** LC | **Effort** M | **Depends on** T-061
- **Findings** CLI-004, SEC-019
- **Files** `internal/cli/exitcode.go` (new), all cli command files, `internal/cli/login_device.go`, `docs/automation.md`, `CHANGELOG.md`
- **Steps**
  1. Pin: `RunContext` table asserting today's codes per failure.
  2. `type exitCode int` with `exitOK` .. `exitPartialBatch` (0-8), doc comments quoting PLAN §7 / ADR 0007.
  3. `classifyDataError` and `classifyHistoryError` (default 4 vs 7 differ: keep) absorbing `dataErrorCode`, `historyCode`, `producerAuthErrorCode`; old funcs delegate, then inline.
  4. Replace ~200 literals (behaviour-preserving commit).
  5. Behaviour commit + CHANGELOG: store unavailable -> 7 in both login flows; one TUI failure code; chat credential failure 3; document interactive config-load code in `docs/automation.md`. SEC-019: device login prints the storage error via `printLoginError(stderr, "prepare credential storage", err, request.Redactor())`; pass the logger into `deviceLoginAndSave` with `WithSecrets` and begin/wait/save events.
- **Accept** pin table updated only in the behaviour commit.
- **Verify** `go test ./internal/cli && grep -cE 'return [0-9]+$' internal/cli/*.go | grep -v _test`

#### T-088 - refactor(cli): named defaults; one checked writer
- **Phase** 4 | **Lane** LC + LK | **Effort** S | **Depends on** T-061
- **Findings** CLI-028, CLI-022
- **Files** `internal/cli/defaults.go` (new), `record.go`, `history.go`, `data_options.go`, `produce.go`, `consume.go`, `internal/output/writer.go` (new), `internal/cli/data_io.go`, `internal/output/encode.go`
- **Steps** `defaultRetention`, `defaultHistoryBudget`, `defaultConnectTimeout`, `defaultSendRequestTimeout`, `liveStartupBufferLimit`; check `docs/automation.md` matches. `output.CheckedWriter` replaces the five short-write wrappers; `trackedWriter` embeds it. Add `BenchmarkContextWriter` (10k JSONL to io.Discard and os.Pipe) before any data_io change; change the per-write goroutine only if the benchmark justifies it, preserving `data_io.go:8-10` semantics. Pin with `data_contract_test.go` short-writer cases.
- **Accept** tests unchanged.
- **Verify** `go test ./internal/cli ./internal/output`

#### T-089 - refactor(helix): honour RequestTimeout once; drop dead labels; shared pagination and base URL
- **Phase** 4 | **Lane** LE | **Effort** S | **Depends on** T-036
- **Findings** NET-018, NET-019
- **Files** `internal/twitch/helix/{transport,send_chat,chat_assets,http_error,followed_channels,moderated_channels,app_auth}.go`, `pagination.go`, `endpoints.go` (new), tests, `internal/cli/producer_bootstrap.go` (config literal)
- **Steps** RequestTimeout as per-attempt timeout in transport (`getJSON`/`doJSON`); remove `SendChatClient`'s private copy; delete `readAction` and its 15 initializers; `newTransport(cfg ClientConfig)`; `ChatAssetsClientConfig = struct{ClientConfig; endpoints}` using `queryURL` with empty-id skip; drop `&http.Client{}` default. `paginate[T](ctx, t, endpoint, query, labels, maxPages, visit)` with seen-cursor and 4096 guards and `ErrPaginationIncomplete` (`ErrModeratorProofIncomplete` wraps it); `helixBaseURL` in `endpoints.go`. Tests: stalled GET with 50 ms RequestTimeout fails fast; repeating cursor -> at most 2 requests, no duplicates.
- **Accept** helix tests pass.
- **Verify** `go test ./internal/twitch/helix ./internal/cli`

#### T-090 - refactor(eventsub): subscriptions through a port backed by the helix transport
- **Phase** 4 | **Lane** LE | **Effort** M | **Depends on** T-069, T-089, T-035
- **Findings** NET-010
- **Files** `internal/twitch/messages.go` (`BareAccessToken`), `internal/twitch/helix/eventsub_subscriptions.go` (new), `internal/twitch/eventsub/{client,subscribe}.go`, `internal/cli/eventsub_data.go`, tests
- **Steps** `twitch.BareAccessToken` (case-insensitive) used by helix and eventsub. `helix.EventSubSubscriptionsClient{transport; endpoint}.Create(ctx, sub) (cost, error)` via `sendJSON` (401/403 -> `ErrAuthFailed`, accept 202 only). eventsub-owned port `SubscriptionCreator` as `Config.Subscriber`, adapted in cli. Remove `APIURL` from `eventsub.Config` (keep HTTPClient for websocket dial). Keep the `TotalCost > MaxCost` check. Then bounded-concurrency subscribe (4 workers) or scaled ConnectTimeout; test with a fake permit and 42 channels. 429 test asserts `*helix.HTTPError`.
- **Accept** eventsub does not import helix (archtest).
- **Verify** `go test -race ./internal/twitch/eventsub ./internal/twitch/helix ./internal/cli`

#### T-091 - feat(twitch): eventstream Sink with one drop-oldest policy (behavior: EventSub overflow)
- **Phase** 4 | **Lane** LE + LD | **Effort** S | **Depends on** T-069
- **Findings** NET-015
- **Files** `internal/twitch/eventstream/{sink.go,sink_test.go}` (new), `internal/twitch/irc/client.go` (emit closure), `internal/twitch/eventsub/client.go`, `internal/twitch/errors.go` (doc), `docs/architecture.md`, `CHANGELOG.md`
- **Steps** Document drop-oldest. `Sink{ch; dropped atomic.Uint64; done}` with `New(buffer, done)`, `Emit(ctx, ev)`, `C()`, `Dropped()`, `Close()` moved from `irc/client.go:278-299`; use in irc and eventsub (keep eventsub `setTerminal` wrapper). Table test (buffer 2, emit 3 -> events 2,3, Dropped 1) and a `-race` test with 3 emitters.
- **Accept** tests pass. `race`.
- **Verify** `go test -race ./internal/twitch/...`
- **Note** irc/client.go hot file: run after T-050 and before T-114.

#### T-092 - refactor: TokenCredentials built in one place
- **Phase** 4 | **Lane** LC + LL | **Effort** S | **Depends on** T-060
- **Findings** CLI-008
- **Files** `internal/config/types.go`, `internal/cli/{credentials,compose_irc,producer_bootstrap,live_data,chat_live}.go`, tests
- **Steps** `func (c TwitchConfig) TokenCredentials() twitch.TokenCredentials` + test; `tokenCredentialsFromRecord(r, clientSecret)`; `newRuntimeAuthConfig(creds, cfg, status, required...)`; `sharedIRCRefresh` wraps Persist before New; replace the 4+1 sites.
- **Accept** tests unchanged.
- **Verify** `go test ./internal/cli ./internal/config`

### Phase 5 - Bounded-context extraction

#### T-093 - refactor(app): ChatRecorder port declares Loss, ChannelLost, Fail
- **Phase** 5 | **Lane** LK | **Effort** S | **Depends on** T-039
- **Findings** SHELL-005, DATA-036
- **Files** `internal/app/recording.go`, `service_chat.go`, test fakes, `internal/app/recording_assert_test.go` (new, package `app_test`)
- **Steps** Pin: overflow gap calls `Loss`; `PartChannel` calls `ChannelLost` (not `Lost`); a Ready error calls `Fail`. Add the three methods to `ChatRecorder`; document that `Fail` surfaces on `Errors()`. `var _ app.ChatRecorder = (*history.Attachment)(nil)` in a test outside history. Replace the 5 anonymous assertions (`service_chat.go:229-233, 253-266, 356-367`) with direct calls; delete the fallbacks; update fakes. Keep recorder health off `ConnectionState`.
- **Accept** `grep -n 'interface{' internal/app/service_chat.go` empty.
- **Verify** `go test -race ./internal/app -run 'Service|Record'`

#### T-094 - refactor(app): ServiceChatSource.handle split; construction and teardown cleanup
- **Phase** 5 | **Lane** LK | **Effort** S | **Depends on** T-093, T-080
- **Findings** SHELL-006 (step 3), SHELL-026
- **Files** `internal/app/service_chat.go`, `service_chat_test.go`
- **Steps** Characterization tests for every Kind and EventKind (from T-008). Split into `handleReady`, `handleGap`, `handleReceived` with `recordReceived`, `markRoomReady`, `deliverTwitchEvent`. Consts `chatSourceBuffer`, `recorderFlushTimeout`; one field per line in the constructor literal; `drain[T]` helper; remove the second `closed = true` (`:152`); split `start` into `openService` and `runLoop`; godoc on channel ownership.
- **Accept** every function <= 60 lines. `race`.
- **Verify** `go test -race ./internal/app -run Service`

#### T-095 - refactor: extract internal/livechat from internal/app
- **Phase** 5 | **Lane** LK + LA + LC | **Effort** L | **Depends on** T-094, T-048, T-049
- **Findings** SHELL-004, ARCH-002, FEAT-017, ARCH-011
- **Files** `internal/livechat/{doc,ports,recorder,service_source,irc_source,history_source,events,errors,runtime_channels,boundary_test}.go` (new), `internal/livechat/livechattest/fake.go` (new), `internal/app/{chat,recording,service_chat,service_irc,history_chat,chat_event_mapping,chat_errors,chat_runtime_channels}.go`, `internal/app/livechat_aliases.go` (temporary), `internal/cli/{dependencies,chat_sources}.go`, `internal/app/doc.go`, `docs/code-style.md`
- **Steps** (one commit each)
  1. `livechat/doc.go` + `ports.go`: value types (`ConnectionState`, `ConnectionStatus`, `SendRequest`, `SendResult`), `ChatTransportFactory`, `Err*` vars; `Source`/`Sender` interfaces (renamed from `ChatSource`/`ChatSender`); aliases in `app/livechat_aliases.go`.
  2. Extended `ChatRecorder` -> `livechat/recorder.go`, aliased from app; the TUI's consumer-owned narrow interfaces stay in app.
  3. `service_chat.go` -> `service_source.go`; `service_irc.go` -> `irc_source.go`; mapping/errors -> `events.go`/`errors.go` (`credentialSafeDetail` exported as `SafeDetail`); `chat_runtime_channels.go` -> `runtime_channels.go`.
  4. FEAT-017: in place first, name constants, split `run` into `replay`, `follow`, `reportCaptureHealth`; `emit` becomes `deliver`; reflow literals; guard `next <= after`; mapping to a table-tested function with a const for `"message"`; then move to `livechat/history_source.go` over a livechat-local `historyFeed` interface (the subset of the future `history.Reader` it uses) with an opener `func(path) (historyFeed, error)` injected from cli; T-101 swaps `historyFeed` for `history.Reader`.
  5. `livechattest` fake (successor of `FakeChatClient`) replaces the app/cli test fakes from T-049.
  6. Switch cli (`dependencies.go:53`, `chat_sources.go`) to livechat; delete aliases; fix `app/doc.go`, `code-style.md`.
  7. Rename `Depart` -> `Part` (forwarder for one commit) and `channelStateSet.close` -> `part` (ARCH-011).
  8. `livechat/boundary_test.go` (copy of chatservice's): no app, render, theme, animation, charm.land, history/sqlite, irc/helix/eventsub.
- **Accept** `go list -deps ./internal/livechat | grep charm.land` empty; `go list -deps ./internal/app | grep -E 'internal/history/sqlite|modernc'` empty; archtest entries `app -> history` removed. `race`.
- **Verify** `go test -race ./internal/livechat/... ./internal/app ./internal/cli && go test ./internal/archtest`

#### T-096 - test+decision: canonical overflow coverage semantics (behavior for one path)
- **Phase** 5 | **Lane** LF + LC | **Effort** S | **Depends on** T-080
- **Findings** ARCH-031 (and DATA-004 step 2, CLI-009 step 2)
- **Files** `internal/cli/record_test.go`, `internal/history/attachment_test.go`, `docs/adr/0008-local-history-coverage-cursors.md` (addendum), `CHANGELOG.md`
- **Steps** Characterization tests for both paths with ready(a), ready(b), overflow(lost=5), message, disconnect, asserting coverage and gap rows (temp SQLite). Also pin storage-failure gap start/end/cause/channels (`TestAttachmentStorageFailureGap`, `TestRecordCommandStorageFailureGap`). Decide (recommended): overflow adds gaps for ready channels only, does not end coverage, attaches `Lost` only when exactly one channel is ready; storage-failure gap start uses the CLI's conservative start. Record in ADR 0008 addendum. If `twi record` output changes, CHANGELOG entry.
- **Accept** tests document both today's behaviour and the target (target tests skipped until T-097 enables them).
- **Verify** `go test ./internal/cli ./internal/history -run 'Overflow|StorageFailureGap'`

#### T-097 - feat(capture): one Recorder for TUI and `twi record`
- **Phase** 5 | **Lane** LF + LC + LK | **Effort** L | **Depends on** T-096, T-095, T-075, T-099
- **Findings** ARCH-006, DATA-004, CLI-009, DATA-016
- **Files** `internal/capture/{store.go,recorder.go,recorder_test.go,boundary_test.go}` (new), `internal/history/attachment.go`, `internal/cli/record.go`, `internal/cli/chat_sources.go`, `internal/livechat/service_source.go`, `internal/history/attachment_test.go`, `internal/cli/container_recorder_test.go`
- **Steps** (commits)
  1. `capture/store.go`: consumer-owned `Store` interface (`BeginCapture`, `EndCapture`, `EndChannelCapture`, `AddGap`, `AppendBatch`, `Heartbeat`) with signatures copied from `history.Store`.
  2. `capture/recorder.go`: `Recorder{w Store; session, transport; pending; lastDurable; now; ready}` with `Observe(ctx, chatservice.Event)`, `Ready`, `ChannelLost`, `Lost`, `Loss`, `Flush`, `Heartbeat`, `Finish`, `Errors`; constants `BatchSize = 100`, `FlushInterval = 100*time.Millisecond`, `HeartbeatInterval = 2*time.Second`, `ShutdownBudget = 3*time.Second`; `AppendBatch` uses `history.MaxBatch`; `NewSessionID(prefix)` keeps `tui-` prefix. Implements the T-096 semantics; enable the target tests.
  3. DATA-016: all store access on the run goroutine through a buffered control channel of closures; full control queue fails like overflow; `select/default` send instead of `attachment.go:82`; document goroutine ownership. Race test: blocking fake Writer; `Submit` returns within 10 ms while `Ready` blocks.
  4. `history.Attachment` becomes a thin wrapper over `capture.Recorder` for one commit (same API); then callers use `capture` directly and Attachment is deleted. `history.OpenAttachmentWithOptions` retention/maintenance ticker moves into a capture option (`AttachmentOptions{Retention, MaintenanceInterval, SessionPrefix}`).
  5. `runRecord` = parse, open reader, open recorder, loop `rec.Observe`, map error (T-087); delete duplicated batching/heartbeat/gap code; `openChatRecorder(ctx, path, channels, transport)` helper in `chat_sources.go` for both chat paths.
  6. `livechat` service source calls `rec.Observe` (no more mapping switch at `service_chat.go:236-285`).
  7. `capture/boundary_test.go`: no app, cli, history/sqlite, charm.land.
- **Accept** one implementation (`grep -rn 'AddGap(' internal --include='*.go' | grep -v _test` only in capture and history/sqlite); acceptance tests `history/acceptance_test.go`, `cli/container_recorder_test.go` pass. `race`.
- **Verify** `go test -race ./internal/capture ./internal/history/... ./internal/cli ./internal/livechat/...`

#### T-098 - perf(capture): recorder survives bursts (double buffer)
- **Phase** 5 | **Lane** LF | **Effort** M | **Depends on** T-097, T-017
- **Findings** PERF-015
- **Files** `internal/capture/recorder.go`, `internal/capture/burst_test.go`, `docs/history-performance.md`
- **Steps** Enable `TestAttachmentSurvivesBurst` (2,000 records at ~2,000/s into a pre-seeded 50k-row store, 10% replies, 1% moderation; no overflow; skip under `-short`). Double-buffer: run keeps draining into `pending` while a flusher goroutine commits `inflight` via a 1-slot handoff, preserving ordering relative to Ready/Lost/Gap. Size the queue from measurement (rate x p99 flush x 2, e.g. 1,000) and document. Keep the terminal overflow contract; expose a high-water mark in Status.
- **Accept** burst test passes. `race`.
- **Verify** `go test -race ./internal/capture && go test ./internal/capture -run Burst -v`

#### T-099 - refactor(automation): fromtwitch translation; output encodes only
- **Phase** 5 | **Lane** LK | **Effort** S | **Depends on** T-081
- **Findings** CLI-023, ARCH-009 (step 2)
- **Files** `internal/automation/fromtwitch/{record.go,record_test.go}` (new), `internal/output/encode.go`, callers `internal/app/service_chat.go:280`, `internal/cli/{consume,record}.go`
- **Steps** Pin `output/encode_test.go` + history goldens. Move `FromEvent`, `cloneParameters`, `publicBadges` to `fromtwitch.Record(e, received, transport) (automation.Record, bool)`; `output.FromEvent` delegates for one commit; update 4 callers; delete. Helpers `eventTime(ts, received, transport)` and `publicFragments(fs)` (check the exact fragment type). Rename `copy` locals. No Encoder interface.
- **Accept** output no longer imports twitch (archtest).
- **Verify** `go test ./internal/automation/... ./internal/output ./internal/cli ./internal/history`

#### T-100 - refactor(history): StoredRecord; JSON paths named
- **Phase** 5 | **Lane** LF | **Effort** M | **Depends on** T-071, T-099
- **Findings** ARCH-009 (step 3), DATA-008
- **Files** `internal/history/{record.go,jsonpaths.go,query.go,search.go,redaction_migration.go,store.go}`, `internal/automation/records.go`, cli/app readers
- **Steps** Pin `TestStoredPayloadJSONPathsExist` (json_extract on a fully populated record). `history/jsonpaths.go` path constants; `redactedFields` table + `redactionJSONSet()` used at both json_set sites with a test linking it to `redact()`. `history.StoredRecord{Seq int64; Record automation.Record}` returned by query/snapshot/search; delete `automation.Record.Sequence` (contract tests confirm the field is not in the published schema; if it is, keep the JSON field via the output mapper).
- **Accept** contract tests unchanged; history tests pass.
- **Verify** `go test ./internal/history ./internal/automation ./internal/cli`

#### T-101 - refactor(history): read ports, cursor codec, replay use case out of cli
- **Phase** 5 | **Lane** LF + LC | **Effort** L | **Depends on** T-100, T-087, T-075, T-095
- **Findings** DATA-005, CLI-010, DATA-010
- **Files** `internal/history/{ports.go,cursor.go,cursor_key.go}` (new), `internal/history/replay/{replay.go,replay_test.go}` (new), `internal/history/historytest/{memory.go,contract.go}` (new), `internal/cli/{consume_history,history,history_search}.go`, `internal/app/boundary_test.go` (new), `internal/livechat/history_source.go`
- **Steps**
  1. `ports.go`: `Reader`, `CoverageReader`, `Writer` interfaces (signatures in data.md DATA-001 step 3) + compile-time assertions on `*Store`.
  2. `cursor.go`: `Position{Store, Seq}`, `String()`, `DecodeCursor(s, store)` (pure); `Store.ValidatePosition(ctx, seq)`; old methods wrap. Golden cursor test (uuid of zeros, seq 42; foreign uuid rejected).
  3. `cursor_key.go`: `SelectionFingerprint(channels, timeField, events)`, `SelectorKey(since, until, offset, last)` with fixed-input fingerprint equal to today's.
  4. Pin `consume_history_test.go` + cases (resume from cursor file, `--offset end`, `--last N` tail warnings, future `--until` without `--follow` -> 2, follow-then-until, fingerprint mismatch -> 6).
  5. `replay.Replayer{r Reader; cov CoverageReader; now}` with `Snapshot`, `Follow`, `resolveStart`, `verifyCoverage`; move `consume_history.go:115-303`; cli keeps flags, checkpoint I/O, encoding, exit codes (absorbs `historyCode` via T-087).
  6. `historytest.Memory` + `RunReaderContract` run against memory and SQLite.
  7. `internal/app/boundary_test.go`: app never imports `history/sqlite` (rule also in archtest).
  8. Replace livechat's `historyFeed` (T-095) with `history.Reader`.
- **Accept** consume history tests unchanged; `consumeHistory` <= 60 lines.
- **Verify** `go test -race ./internal/history/... ./internal/cli -run 'Consume|History|Cursor'`

#### T-102 - refactor(history): SQLite adapter subpackage
- **Phase** 5 | **Lane** LF | **Effort** L | **Depends on** T-101, T-097, T-103
- **Findings** DATA-001
- **Files** `internal/history/sqlite/*` (new: store, open, migrate, append, moderation, query, coverage, retention, search, redaction_sql, rows, storage_error), `internal/history/*` (domain remains), `internal/history/boundary_test.go`, `internal/bootstrap` or cli compose files
- **Steps** Pin `TestCursorEncodingIsStable`. Move Store, open/initialize, query/coverage/retention SQL, `search.go`, `redaction_migration.go`, `storageError` to `history/sqlite` (one file per commit with a forwarding constructor in history for one commit). Add `history/boundary_test.go`: domain history imports neither `database/sql` nor modernc sqlite. Callers obtain stores from the composition root.
- **Accept** `go list -deps ./internal/history | grep -E 'database/sql|modernc'` empty; history/sqlite passes the historytest contract.
- **Verify** `go test -race ./internal/history/...`

#### T-103 - refactor(history): small cleanups (rows, aliases, query validation, clock, writer guard, statements)
- **Phase** 5 | **Lane** LF | **Effort** M | **Depends on** T-071, T-016
- **Findings** DATA-009, DATA-011, SEC-023, DATA-012, DATA-013, DATA-017, PERF-016, PERF-017
- **Files** `internal/history/{rows.go,redaction_sql.go,policy.go,query.go,coverage.go,store.go,retention.go,statements.go}`, tests
- **Steps** (one commit per finding)
  1. DATA-009: `decodeEvent(seq, payload, deleted, replyDeleted)`, `inList(column, values)`, `highWaterExpr`/`waterMarks(ctx)`.
  2. DATA-011 + SEC-023: golden test of today's fragments; functions take an alias parameter over validated alias consts (no `ReplaceAll`); `TimeField.column() (string, error)` shared by read and `CheckRetention`; bind `EventAt` at `store.go:502`; marshal error checked first. Move fragments to `redaction_sql.go`.
  3. DATA-012: `TimeField uint8` + `ParseTimeField` at the cli boundary; `Query.Validate()` in read, `TailBoundary`, `CheckRetention`; tests for ChannelStarts with no Channels and bogus TimeField.
  4. DATA-013: `policy.go` named constants + test `HeartbeatFreshness >= 3*HeartbeatInterval`; `Store.now` field replaces `nowUTC`; `fromNanos()`; journal size limit from `MaintenanceReserveBytes`.
  5. DATA-017: `ErrReadOnly` (same text) + `requireWriter()` at every mutator; tests; document methods-after-Close invalid.
  6. PERF-017: re-read only results before the last moderation index in moderated channels; pin in-batch delete reflected.
  7. PERF-016: only if `BenchmarkAppendBatch100` shows prepare > 10% of append CPU, add `statements.go` prepared statements via `tx.StmtContext`; otherwise record "not needed" in `docs/history-performance.md` and close.
- **Accept** each commit green; benchmarks not worse.
- **Verify** `go test -race ./internal/history && go test -run '^$' -bench AppendBatch -count 5 ./internal/history`

#### T-104 - refactor(auth): one Credential model; secrets typed end to end
- **Phase** 5 | **Lane** LG + LC | **Effort** L | **Depends on** T-079, T-050, T-092
- **Findings** SEC-001
- **Files** `internal/auth/{credential.go,credential_test.go}` (new), `internal/twitch/token_validation.go` (or `auth/token_validation.go` after T-120), `internal/config/types.go`, `internal/config/settings.go`, `internal/storage/credential_record.go`, `internal/cli/{credential_holder,compose_irc,live_data,producer_bootstrap,credentials}.go`
- **Steps** Pin `%+v`, `%#v`, `json.Marshal` never contain tokens. `auth.ClientApp{ID; Secret secret.Secret}`; `auth.Credential{Login, UserID; Client; Access, Refresh secret.Secret; TokenType; Scopes; ExpiresAt}` with `Redactor()`, `CanRefresh()`. `twitch.TokenCredentials` secret fields -> `secret.Secret` (reveal only in helix/irc/token-endpoint adapters). `config.TwitchConfig` secret fields -> `secret.Secret` (settings apply funcs wrap). `credentialHolder` holds `auth.Credential`. `CredentialRecord.ToAuth()` / `storage.FromAuth()`; delete `applyCredentialRecord` and the 4 duplicated literals via one `credentialsFromConfig`. One commit per step; `go vet ./...` after each.
- **Accept** pin tests pass; `grep -rn 'AccessToken string\|RefreshToken string\|ClientSecret string' internal --include='*.go' | grep -v _test` only in wire DTOs.
- **Verify** `go vet ./... && go test -race ./internal/...`

#### T-105 - refactor(auth): one TokenEndpoint client; public-client refresh; device validation split (behavior: client_secret optional)
- **Phase** 5 | **Lane** LG | **Effort** L | **Depends on** T-104
- **Findings** SEC-002, SEC-021
- **Files** `internal/auth/{tokenendpoint.go,tokenendpoint_test.go,oauth.go,device.go,device_validate.go}`, `internal/runtimeauth/manager.go`, `internal/doctor/checks_token.go`, `internal/cli/credentials.go`, `CHANGELOG.md`
- **Steps** Pin with httptest: form fields per grant; `client_secret` omitted when empty; 4097-byte body rejected; 307 not followed; stall times out. `TokenEndpoint{URL; Client; Timeout; Now}` with `ExchangeCode`, `PollDevice`, `Refresh`, `Revoke` (used by T-106) and one `post()` (ErrUseLastResponse, LimitReader 4096+1, ctx timeout). Delegate `oauth.exchangeCode`, device post/`WaitDevice`, `runtimeauth.refreshLocked` (keep expires_in/scope/token_type handling in runtimeauth). `CanRefresh = refresh token && client ID` (needs-check against Twitch public-client docs; add `ClientApp.Kind` only if confidential-only is required). Fix `doctor.clientSecretCheck`, `cli.refreshCapabilityWarning` and comments. SEC-021: `device_validate.go` with `validateDeviceAuthorization`, `validateUserCode`, `validateVerificationURL`, `validateDeviceToken`, `classifyDevicePollError`; one table case per rule with distinct sentinels; break the compound literals; doc comments on exported types.
- **Accept** pins pass; three former clients delegate. `race`.
- **Verify** `go test -race ./internal/auth/... ./internal/runtimeauth/... ./internal/cli/... ./internal/doctor/...`

#### T-106 - feat(cli): `twi logout` with token revocation
- **Phase** 5 | **Lane** LC | **Effort** S | **Depends on** T-105, T-020, T-127
- **Findings** SEC-027
- **Files** `internal/cli/logout.go` (new), `internal/cli/commands.go`, `internal/cli/accounts.go`, `README.md`, `docs/*`
- **Steps** CLI test with a memory store and httptest revoke endpoint: logout revokes then deletes; revoke failure still deletes, warns, exits 0; `account remove` behaves the same. `runLogout` with `--account`, `--local-only`; register in the command table (help + completion generated). `account remove` reuses it. Document.
- **Accept** tests pass; usage/completion test (T-127) includes logout.
- **Verify** `go test ./internal/cli -run 'Logout|Account|Help'`

#### T-107 - refactor(credentials): resolution, rotation and holder as a context package
- **Phase** 5 | **Lane** LG + LC | **Effort** L | **Depends on** T-104, T-105, T-126, T-062
- **Findings** SEC-012, CLI-017 (and SEC-010 step 6)
- **Files** `internal/credentials/{resolve.go,rotation.go,holder.go,resolve_test.go}` (new), `internal/cli/{credentials,credential_holder,runtime_auth,compose_irc,login,login_device}.go`, `internal/storage` (Describer)
- **Steps** Pin: precedence env > config > store and shadowing; named-account isolation (secret kept per ADR 0010); a runtimeauth-persisted refresh updates ExpiresAt/UpdatedAt. `credentials.Source` enum; `Resolution{Credential, Source, Store, Record, StoreErr, Shadowed}`; `Resolve(ctx, base, store, account) (config.TwitchConfig, Resolution, error)` computing shadowing from the base (CLI-017 step 3 / CLI-005 follow-up); `PersistRotation` (from `refreshedCredentialRecord`) with `storage.CredentialRecord.WithRefreshedTokens(access, refresh, at)` stamping UpdatedAt/ExpiresAt (behaviour commit); `Holder` moved; `storage.Describer{Label(); Location()}`. `LoginService{Flow, Store, Callback, OpenBrowser, Now}.Run` and `DeviceLoginService` sharing the save step. goimports on `runtime_auth.go`.
- **Accept** credential code in cli is only flag parsing and printing.
- **Verify** `go test -race ./internal/credentials ./internal/cli ./internal/storage/...`

#### T-108 - refactor(runtimeauth): no lock across I/O; no helix; one manager per account (behavior: concurrency)
- **Phase** 5 | **Lane** LG | **Effort** M | **Depends on** T-105, T-075
- **Findings** SEC-011, CLI-026, ARCH-029
- **Files** `internal/runtimeauth/manager.go`, `manager_test.go`, `go.mod` (`golang.org/x/sync` direct), `internal/cli/{compose_irc,producer_bootstrap,eventsub_data}.go`
- **Steps** Pin `-race`: `Token()` returns within 50 ms while a stub Validator blocks 1s. Use `singleflight` (promote `golang.org/x/sync` from indirect, `go.mod:45`) keyed `"refresh"`. Validate: snapshot under RLock, validate unlocked, apply under Lock only if the token is unchanged. Refresh via singleflight does I/O unlocked and swaps under Lock; keep Reload-inside-account-lock semantics with `privatefs.WithLock`. `New()` defaults HTTPClient before passing to the validator. Validator required or injected by cli (drop helix import); `Refresh func(ctx, creds) (auth.RefreshResult, error)` injected (drop `jsonbody`, `TokenURL`). `ScopeMissingError{Missing}` wrapping `ErrAuthFailed`; wrap safe causes with `errors.Join(ErrCredentialStore, err)` after a redaction check. One Manager per account per process passed into `liveIRCConfig` (no per-reconnect manager).
- **Accept** `go list -deps ./internal/runtimeauth | grep -E 'twitch/helix|jsonbody|sendquota'` empty; archtest entry removed. `race`.
- **Verify** `go test -race ./internal/runtimeauth ./internal/cli`

#### T-109 - refactor(runtimeapp): constructor validates; Grant domain type
- **Phase** 5 | **Lane** LG | **Effort** M | **Depends on** T-086, T-108
- **Findings** CLI-025 (steps 3-5)
- **Files** `internal/runtimeapp/manager.go`, `manager_test.go`, `internal/cli/producer_bootstrap.go`, `internal/cli/send_transports_test.go`
- **Steps** `runtimeapp.Grant{UserID, Authorized, Scopes}`; `GrantLookup` returns `[]Grant` (helix adapted at the composition root); `NewTokens(provider)` then `New(Config{Tokens, Sender, Grants, Moderators}) (*Manager, error)` validating Sender.UserID/Grants; delete `SetSender`/`SetAuthority`. Pin with `manager_test.go` + app-auth cases in `send_transports_test.go`.
- **Accept** runtimeapp does not import helix.
- **Verify** `go test ./internal/runtimeapp ./internal/cli`

#### T-110 - refactor(producer): Outcome instead of exit codes; named ports; shared validation
- **Phase** 5 | **Lane** LK + LC | **Effort** M | **Depends on** T-087, T-086
- **Findings** CLI-013, ARCH-030, CLI-012
- **Files** `internal/producer/{outcome.go,ports.go,validate.go,service.go,service_test.go}`, `internal/cli/{exitcode,produce,producer_bootstrap,chat_sources}.go`, `internal/auth` (`ErrCredentialStore` moved from runtimeauth)
- **Steps** Pin `producer/service_test.go` each step. `type Outcome int` (Sent, Unconfirmed, Invalid, AuthFailed, Unavailable, Rejected, LocalFailure) + `Failed()`; Outcome -> exitCode in `cli/exitcode.go`; `acknowledgedSender` switches on Outcome. `ClassifyAuthError(err) Outcome` checks only `twitch.ErrAuthFailed`; `ErrCredentialStore` -> 7 moves to the cli classifier; move `ErrCredentialStore` to auth; drop producer's runtimeauth import. Delete `Config.Permit` (4 test sites). Named ports `Sender`, `Resolver`, `Quota`, `RoleProof` (fold Permit into PermitRole); cli closures become named adapters. `Message{Channel, Text, Reply, Action}` + `Deliver(ctx, Message)` with `DeliverAction` delegating for one commit; split DeliverAction into validate/resolveBroadcaster/authorizeDestination/selectRole/permit/sendWithOneRefresh/classify. CLI-012: `validate.go` with `MaxActionRunes = 491`, `MaxIdentifierBytes = 512`, `ValidateMessage(text, reply, action) error`; `validateProducerInput` calls it; channel helper from T-128 + `slices.Contains`.
- **Accept** producer does not import runtimeauth; every func <= 60 lines.
- **Verify** `go test -race ./internal/producer ./internal/cli -run 'Produce|Send|Producer'`

#### T-111 - refactor(cli): producer bootstrap dedupe; batch loop without closures (then behavior: oversized record receipt)
- **Phase** 5 | **Lane** LC | **Effort** M | **Depends on** T-110, T-112
- **Findings** CLI-007, CLI-011
- **Files** `internal/cli/{producer_bootstrap,produce,produce_batch}.go`, tests, `CHANGELOG.md`
- **Steps** CLI-007: unit test for the ack mapping; extract `helixSendConfig(clientID, token, o)`, `resolveBroadcasterID(users)`, `rolePermit(o)`, `helixAcknowledgement(receipt)` (now `twitch.SendReceipt`); split IRC branch (`:80-89`) into `ircSend(sender, timeout)`. CLI-011: pin exit precedence (0, 8, 7, 4, 2) and oversized receipt `drop_reason`; `produceBatch{successes, index, firstFailure exitCode, localIOFailure}` with `record(outcome, onError) bool` and `exitCode(terminal)`; `receiptWriter{out, format}.write(index, channel, r)`; `forEachProducerRecord(ctx, inputs, stdin, delimiter, fn)` with one deferred close; behaviour commit replaces the synthetic-record hack with `batch.recordInvalid(index+1, "input record exceeds 64 KiB")` + CHANGELOG.
- **Accept** `runProduce` <= 60 lines; produce.go < 300 lines.
- **Verify** `go test ./internal/cli -run Produce`

#### T-112 - refactor(helix): domain send receipt; no HTTP status past the adapter; app_auth split
- **Phase** 5 | **Lane** LE + LK | **Effort** M | **Depends on** T-035, T-089
- **Findings** NET-021
- **Files** `internal/twitch/send_receipt.go` (new), `internal/twitch/helix/{send_chat,app_token,authorization_grants}.go` (app_auth.go split), `internal/producer/ports.go`, tests
- **Steps** Pin: producer service tests + `send_chat_test`; IRC auth failure classifies without a status. `twitch.SendReceipt{MessageID, Sent, DropCode, DropMessage}` + `ErrSendOutcomeUnknown`, `ErrSendRejected`. `SendChatClient.Send` returns `(twitch.SendReceipt, error)`; unexport wire types. Producer port `Send(ctx, Request) (Acknowledgement, error)`; outcomes from error classification (cli no longer fabricates 401 for IRC). Split `app_auth.go` into `app_token.go` and `authorization_grants.go` with a domain `twitch.AuthorizationGrant` (or `runtimeapp.Grant` from T-109; use that one).
- **Accept** `grep -rn 'StatusCode' internal/producer internal/cli | grep -v _test` empty.
- **Verify** `go test ./internal/twitch/... ./internal/producer ./internal/cli`


#### T-113 - refactor(sendquota): Store/Limiter with injected clock; LimitError; one producer lease (behavior: error text)
- **Phase** 5 | **Lane** LK + LD | **Effort** M | **Depends on** T-075, T-034
- **Findings** ARCH-018, NET-016, NET-027, NET-025, NET-022 (rest)
- **Files** `internal/sendquota/{store.go,send_permits.go,connection_permits.go,leases.go,limit_error.go}` (renames of quota/connection), `internal/twitch/irc/{client,managed_session,producer}.go`, `internal/twitch/eventsub/client.go`, `internal/twitch/errors.go`, `internal/cli/*` (construction), tests
- **Steps**
  1. `Store{root string; now func() time.Time}` with `Default()`, `AcquireForRole`, `AcquireConnection(ctx, account, ConnectionKind, n)`, `ReserveChannels`; types `Permit`, `WaitPolicy` (Wait/FailFast), `ConnectionKind`; package functions delegate for one release.
  2. Delete `Acquire`, `AcquireAt`, `reserveAt`; tests use `Store{root: t.TempDir(), now: fake}`.
  3. `irc.Config.Quota` and `eventsub.Config.Quota` (default `sendquota.Default()`); cli builds one Store per invocation.
  4. NET-027: `reserveRoleAt` returns `*LimitError{Reason (AccountWindow|ChannelPace), RetryAfter}` with `Is(ErrLimited)`; neutral `ErrRateLimited` text; irc adds detail via `NewSafeError`; test that `errors.Is` holds and the 1s case names the pace.
  5. NET-025: one lease per producer session grown with `Add`; `ProducerConfig.Lease` replaced by `ReserveChannels(ctx, login, channels)`; `closeSession` closes the single lease; baseline `BenchmarkReserveRoleAt`, `BenchmarkLeaseHeartbeat`.
  6. File renames last (send_permits, connection_permits, leases, store).
- **Accept** no package-level `time.Now` in sendquota; tests deterministic. `race`.
- **Verify** `go test -race ./internal/sendquota ./internal/twitch/... ./internal/cli`

#### T-114 - refactor(irc): session factory injected per client, not a package global
- **Phase** 5 | **Lane** LD | **Effort** S | **Depends on** T-091
- **Findings** TEST-011
- **Files** `internal/twitch/irc/client.go`, `irc_client_test.go`, `managed_session_test.go`, `connection_quota_test.go`
- **Steps** Unexported `sessionFactory` field on `Config`; `NewClient` defaults to `newManagedSession`, stores it on `Client`, uses it at `:186` and `:526`; convert the 14 swaps; delete `var newSession` (`:713`); add `t.Parallel` where safe.
- **Accept** `grep -n 'newSession =' internal/twitch/irc` empty. `race`.
- **Verify** `go test -race -count=5 ./internal/twitch/irc`

#### T-115 - refactor(irc): one dispatch handler replaces 12 gempir-style callbacks
- **Phase** 5 | **Lane** LD | **Effort** M | **Depends on** T-114, T-067
- **Findings** NET-007
- **Files** `internal/twitch/irc/{managed_session,client,handlers}.go`, tests
- **Steps** Pin: managed_session and irc_client tests pass with only fake constructors changed. `newManagedSession(username, token, channels, onConnect func(), onMessage func(gempir.Message))`, immutable after construction. The read loop keeps PING/PONG/001/auth NOTICE/RECONNECT and forwards every message. Shrink `chatSession` to ConnectContext/Disconnect/Join/Part/Say/Reply and drop the type assertion (`client.go:495`). `Client.handler(session, emit)` special-cases only UserState (roles), own UserPart (lease, off-loop per T-116) and Notice (auth suppression); everything else `emit(normalizeMessage(msg, c.now()))`.
- **Accept** `registerHandlers` deleted. `race`.
- **Verify** `go test -race ./internal/twitch/irc`

#### T-116 - refactor(irc): split client.go; roleTracker; Join without holding c.mu across IO (behavior: concurrency)
- **Phase** 5 | **Lane** LD | **Effort** L | **Depends on** T-115, T-113
- **Findings** NET-005, ARCH-024, NET-012
- **Files** `internal/twitch/irc/{client,config,connect,send,join,roles,event_sink,maintenance,auth_refresh,errors,channels}.go`, tests
- **Steps**
  1. Pure moves per map 4.8 (errors, channels, roles, auth_refresh, send, join, config, connect), one commit each.
  2. `roleTracker{mu sync.RWMutex; roles map[string]sendquota.Role}` with observe/reset/forget/forChannel; pure `roleFromBadges(map[string]int)`; keep the session-identity check in Client.
  3. `connectionState{connected, registrations, lastEventAt}.observe(ev, now) (reset bool)` in `event_sink.go`; `startMaintenance(ctx, lease, emit) (stop func())` in `maintenance.go`.
  4. Split `Connect` into `reserveInitialLease`, `startSession`, `runValidation`.
  5. NET-012 (behaviour commit): `leaseStore` interface seam (Add, Remove, Errors, Close); a blocking fake `Add` must not block USERSTATE delivery under `-race`. In `Join`: compute pending under the lock, call `Add` unlocked, re-lock and merge with `union(c.channels, normalized)`, re-check the 100 cap. Own-PART `lease.Remove` moves to a buffered `leaseOps` channel drained by the maintenance goroutine.
- **Accept** client.go <= 300 lines, others <= 250; `Client` <= 15 fields. `race`.
- **Verify** `go test -race -count=3 ./internal/twitch/irc`

#### T-117 - refactor(test): split irc_client_test.go
- **Phase** 5 | **Lane** LD | **Effort** S | **Depends on** T-116
- **Findings** TEST-012
- **Files** `internal/twitch/irc/irc_client_test.go` (deleted), files per map 4.11, `irc_test.go` -> `normalize_test.go`
- **Steps** Move ranges per TEST-012 (re-derive after T-050/T-116 changed the file).
- **Accept** each test file <= 500 lines; same `go test -list` count.
- **Verify** `go test ./internal/twitch/irc`

#### T-118 - refactor(twitch): Provenance struct embedded in chat payloads
- **Phase** 5 | **Lane** LE | **Effort** M | **Depends on** T-051, T-067
- **Findings** NET-011 (steps 2-5)
- **Files** `internal/twitch/{client,messages}.go`, `internal/twitch/eventsub/{normalize,control}.go`, `internal/app/history_chat.go` (T-118 runs before T-095 in 7.3; T-095 then moves it to `internal/livechat/history_source.go`), benchmarks
- **Steps** `twitch.Provenance` embedded in `ChatMessage` and `UserNotice` (document why `ModerationEvent` differs, or embed it too); fix composite literals (`eventsub/normalize.go:70`, `control.go:55`, history source mapping). Document Login as key and Name as display on `ModerationEvent`. Add `BenchmarkEventChannelThroughput` (ReportAllocs, buffer 128). Pointer payloads only if the benchmark shows cost (separate decision).
- **Accept** tests pass; benchmark recorded.
- **Verify** `go test ./internal/twitch/... ./internal/livechat/... ./internal/app`

#### T-119 - refactor(twitch): name root files by subdomain
- **Phase** 5 | **Lane** LE | **Effort** S | **Depends on** T-050, T-090, T-083, T-112, T-120
- **Findings** NET-028
- **Files** `internal/twitch/{client,messages}.go` -> `chat_session.go`, `chat_event.go`, `chat_message.go`, `credentials.go`, `emote_cdn.go`; `internal/twitch/doc.go`
- **Steps** Files only, package unchanged. Update the doc.go subdomain map. Promote a subpackage only when it passes ~600 lines (extend boundary test then).
- **Accept** pure moves.
- **Verify** `go test ./internal/twitch/...`

#### T-120 - refactor(broadcast): broadcast-metadata context and Session; identity types to auth; TUI gets one port
- **Phase** 5 | **Lane** LE + LB + LC | **Effort** L | **Depends on** T-059, T-057, T-104
- **Findings** ARCH-010, ARCH-014, SHELL-031, SHELL-023
- **Files** `internal/broadcast/*` (new), `internal/broadcast/broadcasttest/*` (new), `internal/twitch/{channel,marker,clip,follower,subscription,stream,game,user,followed_channel,moderated_channels,token_validation}.go`, `internal/auth/token_validation.go`, `internal/app/{broadcaster,stream_markers,stream_info_*,category_picker,channel_picker,clip,channel_metrics,request_context,run,model}.go`, `internal/cli/{compose_helix,dependencies}.go`
- **Steps**
  1. Identity types (`token_validation.go`) to `auth`, aliases for one commit, migrate, delete. Replace `RawEvent.TODO` remnants if any.
  2. Create `internal/broadcast`; move the 10 metadata files with alias-then-delete; `twitch` keeps chat files only; update `twitch/doc.go` and archtest (twitch imports nothing internal except `secret`).
  3. `broadcast.Session` holding the 9 ports, the self login and a mutex-guarded cached selfID; methods `SelfID`, `ChannelInfo`, `UpdateChannelInfo`, `Markers`, `CreateMarker`, `CreateClip`, `Metrics`, `FollowedChannels`; nil port returns `ErrUnavailable{Feature, Hint}`; `broadcasttest` fakes and tests.
  4. SHELL-031: delete the 5 per-feature 5s consts (use `twitchRequestTimeout`); `shellModel.helixCommand(login, call, onErr) tea.Cmd` in `broadcaster.go`; migrate each call site in its own commit (feature tests unchanged).
  5. Replace the 9 `ClientOptions` fields with `Broadcast *broadcast.Session` built in `compose_helix.go`; SHELL-023: export what remains of `TwitchServices` only if still needed, derive the initial detail from `SourceDetail`; migrate one feature per commit; delete `app/broadcaster.go` resolve plumbing.
- **Accept** `grep -rn resolveBroadcasterID internal/app` empty; `go list -f '{{.Imports}}' ./internal/twitch` shows only `internal/secret`.
- **Verify** `go test ./internal/broadcast/... ./internal/twitch/... ./internal/app ./internal/cli && go test ./internal/archtest`

#### T-121 - refactor(config): UI preferences and session identity separated from secrets; config stops importing theme
- **Phase** 5 | **Lane** LL + LB | **Effort** M | **Depends on** T-065, T-078, T-104
- **Findings** DATA-020, ARCH-015, SEC-018
- **Files** `internal/config/{types,ui}.go`, `internal/theme/resolve.go` (new), `internal/app/{model,display_toggles,theme_settings}.go`, `internal/doctor/*`, `internal/cli/*`
- **Steps** Pin `TestLoadPrecedence`, settings round-trip, env tests. Move `ResolveTheme` to `theme.Resolve`/`theme.FromConfig` (2 callers). Config-local `ThemeColors` struct converted to `theme.Palette` at the UI boundary; default theme name as a config const with a test that it matches theme's. Group fields into `Chat`, `UI`, `Debug` in one gopls-rename commit. `config.UIPreferences`, `Config.UI()`, `SessionIdentity`. App keeps `prefs` + `identity` instead of `effectiveConfig` (wrapper for one commit). Document or remove the config->twitch edge (move channel normalisation to the composition root if cheap). Optional (needs-check): `TwitchSecrets` typed as `secret.Secret` is already done by T-104.
- **Accept** `go list -deps ./internal/config | grep internal/theme` empty; `grep -rn 'OAuthToken\|ClientSecret' internal/app --include='*.go' | grep -v _test` empty.
- **Verify** `go test ./internal/config ./internal/theme ./internal/app ./internal/cli ./internal/doctor`

#### T-122 - feat(config): typed modes with diagnostics; settings constructors; doctor reuses config names (behavior: warnings)
- **Phase** 5 | **Lane** LL | **Effort** M | **Depends on** T-121
- **Findings** DATA-021, DATA-022, DATA-031
- **Files** `internal/config/{settings,diagnostics,env}.go`, `internal/doctor/checks_config.go`, `internal/cli/*` (stderr warnings), tests
- **Steps** Pin today's fallback for `ture`, `abc`, `bogus`. `Diagnostic` type; `apply` returns an error, fallback kept, errors collected with file:line or env source; `LoadWithDiagnostics` with `Load` as wrapper; doctor consumes diagnostics; startup warns on stderr. Settings constructors `stringSetting`, `boolSetting`, `intSetting` with options (env derived from key, envName override, secret, persisted, display); rewrite the table. `config.EnvNamesFor(key)`; doctor builds its strings from it; `TestDoctorNamesExistInConfig`; comment the envMap semantic difference.
- **Accept** pins updated only in the behaviour commit.
- **Verify** `go test ./internal/config ./internal/doctor ./internal/cli`

#### T-123 - refactor: reveal engine to internal/reveal; frame clock to app; animation keeps effects
- **Phase** 5 | **Lane** LH + LA | **Effort** M | **Depends on** T-078, T-055
- **Findings** UI-003
- **Files** `internal/reveal/{reveal.go,reveal_test.go,doc.go}` (new), `internal/animation/{reveal,clock,doc}.go`, `internal/app/{frame_clock,channel_state,command_palette,reveal,mock_source,animation_clock}.go`, tests
- **Steps** Move `clock.go` (`FrameMsg`, `ScheduleFrame`, `DefaultFrameInterval`) + test to `internal/app/frame_clock.go`. Move `reveal.go` to `internal/reveal` (Sequence, Queue, Config, DefaultConfig, Clock, CompletedReveal, CompletionReason, EnqueueResult, AdvanceResult) with `Mode = display.MotionMode`; migrate callers in the same PR. animation keeps text effects + `FrameElapsed`. One doc.go per package; delete the duplicate package comment (`reveal.go:1-11`).
- **Accept** `go list -deps ./internal/animation | grep charm.land/bubbletea` empty.
- **Verify** `go test ./internal/reveal ./internal/animation ./internal/app`

#### T-124 - perf(reveal): incremental frames, configurable tick, no retained items
- **Phase** 5 | **Lane** LH + LA | **Effort** M | **Depends on** T-123, T-009
- **Findings** UI-006, PERF-008, UI-025
- **Files** `internal/reveal/reveal.go`, `reveal_test.go`, `bench_test.go`, `internal/app/{reveal,frame_clock}.go`
- **Steps** Pin `BenchmarkSequenceFrame`, `BenchmarkQueueFrames32` and Frame() equality at visibleUnits 0, 1, 7, half, all. `revealUnit{row, frag, end int}`; unexport `Units`/`RevealUnit`. Frame copies whole fragments before the boundary and appends the boundary fragment with `Text[:end]`, `WidthCells = 0`; memoize `lastFrame/lastVisible` (rows read-only, documented); `ReplaceRows` resets. Replace `Frames()` with `FrameOf(id) ([]render.Row, bool)`. `Queue.TickInterval()` used by `scheduleRevealTick`. Call `clampScroll` only when `changed || len(result.Completed) > 0`. UI-025: `clear(old[len(active):])` before reassigning; overflow path `slices.Delete(q.items, 0, 1)`.
- **Accept** equality test passes; allocs drop (benchstat).
- **Verify** `go test ./internal/reveal ./internal/app && go test -run '^$' -bench 'Sequence|Queue' -benchmem -count 5 ./internal/reveal`

#### T-125 - feat(notify): OS notifier adapters out of app; throttled notifications (behavior)
- **Phase** 5 | **Lane** LK + LB | **Effort** M | **Depends on** T-077, T-053
- **Findings** FEAT-018
- **Files** `internal/notify/{notify.go,desktop.go,bell.go,throttle.go,throttle_test.go}` (new), `internal/app/{system_notification,notification_policy}.go`, `internal/cli/*` (wiring)
- **Steps** Move the mapping to `notification_policy.go`; delete or annotate the unreachable moderation case. Adapters to `internal/notify` (`Desktop`, `Bell`, `Default(w)`); app keeps the `SystemNotifier` interface. `notificationThrottle{window, last, pending}` keyed by channel+label with injected `now`: at most 1 per 5s, coalesced counts ("Gift subscription x12 in #chan"); fake-clock test. Needs-check: Bubble Tea v2 raw-output API for the bell, or drop the bell while the TUI owns the terminal. Grapheme truncation via `termtext`.
- **Accept** app does not import `os/exec`.
- **Verify** `go test ./internal/notify ./internal/app -run Notif`

#### T-126 - refactor(cli): runner split into dependency groups; explicit request structs and params
- **Phase** 5 | **Lane** LC | **Effort** M | **Depends on** T-061, T-095
- **Findings** CLI-003, ARCH-013, CLI-019, CLI-020
- **Files** `internal/cli/{dependencies,deps,requests,chat_sources,chat_live,live_data,login,accounts,consume,record}.go`, tests
- **Steps**
  1. Pin: `chat --allow-send --history <tmpdb>` with a fake delivery seam asserting it is called.
  2. `deps.go`: `loginDeps`, `doctorDeps`, `chatDeps`, `dataDeps{openReader, openDelivery}`, `credentialDeps{defaultStore, namedStore}` embedded in runner (field promotion keeps `r.x` compiling).
  3. `credentialDeps.store(account)`; `applyStoredCredentials(ctx, cfg, account)`; keep only `validateAccount(name)`; delete `runner.account` (no mutation from the TUI reconnect path).
  4. Route `newAcknowledgedSender` via `openDelivery`, `runServiceChat`/`runConsume`/`runRecord` via `openReader`; delete `recordReader`.
  5. `requests.go`: `ReaderRequest{Account, Channels, ConfigPath, Transport, ConnectTimeout, AllowPartial}`, `DeliverySettings{Transport, Auth, SenderLogin, SharedChat, Rate, MinInterval, RequestTimeout, ConnectTimeout}`; `producerOptions.deliverySettings()`, `dataOptions.readerRequest(transport, partial)`; `newAcknowledgedSender` builds `DeliverySettings` explicitly with T-088 constants; an `invocation`/`streams` struct replaces 3 stream params; `browserLogin` struct with begin/awaitCallback/complete/save.
  6. CLI-019: explicit params instead of variadics (`runLiveChatSessionContext(ctx, cfg, opts, stdout, stderr)`, `runHistoryChat(ctx, cfg, path, allowSend bool, ...)`, `makeDataReader(ctx, ReaderRequest)`).
  7. ARCH-013: replace the concrete type assertion on an injected port with an `acknowledgedSender` capability interface; collapse the three wrappers into one `sendingSource`; `openRecorder()` shared by both chat paths.
- **Accept** `runner` <= 8 direct fields; no variadic used as optional flag.
- **Verify** `go test -race ./internal/cli`

#### T-127 - refactor(cli): command table; generated usage and completion; one parse helper (behavior: help streams)
- **Phase** 5 | **Lane** LC | **Effort** S | **Depends on** T-126
- **Findings** CLI-016, CLI-027
- **Files** `internal/cli/{commands,flags}.go`, `discovery.go` -> `version_cmd.go` + `completion_cmd.go`, command files, `CHANGELOG.md`
- **Steps** Pin: every dispatchable name appears in usage and bash/zsh/fish completion (fails today for `account`); every `--help` exits 0 with stdout non-empty and stderr empty (behaviour change). `command{names, synopsis, trackedStreams, run func(*runner, ctx, invocation) int}`, `(r *runner) commands()` (~13 rows); `RunContext` looks up, wraps streams, dispatches; usage and completion generated; Environment block stays const. `parseFlags(fs, args, stdout, stderr) (help bool, err error)` used by all commands; parse helpers return `(opts, err)` with `errHelp`; config path via `parseConfigPathFlag`. No framework.
- **Accept** tests pass; CHANGELOG notes help now goes to stdout everywhere.
- **Verify** `go test ./internal/cli -run 'Help|Usage|Completion'`

#### T-128 - refactor(cli): one channel-list flag and parser
- **Phase** 5 | **Lane** LC | **Effort** S | **Depends on** T-127, T-043, T-082
- **Findings** CLI-032
- **Files** `internal/cli/{flags,data_options,setup,produce}.go`, tests
- **Steps** Pin table over `a,b`, `#A`, ` b `, duplicates, `bad name!`, `''` through chat flags, data flags, setup wizard, JSONL producer. `channelListFlag{dst *[]string}` with `channelFlags` semantics replacing `channelFlags` and channel uses of `stringList`/`csvChannels`; `parseChannelList(values) ([]twitch.Channel, error)` for setup (re-prompt) and `validateProducerInput`; `addDataFlags` uses `addConfigFlag`.
- **Accept** one parser; pin table green.
- **Verify** `go test ./internal/cli -run 'Channel|Setup|Produce'`

#### T-129 - fix(cli): browser and device login share store/save/report steps (behavior: exit codes, logging)
- **Phase** 5 | **Lane** LC | **Effort** S | **Depends on** T-087, T-062
- **Findings** CLI-021
- **Files** `internal/cli/{login,login_device,dependencies}.go`, tests
- **Steps** Pin exit+stderr for store unavailable and save failure in both flows. Shared `prepareLoginStore(account)`, `saveLoginResult(ctx, store, result, clientID)`, `reportLoginFailure(...)`; local store failures exit 7 in both; logger to `deviceLoginAndSave` with `flow=device`; `newLoginContext(parent, timeout) = context.WithTimeout(parent, timeout)`; delete the AfterFunc; update `resetLoginTestHooks` remnants; pass ctx to `logger.Log`.
- **Accept** pins updated only in this behaviour commit.
- **Verify** `go test ./internal/cli -run Login`

#### T-130 - refactor(cli): process environment injected; tests parallel
- **Phase** 5 | **Lane** LC + LL | **Effort** M | **Depends on** T-061, T-011
- **Findings** TEST-008
- **Files** `internal/cli/{dependencies,chat_cmd,config_cmd,produce,live_data,setup,login,login_browser}.go`, `internal/config/{load,paths}.go`, `internal/storage/credential_file_store.go`, `internal/doctor/doctor.go`, cli tests, `tasks/todo.md` (mark line 3 partial -> done)
- **Steps** `environ func() []string` on runner (default `os.Environ`) replacing the 7 call sites; `lookupEnv` helper for BROWSER; pass `r.environ()` into doctor options; config/storage directories derive from the passed environ via `paths.Env` (needs-check: list `NewDefaultCredentialFileStore` callers); `writeStoredCredentialFixture` takes an explicit dir; migrate tests to set `r.environ` and add `t.Parallel`; remove env mutation from `TestMain`. Pin `TestConfigShowRedactsSecrets`, `TestDoctorEnvCredentialsTakePrecedenceOverStoredCredentials`.
- **Accept** `grep -c 't.Setenv' internal/cli/*_test.go` drops to near zero; `go test -race -count=3 ./internal/cli` stable.
- **Verify** `go test -race -count=3 ./internal/cli`

#### T-131 - refactor(cli): remove test-only exported Run and setupInput seam
- **Phase** 5 | **Lane** LC | **Effort** S | **Depends on** T-061, T-127
- **Findings** CLI-030
- **Files** `internal/cli/{commands,dependencies}.go`, `internal/cli/cli_testsupport_test.go`, `cmd/twi/main.go` (optional `run(ctx, args, signals) int`)
- **Steps** Rewrite the 57 test calls to `r.RunContext(context.Background(), args, stdin, &out, &err)` via `runCLI`; delete `Run`, `runner.Run`, `setupInput`; optionally extract main's signal choreography into `run`.
- **Accept** `grep -rn 'func Run(' internal/cli` empty.
- **Verify** `go test ./internal/cli ./cmd/twi`

#### T-132 - refactor: internal/bootstrap composition root; cli imports no adapters
- **Phase** 5 | **Lane** LC | **Effort** L | **Depends on** T-126, T-127, T-107, T-108, T-109, T-110, T-111, T-120, T-102
- **Findings** CLI-002, CLI-018
- **Files** `internal/bootstrap/{bootstrap,helix,irc,reader,producer,credentials,history}.go` (new), `internal/cli/{deps,compose_helix,compose_irc,live_data,eventsub_data,producer_bootstrap,boundary_test}.go`, `cmd/twi/main.go`, `docs/adr/0011-*.md`
- **Steps**
  1. `internal/cli/deps.go`: consumer-owned `Dependencies{OpenReader(ctx, ReaderRequest), OpenDelivery(ctx, DeliverySettings, creds), CredentialStores, Login, Doctor, Chat, History}`; `cli.New(deps)`.
  2. `bootstrap.Dependencies() cli.Dependencies`; move `compose_helix.go` -> `bootstrap/helix.go` (CLI-018: inline the 10 factories into `newLiveClientOptions` with one scope table comment; `newEmoteIndex` goes through `newHelixAdapter`; helix `NewChatAssetsClient`/`NewUsersClient` accept `helix.ClientConfig`), `compose_irc.go` -> `bootstrap/irc.go`, `makeDataReader` + `headlessIRCConfig` + `eventsub_data.go` -> `bootstrap/reader.go`, `newProducerDelivery`/`newAppProducerDelivery` -> `bootstrap/producer.go`, history store opening -> `bootstrap/history.go`; one commit each. bootstrap may import cli; cli never imports bootstrap.
  3. `main.go`: `cli.New(bootstrap.Dependencies()).RunContext(...)`.
  4. `internal/cli/boundary_test.go` (and archtest rule) forbidding `twitch/irc`, `twitch/helix`, `twitch/eventsub`, `storage`, `history/sqlite`; enable per adapter as moves land.
  5. Pin: `dependencies_test.go`, `send_transports_test.go`, `live_data_test.go`, `eventsub_data_test.go` unchanged except imports (moved with the code where they test bootstrap).
  6. ADR 0011 note: runner is the command adapter; bootstrap is the composition root.
- **Accept** `go list -deps ./internal/cli | grep -E 'twitch/(irc|helix|eventsub)$'` empty; cli package <= 4,000 lines.
- **Verify** `go test -race ./internal/bootstrap ./internal/cli ./cmd/twi && go test ./internal/archtest`

### Checkpoint C5 (hard)
- [ ] app imports no `history/sqlite`, `storage`, `twitch/irc|helix|eventsub`, `output`
- [ ] livechat, capture, chatservice, producer import no charm.land
- [ ] runtimeauth/runtimeapp import no helix
- [ ] cli imports no transport adapters
- [ ] one capture implementation; gap reasons typed
- [ ] full gates incl. race; release dry run

### Phase 6 - UI model decomposition

#### T-133 - refactor(app): mock chat is a Source; one program bootstrap (behavior: mock lifetime)
- **Phase** 6 | **Lane** LA | **Effort** M | **Depends on** T-055, T-095
- **Findings** SHELL-027, FEAT-016 (steps 4-5), FEAT-028 (step 3), SHELL-023 (programOptions part)
- **Files** `internal/app/{run,mock_source,model,update,chat_stream}.go`, tests
- **Steps** Extract `runShell(w, model, opts)` (FEAT-016 calls it `runProgram`) in `run.go`, used by live and mock paths; programOptions uses cfg or drops the unused parameter (`shell.go:491` origin). Lifetime fix for mock mode in its own commit with a test (A7). `mockChatSource` implements `livechat.Source` with an injected clock; delete mock fields, `mockIncomingMessageMsg` and its command from the model (keep `nextReveal` semantics). Pin with mock golden/splash and stale-tick tests; rewrite tests that use `mockIncomingMessageMsg` through the harness.
- **Accept** model has no mock-only fields; goldens identical.
- **Verify** `go test ./internal/app -run 'Mock|Splash|ViewGolden'`

#### T-134 - refactor(app): constructor invariants instead of nil fallbacks
- **Phase** 6 | **Lane** LA | **Effort** S | **Depends on** T-133
- **Findings** SHELL-018
- **Files** `internal/app/{model,request_context}.go`, `internal/app/helpers_test.go`
- **Steps** `newTestShellModel` in `helpers_test.go`; migrate the 5 struct literals; `lifetime = context.Background()` in `newShellModel`; `activeChannelState` value receiver with no fallback; delete the nil checks (`request_context.go:17-28`, former `shell.go:1730-1746, 2378-2387, 1188-1192, 2601-2605, 2627-2636, 2448-2451`).
- **Accept** `-race` green.
- **Verify** `go test -race ./internal/app`

#### T-135 - refactor(app): typed motion mode and avatar flag
- **Phase** 6 | **Lane** LA | **Effort** S | **Depends on** T-078, T-123
- **Findings** SHELL-017
- **Files** `internal/app/{model,frame_clock,render_options,composer,gradient,command_palette,splash,animated_text}.go`
- **Steps** `display.MotionMode` field; `splashDeadline`/`splashTaglineStep` take it; `animationOff()`/`animationReduced()` helpers; store the reveal Config; `showAvatars bool`.
- **Accept** status-line golden unchanged; `grep -n 'string(m.animationMode)' internal/app` empty.
- **Verify** `go test ./internal/app`

#### T-136 - refactor(app): paneGeometry replaces layout data clumps; one overlay click helper
- **Phase** 6 | **Lane** LA | **Effort** M | **Depends on** T-055
- **Findings** SHELL-013, SHELL-012
- **Files** `internal/app/{layout,pane_size,mouse}.go` and layout callers
- **Steps** Pin with pane_size, golden, screenshot tests. Rename `overlayPaneSize` to `paneGeometry`; `overlay paneGeometry` + `overlayKind`, `body paneGeometry` + `bodyTab`; simplify the used sum; add transition accessors, migrate callers (grep), delete accessors. Extract `overlayClickIndex(event, top, pane, selected, count) (index, inside, valid)`; each arm in `handleOverlayMouse` becomes three lines.
- **Accept** `shellLayout` <= 15 fields; goldens identical.
- **Verify** `go test ./internal/app -run 'Pane|Layout|Mouse|ViewGolden'`

#### T-137 - refactor(app): overlay registry with exactly one active overlay (then behavior: mouse capture)
- **Phase** 6 | **Lane** LA + LB | **Effort** L | **Depends on** T-136
- **Findings** SHELL-011, FEAT-001
- **Files** `internal/app/{overlay,overlay_registry,keyboard,mouse,paste,layout,shell_view,leader,command_palette,theme_settings,emote_picker,channel_picker,category_picker,inspect}.go`, `overlay_test.go`
- **Steps**
  1. Pin `TestOverlaysAreMutuallyExclusive` (table over the six openers, pairs A then B: only B open; theme reverts when theme was A) plus keymap_coverage, mouse, paste tests.
  2. `activeOverlay overlayKind`; `overlayOpen(k)`; `anyOverlayOpen` = `activeOverlay != overlayNone`; one commit sets both new field and old flags.
  3. `overlay_registry.go`: `overlayKind`, `openOverlay(kind)`, `closeOverlay(kind)` (per-kind reset incl. theme revert) replacing `closeOtherOverlays`.
  4. Delete the struct `open` fields and `inspectOpen`; reads compare `activeOverlay`; `command_palette.go:191` calls `toggleInspect`.
  5. `overlayPanel` interface `{kind, fullScreen, tallHeight, handleKey, handleRowClick, handlePaste, view}` and `overlayPanels` map; dispatch the 8 sites (keyboard, mouse, paste, layout, view, leader, palette, theme) through it; theme overlay is full-page.
  6. Behaviour commit: only `fullScreen` overlays swallow the mouse; fix the comment at `keyboard.go:16`; test wheel-scroll with the category picker open.
- **Accept** adding an overlay = its own file + one registry case (reviewer check); exclusivity test green.
- **Verify** `go test ./internal/app -run 'Overlay|Keymap|Mouse|Paste|ViewGolden'`

#### T-138 - refactor(app): channelState split into timeline, draft, send pipeline, identity, live status
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-055, T-028, T-045
- **Findings** SHELL-009
- **Files** `internal/app/{channel_state,chat_timeline,composer_draft,send_pipeline}.go` and writers in `chat_ingest.go`, `keyboard.go`, `composer_send.go`, `reveal.go`
- **Steps** Pin with existing tests + an activeOrder/activeMessages consistency test across enqueue, settle, clear, enqueue. Sub-structs `timeline chatTimeline`, `composer composerDraft`, `sending sendPipeline`, `self selfIdentity`, `broadcaster broadcasterRef`, `stream liveStatus`; keep `name`, `status`, `messageFilters`, `roster` top level. `chatTimeline` methods `clear`, `queueReveal`, `settleReveal`, `appendSettled`, `last(visible)`, `replyable(visible)`; `applyModeration` on `*channelState`.
- **Accept** only `chat_timeline.go` writes timeline fields (`grep -n 'timeline\.\(messages\|activeOrder\|activeMessages\) *=' internal/app/*.go`); `channelState` <= 10 fields.
- **Verify** `go test -race ./internal/app`

#### T-139 - refactor(app): timeline service owns ingest, reveal and moderation rules
- **Phase** 6 | **Lane** LB + LA | **Effort** L | **Depends on** T-138, T-124
- **Findings** SHELL-010
- **Files** `internal/app/timeline/{timeline.go,ingest.go,moderation.go,timeline_test.go}` (new), `internal/app/{chat_ingest,roster,reveal}.go`
- **Steps** Pin with Moderation/Ingest/Reveal/UserState tests. `chatterRoster.observeSelf` (does not increment Messages); delete the decrement; roster test. `timeline.Service` with `Ingest(msg, view) Result`, `AdvanceReveals`, `ApplyModeration`, `ApplyUserState`; `view{RowCount, ContentWidth, RenderRows}` implemented by the shell. Shell keeps `tea.Cmd` creation. Package imports no bubbletea.
- **Accept** `go list -deps ./internal/app/timeline | grep charm.land/bubbletea` empty.
- **Verify** `go test ./internal/app/... -run 'Moderation|Ingest|Reveal|UserState|Timeline'`

#### T-140 - refactor(app): one filter-list engine for all pickers (then behavior: selection rule)
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-137, T-059
- **Findings** FEAT-002, FEAT-003, FEAT-004
- **Files** `internal/app/{filter_list,filter_list_view,command_palette,emote_picker,channel_picker,category_picker,theme_settings,overlay,components,paste}.go`, picker tests
- **Steps** Pin each picker's output (empty list, height 1, scrolled selection). `filter_list_view.go`: `listWindowStart` (was `paletteWindowStart`), `pickerWindow`, `filterListLines(header, labels, selected, width, height, empty)`; rewrite the four `*PickerLines`; return the empty-row index instead of matching "no matches"; theme picker uses `pickerSelectedPrefix` and `listWindowStart`. `filterListEffect{handled, queryChanged}` returned by `handleFilterListKey`; category picker: esc/enter then `if eff.queryChanged { return m, m.debounceCategorySearch() }`; palette/emote re-filter only on `queryChanged` (drop the second filter at `command_palette.go:164`). Behaviour commit: one rule (query edit -> selected=0, count change clamps) via `filterList.apply(eff, count)`; every `commit*Selection` indexes the drawn row; rewrite `TestChannelPickerLeavesAnOutOfRangeSelectionAlone`; `paste.go` uses insert+apply.
- **Accept** pins unchanged until the behaviour commit.
- **Verify** `go test ./internal/app -run 'CategoryPicker|CommandPalette|EmotePicker|ChannelPicker|FilterList|ThemeSettings'`

#### T-141 - fix(app): picker headers keep the query; consistent list keys (behavior)
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-140, T-028
- **Findings** FEAT-005, FEAT-024
- **Files** `internal/app/{channel_picker,category_picker,filter_list,theme_settings,stream_info_state,sidebar,keymap}.go`, `keymap_coverage_test.go`
- **Steps** Tests: channel header contains the query while loading and on error; category picker shows a hint for an empty query. Header always ` <Prompt>: <query>`; status in a muted first list row; category errors through `helixUserMessage` (T-059); empty channel list + empty query: `  no open or followed channels - type a name`; consider resetting `followedChannelsRequested` on error. FEAT-024: `handleFilterListKey` gains shift+tab, home/end, pgup/pgdn (pageSize arg); reuse for theme picker and stream-info field selection; editors use `lineEditor` keys (ctrl+h); `keyBinding.Context` + contextual footer; extend the coverage test.
- **Accept** tests pass.
- **Verify** `go test ./internal/app -run 'Picker|Keymap|StreamInfo'`

#### T-142 - refactor(app): one set of styled-text primitives
- **Phase** 6 | **Lane** LB | **Effort** S | **Depends on** T-077
- **Findings** FEAT-007
- **Files** `internal/app/{components,pane,splash,animated_text,composer,mention_autocomplete}.go`
- **Steps** One smell per commit, goldens as net: `paneStyledText` -> `styledText` in components.go, delete `splashStyledLine`; keep `backgroundSpaces`, delete `composerSurfaceSpaces` and `composerBackgroundLine`; replace `composerSegment` with `run`, add `renderRunsUnpadded` used by `renderRuns`; composer segment funcs return `[]run`.
- **Accept** goldens identical.
- **Verify** `go test ./internal/app -run 'Composer|Splash|Pane|ViewGolden'`

#### T-143 - refactor(render): stylesheet from tokens; Settings vs MessageContext; helper dedupe; no hidden clock
- **Phase** 6 | **Lane** LH + LA | **Effort** M | **Depends on** T-064, T-084
- **Findings** UI-019, UI-005, UI-020, UI-026
- **Files** `internal/render/{styles,options,author,prefix,assets,badges}.go`, `internal/app/chat_row_cache.go`, tests
- **Steps**
  1. UI-005: `render.Settings{Width, Palette, Assets, Layout, Badges, FullUsername, HighlightEmotes, Tokens}`, `MessageContext{ContinuesGroup, Meta}`, `Options{Settings; MessageContext}`; edit the two composite literals (`render/message.go:79` origin, `layout_test.go:270`); delete `chatRenderParams`; cache compares `params != opts.Settings`; reflection test that changing each Settings field clears the cache.
  2. UI-019: `styleSheet` + `newStyleSheet(tokens, palette, highlight)` byte-identical; built once in `Rows` after `normalized()`; `badgeStyles` uses `theme.Kind`; delete `palette*` accessors; zero `Tokens` means compute `theme.For`.
  3. UI-020: `withEmoteDefaults(ref, id)`; `badgeName(base, badge, versionFits)`; deleting the non-WithColor variants happens in T-157 once colours are computed once.
  4. UI-026: pin today's output with zero Now; delete the `time.Now` fallback; `authorMetaFragments` omits ages when Now is zero; fix the field comment.
- **Accept** `rows.golden` byte-identical.
- **Verify** `go test ./internal/render/... ./internal/app`

#### T-144 - refactor(app): preferences saved asynchronously off Update (behavior)
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-121
- **Findings** FEAT-013
- **Files** `internal/app/{preferences,display_toggles,theme_settings}.go` (new `preferences.go`), cli adapter implementing the `PreferencesStore` port, tests
- **Steps** Keep persistence tests green (temp-dir config). `PreferencesStore` port (cli implements load-merge-`WriteNonSecretFile`); `preferencesSavedMsg{seq uint64; label string; err error}`; `prefsSeq` field; `savePreferencesCmd(label, prefs) tea.Cmd`; writes serialized by a mutex in the adapter; apply feedback only when `msg.seq == m.prefsSeq`. `handleDisplayToggleKey` returns `(bool, tea.Cmd)`; delete the dead nil branch; `persistSelectedTheme` closes optimistically and reports errors via the notice (T-145). Test: read-only config dir gives a non-nil cmd from Update and the error arrives via the msg.
- **Accept** no file I/O inside Update (`grep -n 'WriteNonSecretFile' internal/app` empty).
- **Verify** `go test ./internal/app -run 'Theme|Toggle|Preference'`

#### T-145 - refactor(app): status notices separate from composer send state
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-144
- **Findings** FEAT-014
- **Files** `internal/app/{status_notice,clip,display_toggles,composer_send,composer,status_line}.go`, tests
- **Steps** `noticeKind` (info, progress, success, error), `statusNotice{kind, text, at}`; `m.notice` (global) and `channelState.notice` (clip); move clip, toggle, preference-save, no-channel and capped feedback to notices; `sendState`/`sendFeedback` only for `queuedComposerSend`; render in the status line expiring by frame clock; update `clip_test`, `display_toggles_test` assertions (behaviour of where text appears; flag in commit).
- **Accept** `grep -n 'sendFeedback' internal/app/*.go | grep -v composer_send` empty.
- **Verify** `go test ./internal/app -run 'Clip|Toggle|Notice|Composer|ViewGolden'`

#### T-146 - refactor(app): composer command table; send path cleanup
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-145, T-138
- **Findings** FEAT-025, FEAT-026
- **Files** `internal/app/{composer_commands,clip_command,clip,composer_send,composer_queue,channel_state,inspect}.go`, tests
- **Steps** Pin with clip_test and composer_send_test. Ordered `composerCommand{match, run}` slice looped before `/me` (keep the empty-channels guard order); `clip_command.go` (pure parse/format + tests) separate from `clip.go` (cmd/apply); compute `rangeLabel` once. FEAT-026: `channelState.findMessage(id)` used in both places; `const defaultSelfColor` shared with the mock seed; `queueComposerSend` value receiver; move `failWith`/`drainUnsentComposerSends`/`restoreComposerText` to `composer_queue.go`. Product decision (selection vs reply target) recorded as an open question, not implemented.
- **Accept** `queueComposerSend` <= 60 lines.
- **Verify** `go test ./internal/app -run 'Clip|Composer|Send'`

#### T-147 - refactor(app): command palette driven by a command registry
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-140, T-058
- **Findings** FEAT-010
- **Files** `internal/app/{command_registry,command_palette,keymap}.go`, tests
- **Steps** Pin `TestPaletteShortcutsAreDocumented` (every static shortcut in `documentedKeys()` or an exemption list). `run func(*shellModel) tea.Cmd` on `commandPaletteCommand`; package-level `staticPaletteCommands`; `closeChannel` adapter assigns `*m = next`; optional `keyBinding.Action`; replace the 30-case switch with `command.run(&m)`; decide on clear-local confirmation (record); compute the visible list once per key and once per view.
- **Accept** switch deleted.
- **Verify** `go test ./internal/app -run 'Palette|Keymap'`

#### T-148 - refactor(app): audience and filter domain logic out of view code; activityLog type
- **Phase** 6 | **Lane** LB | **Effort** M | **Depends on** T-085, T-139
- **Findings** FEAT-019 (steps 3-4)
- **Files** `internal/app/{activity,roster,message_filter,message_filter_ui}.go`, `internal/app/timeline/*` (predicates)
- **Steps** Extract `activityLog` from shellModel in `activity.go`; move roster and filter predicates next to the timeline (UI-free); keep UI defs in `message_filter_ui.go`.
- **Accept** predicates import no lipgloss.
- **Verify** `go test ./internal/app/... -run 'Roster|Filter|Activity'`

#### T-149 - refactor(app): sub-models own update and view; shellModel <= 15 fields
- **Phase** 6 | **Lane** LA + LB | **Effort** XL (one sub-model per PR, listed as steps) | **Depends on** T-137, T-138, T-145, T-150, T-151, T-120, T-121
- **Findings** SHELL-001, ARCH-004
- **Files** `internal/app/{view_env,model,status_bar,stream_markers,overlay_registry,composer_model,chat_pane}.go`, `internal/app/{markers,streaminfo,themesettings,palette,pickers}/`
- **Steps** (each step one PR, pinned by goldens and bench budgets in `docs/tui-performance.md`)
  1. `viewEnv` (read-only tokens, palette, layout, now, frameElapsed, motion, focus, overlayOpen) in `view_env.go`; `shellEnv` (channels, services, lifetime, logger, clock).
  2. Components with `update(msg, *shellEnv) (bool, tea.Cmd)` and `view(viewEnv) string` in order: `statusBar`, markers tab, stream info tab, overlay stack, `composerModel`, `chatPane`.
  3. Feature packages: `internal/app/markers`, `streaminfo` (+ category picker), `themesettings`, `palette` (emits intents), `pickers` (channel/emote/mention); each with a concrete Model `Update(msg, Env) (Model, tea.Cmd, bool)` and `View(w, h, palette)`; archtest rule: sub-packages never import `internal/app`.
  4. Root keeps width/height, focus, activeTab, components, env and routing.
  5. Stop at <= 15 root fields and <= 120 methods; no feature cases left in `updateAsyncResults`.
- **Accept** budgets.json: `type-fields:internal/app.shellModel <= 15`, `type-methods <= 120`; a test edit means a behaviour change and goes in its own commit.
- **Verify** `go test ./internal/app/... && go test ./internal/archtest && GOMAXPROCS=2 go test -run '^$' -bench BenchmarkTUIWorkload -benchmem -count 5 ./internal/app`

#### T-150 - refactor(app): flat router; pointer handlers; one post-route step
- **Phase** 6 | **Lane** LA | **Effort** M | **Depends on** T-055, T-137
- **Findings** SHELL-021
- **Files** `internal/app/update.go` + feature files
- **Steps** Standardize on `func (m *shellModel) onX(msg) tea.Cmd`; convert value-returning appliers to pointer mutators; stream-status arm to `stream_status.go`; `route` in `update.go` is a flat dispatch switch (later iterating components); `clampScroll` and asset commands run once at the end of route.
- **Accept** full app suite green; no behaviour change.
- **Verify** `go test -race ./internal/app`

#### T-151 - refactor(app): status bar as pure render of a snapshot
- **Phase** 6 | **Lane** LA | **Effort** S | **Depends on** T-055, T-026, T-145
- **Findings** SHELL-022
- **Files** `internal/app/status_line.go`, `internal/app/testdata/status_line/*`, tests
- **Steps** Goldens across 10 widths and several states in `testdata/status_line`; `statusSnapshot` + `m.statusSnapshot()`; pure `renderStatusBar(snapshot, width, tokens)` with segment builders.
- **Accept** goldens byte-identical; every func <= 60 lines.
- **Verify** `go test ./internal/app -run StatusLine`

### Checkpoint C6 (hard)
- [ ] `shellModel` <= 15 fields, <= 120 methods (budgets.json)
- [ ] overlays via registry; channelState split
- [ ] goldens identical except `behavior` commits
- [ ] release dry run green


### Phase 7 - Performance

Every task: baseline with `GOMAXPROCS=2 go test -run '^$' -bench <bench> -benchmem -count 5`, change, re-run, `benchstat old new` in the PR body, record in `docs/tui-performance.md` or `docs/history-performance.md`. Goldens must stay byte-identical.

#### T-152 - perf(app): row blocks point at retained messages instead of copying them
- **Phase** 7 | **Lane** LA | **Effort** M | **Depends on** T-054
- **Findings** UI-031, PERF-005
- **Files** `internal/app/{chat_blocks,chat_grouping,chat_row_paint,mouse}.go`, `message_group_test.go`, `display_toggles_test.go`, `visual_polish_test.go`
- **Steps** Baseline `BenchmarkView`, `BenchmarkMaxScrollOffset` (`render_bench_test.go:47,62`). `chatRowBlock.message *twitch.ChatMessage` (`&active.messages[i]`; animating: copy map values into a local slice, then take addresses); update the 7 non-test uses and the literals in the three test files; hoist `now` and state out of the loop (`authorMetaAt(state, now, msg)`); `chatRowCount` gets a count-only walk; pin `chatRowCount == len(chatRows)` across filters, grouped layout and reveals. Optional scratch backing slice on the shared `*chatRowCache`.
- **Accept** busy-one B/op drops; goldens identical.
- **Verify** `go test ./internal/app && GOMAXPROCS=2 go test -run '^$' -bench 'BenchmarkView|BenchmarkMaxScrollOffset|BenchmarkTUIWorkload' -benchmem -count 5 ./internal/app`

#### T-153 - perf(app): row cache keyed by time-relative text, not the minute; per-channel cache
- **Phase** 7 | **Lane** LA + LH | **Effort** M | **Depends on** T-152, T-064
- **Findings** UI-004, PERF-006
- **Files** `internal/render/timestamp.go`, `internal/app/{chat_row_cache,chat_blocks,channel_state}.go`, `perf_budget_test.go`
- **Steps** Enable `TestMinuteBoundaryDoesNotRerenderOldMessages` (test-only miss counter; 500 messages > 1h old; advance 61s; 0 misses; a 2-minute-old message misses once). Choose one keying (both lanes agree on the effect): `render.TimeDependentKey(msg, meta) string` = rendered timestamp text + meta duration texts (PERF-006), which subsumes the CacheEpoch idea (UI-004). Replace the meta field in `chatRowCacheEntry` with `authorMetaKey{Role, SubscribedMonths, FollowKnown, timeText}`. Move the cache into `channelState` (one per channel); delete dropped IDs inside `trimScrollback`; clear on chat-cleared; remove `chatRowCacheLimit`. Non-zero clock for the key before the first frame. `BenchmarkMinuteBoundaryFrame` <= 2x a normal frame.
- **Accept** budget test passes.
- **Verify** `go test ./internal/app -run MinuteBoundary && go test -run '^$' -bench MinuteBoundary -benchmem ./internal/app`

#### T-154 - perf(app): incremental chat viewport; ingestion independent of backlog
- **Phase** 7 | **Lane** LA | **Effort** L | **Depends on** T-152, T-153, T-138
- **Findings** PERF-003 (steps 3-8), SHELL-014 (steps 2, 4, 5)
- **Files** `internal/app/chat_viewport.go` (new), `chat_blocks.go`, `channel_state.go`, `chat_timeline.go`, `scroll.go`, `update.go`, `perf_budget_test.go`
- **Steps** Enable `TestIngestAllocsIndependentOfBacklog` (Update+View allocs with scrollOffset>0 at backlog 200 vs 2000; ratio < 1.5). `chatViewport` per channel (pointer): `blocks`, `totalRows`, `key{width, params, filters, metaBucket}`, `dirty`; `Append`, `TrimHead`, `MarkChanged`, `Invalidate`, `TotalRows`, `Window`. Notify from trimScrollback, appendStaticMessage, markMessageDeleted, removeLocalEcho, chat-cleared; width/filter/toggle/theme changes Invalidate. `chatRowCount` -> `TotalRows()`; `visibleChatRows` -> `Window`. Timeline version counter memoizes `chatRowCount`. `clampScroll` once at the end of route (T-150). Keep `visibleChatRowBlocks` as test reference (`TestViewportMatchesFullRebuild`, randomized) until deleted. Later the viewport subscribes to timeline events (T-139).
- **Accept** budget test passes; >= 3x fewer allocs/op on busy-one; goldens identical.
- **Verify** `go test -race ./internal/app && GOMAXPROCS=2 go test -run '^$' -bench BenchmarkTUIWorkload -benchmem -count 5 ./internal/app`

#### T-155 - perf(app): batch chat messages per Update
- **Phase** 7 | **Lane** LA | **Effort** M | **Depends on** T-154
- **Findings** PERF-004
- **Files** `internal/app/{chat_stream,update}.go`, tests, `docs/tui-performance.md`
- **Steps** Pin: a 64-message `chatClientMessageBatchMsg` yields the same state as 64 single Updates (messages, unread, scrollOffset, activity, reveal queue). `receiveBatch[T](ch, max=64, wrap)` blocks for the first value then drains non-blocking; `updateChatStream` ingests all, then `clampScroll` and asset commands once, re-arms once; keep the single-message path for mock and tests. `BenchmarkTUIWorkload/busy-many-batched`; run `scripts/profile-tui.py --check`.
- **Accept** pin passes; frames/s recorded.
- **Verify** `go test ./internal/app -run Batch && python3 scripts/profile-tui.py --check`

#### T-156 - perf(app): animation-off renders each message once
- **Phase** 7 | **Lane** LA | **Effort** S | **Depends on** T-153, T-124
- **Findings** PERF-007
- **Files** `internal/app/{chat_ingest,reveal,chat_row_cache}.go`, `internal/reveal/reveal.go`, `perf_budget_test.go`
- **Steps** Enable `TestAnimationOffRendersOnce` (seam `var renderRows = render.Rows` + miss counter). `enqueueMessage`: if motion off, `appendStaticMessage(message, false)` and return. `chatRowCache.seed(message, continuesGroup, key, params, rows)` from `completeReveals` when options match (assert equality in a test). `reveal.newSequence` skips unit computation in off mode via a `complete` flag honoured by `Done()`.
- **Accept** budget test passes.
- **Verify** `go test ./internal/app ./internal/reveal -run 'AnimationOff|Reveal'`

#### T-157 - perf(app): identity colours and theme tokens computed once
- **Phase** 7 | **Lane** LA + LH | **Effort** S | **Depends on** T-152, T-055
- **Findings** UI-009, PERF-009, UI-008, PERF-010
- **Files** `internal/app/{active_theme,components,pane,theme_settings,overlay,model,chat_row_paint,chat_row_cache}.go`, `internal/render/layout.go`
- **Steps** `activeTheme{palette, tokens, rails}` built only by `newActiveTheme(p)`; replace the 5 assignment sites (former `shell.go:515`, `theme_settings.go:43,71,109`, `overlay.go:49`) via `setTheme`; `tokens()` returns the field; `canvasBackground()` returns `tokens().Canvas`; precompute fixed 8-step rail gradients; test `m.theme.tokens == theme.For(p)` after apply/preview/cancel/close. Per-block `background`, `rail`, `authorColor` computed once in `styleChatRowWindow`; group header uses the *WithColor variants once; `identityColors` map on the shared cache (cap 4,096, cleared on palette change); animating rail gradient once per View; render computes highlights once per `Rows` call. Then (UI-020 follow-up) delete the non-WithColor render variants.
- **Accept** `BenchmarkIdentityColor`, `BenchmarkView` improve; goldens identical.
- **Verify** `go test ./internal/app ./internal/render && go test -run '^$' -bench 'View|IdentityColor' -benchmem -count 5 ./internal/app ./internal/theme`

#### T-158 - perf(app): cache styled row strings; measure row width once
- **Phase** 7 | **Lane** LA + LH | **Effort** M | **Depends on** T-157, T-153, T-045
- **Findings** UI-010, PERF-012
- **Files** `internal/app/{chat_row_cache,chat_row_paint}.go`, `internal/render/{fragment,wrap}.go`, `perf_budget_test.go`
- **Steps** Golden on `messageRowString` (first/middle/last row; animating; notice; widths 10, 20, 60). `w := row.Width()` once in `terminalRowString`. `styled map[styledRowKey]string` (or slice + key) on `chatRowCacheEntry`, key `{row, rowWidth, background, rail, gutter, groupEnd}`; filled for non-animating blocks with an ID; animating blocks bypass. No global style memo in render. Optional unexported `Row.width` set by wrap only if the profile still demands it (grep direct Fragments writes first). Enable `TestViewAllocBudget` (post-fix baseline x2).
- **Accept** budget test passes; goldens identical.
- **Verify** `go test ./internal/app ./internal/render && go test -run '^$' -bench View -benchmem -count 5 ./internal/app`

#### T-159 - perf(app): adaptive frame interval
- **Phase** 7 | **Lane** LA | **Effort** M | **Depends on** T-123, T-135
- **Findings** UI-007
- **Files** `internal/app/frame_clock.go`, `internal/animation/text.go` (export `Step`), `internal/app/{gradient,status_metrics}.go`, tests
- **Steps** `frameInterval()`: 45 ms for the palette typewriter mid-reveal; text-effect step for splash/empty state; gradient period (200/400 ms) otherwise; none for motion off. `scheduleFrameTick` uses it and re-arms per FrameMsg; check FPS sampling and `sampleResourceUsage` at 200 ms cadence; tests per case; re-run `profile-tui.py` and record quiet-many.
- **Accept** quiet-many <= 3 ms/op.
- **Verify** `go test ./internal/app -run Frame && python3 scripts/profile-tui.py --check`

#### T-160 - fix(app): sidebar renders only the visible window and keeps the selection visible (behavior)
- **Phase** 7 | **Lane** LA | **Effort** S | **Depends on** T-055
- **Findings** PERF-011
- **Files** `internal/app/{sidebar_view,status_line,mouse}.go`, tests
- **Steps** Failing test: 100 channels, `sidebarSelected=80` renders the channel80 label. `sidebarWindowStart(total, height, selected)` like `chatWindowStart`; style only the window; `len(m.channels.order)` instead of `len(channelNames())` at former `shell.go:888,1236` after checking `channelNames` does not filter nil states; mirror the window in `sidebarRowAtMouse`.
- **Accept** test passes; quiet-many re-measured.
- **Verify** `go test ./internal/app -run Sidebar`

#### T-161 - perf(app): message traits classified at ingest; RawTags retention measured
- **Phase** 7 | **Lane** LB | **Effort** M | **Depends on** T-154, T-148
- **Findings** PERF-018, PERF-022
- **Files** `internal/app/{message_filter,chat_timeline,inspect}.go`, `internal/app/timeline/*`, `message_filter_test.go`, `workload_bench_test.go`
- **Steps** `messageTraits uint8` + `classifyMessage(msg, mentionTarget)` at ingest, stored beside the message; `matches` becomes a bit test; recompute traits only when `mentionLogin` changes; rewrite filter tests against `classifyMessage` + `matches`. PERF-022 (needs-check): `BenchmarkTUIRetainedMemory` variant with 20 realistic tags; act only if the per-channel delta > 25% (then side map trimmed with scrollback, product sign-off for inspect on old messages).
- **Accept** filter tests pass; measurement recorded.
- **Verify** `go test ./internal/app/... -run Filter && go test -run '^$' -bench Retained -benchmem ./internal/app`

#### T-162 - perf(app): status metrics without O(window) trims, stop-the-world reads or wall clock; free debug path
- **Phase** 7 | **Lane** LB | **Effort** S | **Depends on** T-055
- **Findings** PERF-023, PERF-024, FEAT-022, PERF-019
- **Files** `internal/app/{status_metrics,splash,animated_text,paste,model,debug}.go`, tests
- **Steps** FEAT-022: `shellModel.now()` = lastFrameAt, else injected clock, else `time.Now`; `splashActive` uses it; `splashViewAt(m.now())`; `recordChatBytes(message, at)`; clock-driven splash expiry test. PERF-023: `rateWindow{buckets [5]int; stamps [5]int64}` with Add/Sum (1s buckets) + table test (accumulate, expire, long gap). PERF-024: `runtime/metrics` sample `/memory/classes/heap/objects:bytes` at the same cadence; update the comment at `status_metrics.go:113-123`; test `memoryMB > 0`. PERF-019: `if !m.debugLogger.Enabled() { return }` at the top of `debugChatMessage`/`debugConnectionState`; `AllocsPerRun == 0` with a disabled logger.
- **Accept** tests pass.
- **Verify** `go test ./internal/app -run 'Status|Splash|Debug|Rate'`

#### T-163 - perf(render): cheaper cache-miss path; emoji classified once
- **Phase** 7 | **Lane** LH | **Effort** M | **Depends on** T-064, T-044, T-077, T-009
- **Findings** PERF-029, UI-016
- **Files** `internal/render/{text,wrap,body,fragment}.go`, `internal/emoji/emoji.go`, benchmarks
- **Steps** Benchmarks first (`BenchmarkRows*`). `emoji.Classify(cluster) (id, ok)` with `IsCluster`/`AssetID` as wrappers; `splitTextFragments` calls it once and uses `emojiAssetRefWithID`; iterate with `uniseg.FirstGraphemeClusterInString` (or `termtext.Clusters`) keeping prev and a lookahead for mentions; capacity from `utf8.RuneCountInString`; segment once in `Rows` and pass clusters down; accumulate runs in a `strings.Builder`, append once per style change or row break. Merge only if benchmarks win.
- **Accept** goldens byte-identical; allocs/op lower.
- **Verify** `go test ./internal/render ./internal/emoji && go test -run '^$' -bench Rows -benchmem -count 5 ./internal/render`

#### T-164 - perf(app): compute visible lists once per View
- **Phase** 7 | **Lane** LB | **Effort** S | **Depends on** T-147, T-140
- **Findings** FEAT-020
- **Files** `internal/app/{view_bench_test,roster,mention_autocomplete,command_palette,channel_picker,inspect}.go`
- **Steps** `view_bench_test.go`: `BenchmarkComposerViewWithMentions` (4,096 roster), `BenchmarkCommandPaletteView`, `BenchmarkChannelPickerView`, `BenchmarkInspectView`. If significant: bounded top-k completions or a `(prefix, version)` cache; visible lists once per View; redact once per value.
- **Accept** benchmarks recorded; changes only where they win.
- **Verify** `go test -run '^$' -bench 'ComposerView|PaletteView|PickerView|InspectView' -benchmem ./internal/app`

### Phase 8 - Accessibility, UX, site, docs

#### T-165 - fix(theme): readable text tokens across all presets (behavior: colours)
- **Phase** 8 | **Lane** LH + LA | **Effort** M | **Depends on** T-143, T-009
- **Findings** UI-011, UI-012, UI-013, UI-014
- **Files** `internal/theme/{tokens,palette,contrast_test}.go`, `internal/render/styles.go`, `internal/app/{status_line,components,theme_settings}.go`, `CHANGELOG.md`
- **Steps**
  1. `readableTint(base, toward string, against []string, min float64) string` (step Mix by k/10 until min; else toward; invalid hex returns base); export `theme.Contrast`.
  2. UI-011: `MutedText = readableTint(Muted, Foreground, {Background, Surface}, 4.5)`; render uses it for timestamp/deleted/reply/meta.
  3. UI-012: `HintText = readableTint(Muted, Foreground, {Surface, Background}, 4.5)`; Faint raised to 3:1 on Surface; switch status-line text sites to HintText; keep separators on Faint; fix the token doc (`tokens.go:51-53`).
  4. UI-013: `EmoteChip`, `EmoteOnChip`, `EmojiChip`, `SuccessText`, `WarningText`; fix the comment at `message.go:99-102` (now `options.go`).
  5. UI-014: `For` computes `accentWash` and `onAccent` once; SoftBadge foreground readable per Kind; `SelectionText` used in components and theme settings.
  6. `TestEveryRenderedPairIsReadable` across presets and fragment kinds; empty the `knownLow` list from T-009. Passing presets keep exact colours; regenerate goldens deliberately; CHANGELOG.
- **Accept** contrast matrix passes for all 57 presets.
- **Verify** `go test ./internal/theme ./internal/render ./internal/app`

#### T-166 - fix(app): non-colour focus cue, no decorative status colours, goroutine panic recovery; NO_COLOR check (behavior)
- **Phase** 8 | **Lane** LB | **Effort** S | **Depends on** T-165, T-095
- **Findings** FEAT-021, FEAT-028 (steps 1, 2, 4)
- **Files** pane/overlay spec sites (`emote_picker.go:77-79`, `category_picker.go:192-194`, `inspect.go:26-28`, `channel_picker.go:219-221`, `stream_info_view.go`, `stream_markers.go`, `theme_settings.go:148`, `splash_chat.go:26-28`, `pane.go:84-96`), `internal/theme/tokens.go`, `internal/app/composer.go`, `internal/livechat/history_source.go`, `docs/ui-v2-validation.md`
- **Steps** Frames use `Accent` or a new decorative token; `paneIcon(kind)` behind a flag with narrow-glyph fallback; non-colour focus cue (`▌` vs `│`); recover wrapper in app/livechat-owned goroutines emitting ConnectionFailed and logging. Needs-check (manual): `NO_COLOR=1 twi chat --mock` in a PTY, record OSC 11 emission/reset and emoji icon widths in `docs/ui-v2-validation.md`.
- **Accept** goldens updated in one flagged commit; validation doc updated.
- **Verify** `go test ./internal/app ./internal/livechat/... && python3 scripts/test-tui-pty.py` (needs-check script arguments)

#### T-167 - decision: reduced-motion semantics (behavior if accepted)
- **Phase** 8 | **Lane** LH | **Effort** S | **Depends on** T-159
- **Findings** UI-024
- **Files** `internal/animation/text.go`, `internal/app/gradient.go`, `docs/architecture.md`, settings help
- **Steps** Get the product decision (open question in section 7.5). If accepted: reduced and not typewriter returns `staticTextCells`, `TextDone` true for those effects; `gradientPhase` returns 0 for reduced; docs and help updated; tests: frames at 0 and 10s identical; rail colour stable. If rejected: document the current meaning and close.
- **Accept** decision recorded in `docs/architecture.md`.
- **Verify** `go test ./internal/animation ./internal/app -run 'Reduced|Gradient'`

#### T-168 - fix(render/app): narrow-width fallback, tab-bar sanitizer, stale comments
- **Phase** 8 | **Lane** LH + LA | **Effort** M | **Depends on** T-064, T-077
- **Findings** UI-023, UI-018, UI-022
- **Files** `internal/render/{rows,fragment}.go`, `internal/app/{chat_row_paint,tabs}.go`, `internal/textsafe/textsafe.go`, `internal/theme/{presets,tokens}.go`, `internal/animation/doc.go`, `internal/reveal/doc.go`
- **Steps** UI-023: characterization `Row.Width() <= Width` for 8..30 across layouts and app content widths 1..12; export `render.MinimumWidth`; app shows a "too narrow" line below it; fragment-aware `Row.Truncate` only if overflow happens at >= 8. UI-018: `sanitizeTabBarValue` = `textsafe.Display(strings.TrimSpace(v))` (or `DisplayMarked`); tabs test with RLO and ESC; render test that ESC/RLO rows have `Row.Width()` equal to printed width. UI-022: render test of outer Background over two inner styled spans cited in `fragment.go:138-151`; fix `presets.go:33-34`, `tokens.go:116-117`, the image wording, `message.go:834-837` origin, merge `reveal.go:1-11` into doc.go.
- **Accept** tests pass.
- **Verify** `go test ./internal/render ./internal/app ./internal/textsafe`

#### T-169 - docs(site): content matches the code; drift test
- **Phase** 8 | **Lane** LI | **Effort** S | **Depends on** T-073, T-147
- **Findings** TEST-021
- **Files** `site/index.html`, `internal/app/site_drift_test.go` (new)
- **Steps** Fix copy: 57 themes; `K` inspect, `i` write, `r` reply; missing keys added. `site_drift_test.go`: every keyrow `kbd` (normalized) is in `keyBindings`; heading number == `len(theme.PresetNames())`; swatch hex values match their presets (needs-check field order). Replace release cards with a CHANGELOG link or generate them.
- **Accept** drift test passes.
- **Verify** `go test ./internal/app -run SiteDrift`

#### T-170 - fix(site): keyboard focus, skip link, mobile nav, contrast, semantics, motion
- **Phase** 8 | **Lane** LI | **Effort** M | **Depends on** T-073
- **Findings** TEST-023, TEST-024, TEST-025
- **Files** `site/index.html`, `site/styles.css`, `site/walkthrough.js`
- **Steps** TEST-023: `:focus-visible` label rules for s1-s4 and global link/button outlines; `role=radiogroup` + `aria-label=Screenshot` (no fieldset); skip link to `#main`; horizontally scrollable mobile nav; `aria-current`/`aria-pressed` set in JS. TEST-024: solid `--brand` CTA (4.64:1 dark, 5.69:1 light) or gradient ending at `#c2410c` (needs-check with design owner); light mode `--green: #15803d`, `--accent: #c2410c`; `--tw-dim: #959cb5`; ratios in a CSS comment. TEST-025: `aria-hidden` emoji spans; `<pre class=code><code>`; reduced-motion block resets scroll-behavior, transitions, hover transforms; fix the wrong comment.
- **Accept** tab through at 320px and 1440px; axe (if available) clean for these rules.
- **Verify** `scripts/build-site.sh && python3 scripts/check-site.py site/index.html`

#### T-171 - fix(site): image dimensions, lazy hidden tabs, sharing card; walkthrough script smells
- **Phase** 8 | **Lane** LI | **Effort** S | **Depends on** T-073
- **Findings** TEST-026, TEST-028
- **Files** `site/index.html`, `site/walkthrough.js`, `docs/assets/twi-card.png` (new)
- **Steps** width/height on every img; `loading=lazy` on tabs 2-4; 1200x630 PNG card, absolute `og:image`, `og:url`, canonical link. Walkthrough: `userPaused` flag (not button text), inline the single-pass loop, `clock(minute)` helper with `padStart`, update the note when paused off-screen.
- **Accept** check-site passes.
- **Verify** `python3 scripts/check-site.py site/index.html`

#### T-172 - docs: irc/assets package docs; EmoteIndex shares in-flight fetches
- **Phase** 8 | **Lane** LE | **Effort** S | **Depends on** T-116
- **Findings** NET-024
- **Files** `internal/assets/{doc,emote_index}.go`, `internal/twitch/irc/doc.go`, tests
- **Steps** Rewrite `assets/doc.go`; `irc/doc.go`: one attempt per Connect, reconnect policy belongs to chatservice (A15 single owner; note it in ADR 0011 if not already). Add an in-flight map to `EmoteIndex`; test with a blocking lister and 2 goroutines expecting 1 fetch.
- **Accept** test passes. `race`.
- **Verify** `go test -race ./internal/assets`

#### T-173 - fix(storage): account listing skips and reports bad entries (behavior)
- **Phase** 8 | **Lane** LG | **Effort** S | **Depends on** T-020, T-075
- **Findings** SEC-025 (steps 2-3)
- **Files** `internal/storage/accounts.go`, `credential_file_plan.go`, tests; optional ADR
- **Steps** `ListNamedAccounts` skips and reports bad entries and validates modes via `privatefs.CheckFileInfo`; remediation messages from T-020. Optional ADR: credentials move to `<config>/twi/credentials/` with a one-time read of the old path (only with a product decision).
- **Accept** a stray entry no longer fails listing.
- **Verify** `go test ./internal/storage/... ./internal/cli -run Account`

### Phase 9 - Test hygiene

#### T-174 - test: synctest for reconnect and lifecycle tests
- **Phase** 9 | **Lane** LJ | **Effort** M | **Depends on** T-048, T-117
- **Findings** TEST-006
- **Files** `internal/livechat/*_test.go` (ported reconnect tests), `internal/twitch/irc/client_lifecycle_test.go`, `internal/chatservice/service_test.go`, `internal/app/*splash*_test.go`, `internal/app/command_palette_test.go`
- **Steps** Wrap reconnect/Close tests in `synctest.Test` and replace polling with `synctest.Wait()`; replace the 300 ms negative sleep with Close + `synctest.Wait()` + unchanged-count assertion; same for `irc_client_test.go:1090-1145` successors and `service_test.go:160`. Needs-check that fakes block durably (channels or bubble-created WaitGroup, not a mutex or the network). Fixed UTC time for splash/palette tests.
- **Accept** no `time.Sleep` in these tests.
- **Verify** `go test -race -count=20 -run 'Reconnect|Close' ./internal/...`

#### T-175 - test: goroutine-leak checks for goroutine owners
- **Phase** 9 | **Lane** LJ | **Effort** M | **Depends on** T-174
- **Findings** TEST-019
- **Files** `internal/livechat/*_test.go`, `internal/twitch/irc/client_lifecycle_test.go`, `internal/chatservice/service_test.go`, `docs/code-style.md`
- **Steps** In synctest bubbles a stuck goroutine is a deadlock: add `TestServiceSourceCloseLeavesNoGoroutines`, `TestRestartableCloseDuringBackoffLeavesNoGoroutines` (if the restartable path survives T-048; else the ServiceIRCClient rejoin path), `TestIRCClientCloseStopsConnectLoop`, `TestChatServiceCloseStopsWorkers`, `TestCaptureRecorderCloseStopsFlusher`. eventsub needs a `net.Pipe` fake dialer first (needs-check). Document the goroutine-owner rule in `docs/code-style.md`.
- **Accept** tests pass with `-race`.
- **Verify** `go test -race ./internal/livechat/... ./internal/twitch/irc ./internal/chatservice ./internal/capture`

#### T-176 - test: split multi-scenario mega-tests into subtests
- **Phase** 9 | **Lane** LJ | **Effort** S | **Depends on** T-056, T-117
- **Findings** TEST-018
- **Files** `internal/app/composer_send_test.go`, `internal/app/command_palette_test.go`, `internal/twitch/irc/oauth_refresh_test.go` (or successor)
- **Steps** `t.Run` subtests over a shared `perChannelSendFixture`; split the palette test into 5 named tests; assertions identical.
- **Accept** same assertions; clearer failure names.
- **Verify** `go test ./internal/app ./internal/twitch/irc -v -run 'Send|Palette|Refresh' | grep -c '=== RUN'`

#### T-177 - refactor(automation): published DTOs live in automation
- **Phase** 9 | **Lane** LK | **Effort** S | **Depends on** T-012, T-072, T-081
- **Findings** TEST-030
- **Files** `internal/automation/{diagnostic,producer_input,history}.go` (new), `internal/cli/{data_options,produce}.go`, `internal/output/history_status.go`, `internal/history/*`
- **Steps** `automation.Diagnostic`, `ProducerInput` (moved from cli), `HistoryStatus`, `HistoryPrune` + `Type*` constants; replace the anonymous struct at `cli/data_options.go:93-98`; history keeps tag-free domain types (T-072) and cli/output map to automation DTOs (T-072 output types become aliases of or are replaced by these). Pin with T-012 contract tests; compare byte output before/after.
- **Accept** contract tests unchanged.
- **Verify** `go test ./internal/automation ./internal/cli ./internal/output ./internal/history -run Contract`

#### T-178 - test: fixtures stay inside their layer; empty the test-file allowlist
- **Phase** 9 | **Lane** LJ | **Effort** M | **Depends on** T-120, T-002
- **Findings** ARCH-028
- **Files** `internal/render/*_test.go`, `internal/app/*_test.go`, `internal/archtest/imports_test.go`
- **Steps** Replace irc fixtures in render tests with hand-built `twitch.ChatMessage`; replace helix in app tests with `broadcasttest` fakes; remove the test-file allowlist entries in archtest.
- **Accept** archtest test-file allowlist empty.
- **Verify** `go test ./internal/render ./internal/app ./internal/archtest`

### Checkpoint CF (final)
- [ ] `budgets.json` contains only data-table exceptions; no non-test file > 400 lines otherwise
- [ ] archtest `knownViolations` and test-file allowlist empty
- [ ] every gate in 5.1 green incl. race, staticcheck, govulncheck
- [ ] perf SLOs met (PERF-025)
- [ ] release dry run green; docs (ADR 0011-0013, glossary, architecture) match the code


---

## 7. Agent execution guide

### 7.1 Picking a task

1. Read this file's sections 1, 3, 5 and the task. Then read the lane file section for each finding id the task lists (`docs/review/lanes/<lane>.md`, search for the id). The lane file has the evidence; this plan has the decision. If they conflict, this plan wins (section 3.6).
2. A task is **ready** when:
   - every task in **Depends on** is merged to `main`;
   - the hard checkpoint of every earlier phase has passed (C0 before phase 1, C1 before phase 2, C3 before phase 4, C5 before phase 6, C6 before phase 7; phases 7-9 only need C6 for the files they touch);
   - no in-flight task touches a file in its **Files** list or shares a row in the hot-file table (6.0).
3. Among ready tasks pick the lowest wave in 7.3, then highest severity, then lowest ID.
4. Claim it: create the branch (7.2) and record the claim wherever the team tracks work (`tasks/todo.md` if no tracker is configured; one line `- [ ] T-nnn <title> (agent, branch)`).
5. Re-derive every line number with `grep -n` before editing. Line numbers in this plan are from b7702a9.
6. If the code no longer matches the finding (already fixed, moved, or the premise is wrong), stop and report; do not improvise a different change. Mark the task `obsolete` with evidence.

### 7.2 Branch and commit conventions

- One task per branch, named `t<nnn>-<kebab-title>`, e.g. `t053-shell-split-a`. Branch from current `main`.
- Work in a git worktree when running in parallel: `git worktree add ../twi-t053 -b t053-shell-split-a main`.
- Conventional commits. Type by intent:
  - `refactor(<pkg>):` behaviour-preserving moves and reshapes;
  - `fix(<pkg>):` behaviour changes that correct a bug (include the failing-first test in the same PR, ideally a preceding `test:` commit);
  - `feat(<pkg>):` new capability (logout, schema 8);
  - `perf(<pkg>):` measured performance change (benchstat in the body);
  - `test:`, `docs:`, `ci:`, `build:` as usual.
- Subject <= 72 chars, imperative. Body: what and why, plus `Refs: T-053; SHELL-002, ARCH-005`. Behaviour changes add a `CHANGELOG.md` line under "Unreleased" in the same commit.
- Multi-step tasks (Steps with numbered commits) land as a stack of small commits in one PR, each green on its own. Squash only commits within one step; never squash a move together with a behaviour change.
- Follow the repository's own attribution and commit rules (`docs/code-style.md`, CLAUDE.md, AGENTS.md if present).

### 7.3 Parallel waves (computed)

Computed from every task's `depends_on`, the phase checkpoints, the hot-file table and file overlap of the **Files** lists (brace groups expanded, bare names resolved against the preceding path, globs such as `internal/cli/*` treated as overlapping every file they match; `CHANGELOG.md` exempt). In phases 3 and 6 at most one task per wave touches `internal/app` (7.7). Tasks in one wave can run in parallel worktrees. Waves inside a phase are sequential. Algorithm (recompute when dependencies or **Files** change): per phase, repeatedly take the not-yet-scheduled tasks whose same-phase dependencies are all in earlier waves, in previous-wave-then-ID order, and add each to the current wave unless it overlaps a task already in it; repeat until the hot-file rows and the waves stop changing. The critic's run of this algorithm produced the table below; the earlier table put file-sharing tasks in one wave (for example T-019, T-021 and T-042 all edit `internal/cli/cli.go` in old wave 1.0; T-060 and T-063 both edit cli files in old 3.0; T-113, T-125, T-129 and T-130 all edit `internal/cli` in old 5.0).

| Phase | Wave | Tasks (run in parallel; files disjoint) |
| --- | --- | --- |
| 0 | 0.0 | T-001, T-004, T-005, T-009, T-012, T-013 |
| 0 | 0.1 | T-002, T-010 |
| 0 | 0.2 | T-003, T-011 |
| 0 | 0.3 | T-006 |
| 0 | 0.4 | T-007 |
| 0 | 0.5 | T-008 |
| 1 | 1.0 | T-014, T-018, T-019, T-020, T-025, T-026, T-027, T-029, T-030, T-040, T-043, T-044, T-046, T-047 |
| 1 | 1.1 | T-015, T-022, T-024, T-035, T-038 |
| 1 | 1.2 | T-016, T-021, T-028, T-031, T-036, T-037, T-041 |
| 1 | 1.3 | T-017, T-032, T-034, T-039, T-042, T-045 |
| 1 | 1.4 | T-023, T-033 |
| 2 | 2.0 | T-048, T-050 |
| 2 | 2.1 | T-049, T-051 |
| 3 | 3.0 | T-052, T-060, T-064, T-065, T-066, T-067, T-069, T-070, T-073 |
| 3 | 3.1 | T-058, T-061, T-062, T-063, T-068, T-071, T-072 |
| 3 | 3.2 | T-053 |
| 3 | 3.3 | T-054 |
| 3 | 3.4 | T-055 |
| 3 | 3.5 | T-056 |
| 3 | 3.6 | T-057 |
| 3 | 3.7 | T-059 |
| 4 | 4.0 | T-074, T-077, T-078, T-079, T-080, T-081, T-084, T-086, T-087, T-091 |
| 4 | 4.1 | T-076, T-082, T-083, T-085, T-092 |
| 4 | 4.2 | T-075, T-088, T-089 |
| 4 | 4.3 | T-090 |
| 5 | 5.0 | T-093, T-096, T-103, T-104, T-112, T-114, T-118, T-123, T-129 |
| 5 | 5.1 | T-099, T-105, T-110, T-115, T-120, T-124 |
| 5 | 5.2 | T-094, T-100, T-113, T-119 |
| 5 | 5.3 | T-116, T-125 |
| 5 | 5.4 | T-108, T-117, T-130 |
| 5 | 5.5 | T-095, T-111 |
| 5 | 5.6 | T-121 |
| 5 | 5.7 | T-122 |
| 5 | 5.8 | T-097, T-101, T-109 |
| 5 | 5.9 | T-098, T-126 |
| 5 | 5.10 | T-102, T-107, T-127 |
| 5 | 5.11 | T-106, T-128 |
| 5 | 5.12 | T-131 |
| 5 | 5.13 | T-132 |
| 6 | 6.0 | T-133 |
| 6 | 6.1 | T-135 |
| 6 | 6.2 | T-136 |
| 6 | 6.3 | T-138 |
| 6 | 6.4 | T-142 |
| 6 | 6.5 | T-143 |
| 6 | 6.6 | T-144 |
| 6 | 6.7 | T-134 |
| 6 | 6.8 | T-137 |
| 6 | 6.9 | T-139 |
| 6 | 6.10 | T-145 |
| 6 | 6.11 | T-140 |
| 6 | 6.12 | T-146 |
| 6 | 6.13 | T-148 |
| 6 | 6.14 | T-150 |
| 6 | 6.15 | T-151 |
| 6 | 6.16 | T-141 |
| 6 | 6.17 | T-147 |
| 6 | 6.18 | T-149 |
| 7 | 7.0 | T-152, T-159, T-163, T-164 |
| 7 | 7.1 | T-153, T-160, T-162 |
| 7 | 7.2 | T-154, T-157 |
| 7 | 7.3 | T-155, T-156, T-161 |
| 7 | 7.4 | T-158 |
| 8 | 8.0 | T-165, T-167, T-169, T-172, T-173 |
| 8 | 8.1 | T-168, T-170 |
| 8 | 8.2 | T-166, T-171 |
| 9 | 9.0 | T-174, T-177 |
| 9 | 9.1 | T-175, T-176 |
| 9 | 9.2 | T-178 |

Critical path (longest `depends_on` chain, 16 tasks): T-005 -> T-006 -> T-007 -> T-008 -> T-038 -> T-039 -> T-048 -> T-049 -> T-063 -> T-074 -> T-075 -> T-113 -> T-116 -> T-117 -> T-174 -> T-175. The serial shell split (T-052 -> T-053 -> T-054 -> T-055 -> T-057 -> T-059) and the identity chain (T-079 -> T-104 -> T-105 -> T-108 -> T-109) are the next longest; start them as soon as their phase opens.

### 7.4 Guardrails

1. **Moves change nothing else.** A `refactor` move commit changes only package clauses, imports, symbol locations and (when the move requires it) visibility. Error handling, comments, logging and redaction travel with the moved code. `git diff -M --color-moved=zebra` must show moved blocks only.
2. **Tests are the contract.** If a test must change for a move to pass, the move changed behaviour: stop, split the behaviour change into its own commit with a CHANGELOG line, or revert.
3. **Pin first.** Every behaviour change starts with a failing test that names the finding. Every move starts with the characterization/golden tests from phase 0 passing.
4. **Gates every task** (5.1): `gofmt`, `go vet ./...`, `go build ./...`, `go test ./...`, `go test ./internal/archtest`. Tasks tagged `race` also run `go test -race` on the touched packages. Checkpoints run the full set incl. staticcheck and govulncheck.
5. **Ratchet only down.** Lower `internal/archtest/testdata/budgets.json` entries and remove `knownViolations` entries in the same commit that earns it. Never raise an entry; if a file must grow temporarily, split first.
6. **No new dependencies** except `golang.org/x/sync` promoted to direct in T-108. Tools stay as module tools (`go tool staticcheck`, `go tool govulncheck`).
7. **Secrets.** Never log, print or put tokens in test names or golden files. Use mock data in goldens. Keep `secret.Secret`/redactor usage on moved code. Never weaken a file-mode, symlink or O_NOFOLLOW check in a move; policy changes only in T-020, T-074, T-075 with tests.
8. **Concurrency.** Every goroutine has an owner that stops it (`Close` waits). No blocking sends on goroutines that feed durable capture. `-race` before merging any task that adds or moves a goroutine.
9. **Public surfaces.** CLI flags, exit codes, JSON schemas (`docs/schemas`), history on-disk schema, config keys and keybindings change only in tasks marked `behavior` and with CHANGELOG lines. ADR 0007 (automation output) and ADR 0008 (history cursors) bind those tasks.
10. **Scope.** Do the task's steps, nothing adjacent. Log other smells in the PR body as "noticed, not touched".
11. **Uncertain items** marked `needs-check` in a task must be resolved by experiment (test, PTY run, doc lookup) and the result recorded in the PR before acting on them.

### 7.5 Open questions for a human (block only the named task)

| Question | Blocks | Default if no answer |
| --- | --- | --- |
| Overflow coverage semantics: gaps for ready channels only, coverage not ended (recommended), vs today's `twi record` behaviour | T-096, T-097 | Recommended rule |
| Public-client refresh: may refresh run without a client secret? (Twitch docs needs-check) | T-105 | Allow when Twitch documents it; else keep confidential-only behind `ClientApp.Kind` |
| History symlinked-ancestor rule | T-075 | Resolve and validate the leaf; reject only unsafe ancestors |
| Reduced motion: static vs slowed | T-167 | Keep current, document |
| Channel picker enter on highlighted row 0 commits (behaviour change) | T-140 | Commit the drawn row |
| Selection implies reply target? | T-146 (records only) | Unchanged |
| Bare heart emoji no longer a chip | T-044 | Accept |
| Login-less author colour key display-first -> ID-first | T-084 | Accept |
| CTA colour change on the site | T-170 | Solid `--brand` |
| `twi record` behaviour change and help-to-stdout change are user-visible | T-096, T-127 | Ship with CHANGELOG |

### 7.6 Risks and mitigations

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Big moves in `internal/app` conflict with parallel feature work | High | Hot-file table; shell split is strictly serial (T-052..T-055); move commits small and fast to merge |
| Characterization gaps let a move change behaviour silently | High | Phase 0 goldens, harness, TEST-001 coverage gate; reviewers use `--color-moved` |
| Schema 8 migration is one-way | Medium | Migration test from every version; old binaries refuse with today's error text; CHANGELOG |
| Capture unification changes recorded gaps | Medium | T-096 pins both behaviours and records the decision before T-097 |
| Identity refactor (T-104..T-108) touches every credential path | High | One commit per step; `%+v`/json pin tests; `-race`; keep ADR 0010 named-account isolation tests |
| Perf work regresses output | Medium | Byte-identical goldens are an acceptance criterion of every phase-7 task |
| Plan drift as code changes | Medium | Every agent re-derives line numbers; obsolete tasks are reported, not improvised; archtest and budgets keep the end state enforced |

### 7.7 Workflow orchestration outline (parallel agents in worktrees)

A Workflow script can drive the plan. Outline (JavaScript for the Workflow tool; adjust phase scope per run; one run per phase keeps a human in the loop at each hard checkpoint):

```js
export const meta = {
  name: 'twi-implement-phase',
  description: 'Implement one phase of docs/review/00-master-plan.md with parallel worktree agents',
  phases: [
    { title: 'Plan', detail: 'parse tasks, compute ready waves' },
    { title: 'Implement', detail: 'one agent per task in its own worktree' },
    { title: 'Verify', detail: 'independent reviewer per task' },
    { title: 'Checkpoint', detail: 'run phase gates on main' },
  ],
}

// args: { phase: 3, waves: [["T-052","T-058",...], ["T-053",...], ...] }  (copy from section 7.3)
const PLAN = 'docs/review/00-master-plan.md'
const results = []

phase('Plan')
log(`phase ${args.phase}: ${args.waves.length} waves`)

for (const [w, wave] of args.waves.entries()) {
  phase('Implement')
  const done = await pipeline(
    wave,
    // stage 1: implement in an isolated worktree
    (taskId) => agent(
      `Implement ${taskId} from ${PLAN} exactly. Read sections 3, 5.1, 7.2, 7.4 and the task. ` +
      `Read the lane file entries for its finding ids. Re-derive line numbers. ` +
      `Create branch t${taskId.slice(2)}-<slug>. Commit per step with conventional commits and Refs trailer. ` +
      `Run the task's Verify commands and the gates in 5.1. ` +
      `If the premise no longer holds, stop and return status "obsolete" with evidence.`,
      { label: `impl ${taskId}`, phase: 'Implement', isolation: 'worktree',
        schema: { type: 'object', properties: {
          task: { type: 'string' }, status: { type: 'string', enum: ['done', 'blocked', 'obsolete'] },
          branch: { type: 'string' }, commits: { type: 'array', items: { type: 'string' } },
          gates: { type: 'string' }, notes: { type: 'string' } },
          required: ['task', 'status', 'branch', 'gates'] } }),
    // stage 2: adversarial review of that branch (no barrier between tasks)
    (impl, taskId) => impl && impl.status === 'done' ? agent(
      `Review branch ${impl.branch} for ${taskId} against ${PLAN}. Try to refute: ` +
      `(a) a move commit changed behaviour or tests, (b) acceptance criteria unmet, ` +
      `(c) gates or archtest fail, (d) secrets/redaction/file-mode checks weakened, (e) scope creep. ` +
      `Run the Verify commands yourself. Default to "reject" if uncertain.`,
      { label: `review ${taskId}`, phase: 'Verify', effort: 'high',
        schema: { type: 'object', properties: {
          task: { type: 'string' }, verdict: { type: 'string', enum: ['approve', 'reject'] },
          reasons: { type: 'array', items: { type: 'string' } } },
          required: ['task', 'verdict'] } }) : impl,
  )
  results.push(...done.filter(Boolean))
  const rejected = done.filter((r) => r && r.verdict === 'reject')
  if (rejected.length) {
    log(`wave ${w}: ${rejected.length} rejected; stopping before the next wave`)
    break
  }
  // Merging approved branches is left to the human or a separate merge step:
  // merge in task-ID order, rebase the rest, rerun gates after each merge.
}

phase('Checkpoint')
const gate = await agent(
  `On main after the merges, run the checkpoint list for phase ${args.phase} from ${PLAN} section 5 ` +
  `and the full gates in 5.1 (incl. go test -race ./..., staticcheck, govulncheck). Report each result.`,
  { label: 'checkpoint', phase: 'Checkpoint' })

return { results, gate }
```

Notes for the orchestrator:

- Merge is deliberately outside the agents: merge approved branches in task-ID order, rebase the rest, rerun the gates after each merge. A failed rebase sends the task back to stage 1.
- Never run two tasks of one wave that share a file; the 7.3 table already respects that, but recheck **Files** overlap when a wave is edited.
- Cap concurrency for `internal/app` tasks to one in phases 3 and 6. The 7.3 table enforces it, which makes phase 6 fully serial (19 waves). A human may relax it for a pair whose **Files** are disjoint and which do not rename `shellModel`/`channelState` fields (open question 9.3 #2).
- Log anything skipped (`blocked`, `obsolete`, rejected) so the next run starts from an accurate state; do not silently drop tasks.
- Phase 0 and phase 1 are good first runs: small, independent, high value.


---

## 8. Finding index

Every verified finding, its lane file, and the task that closes it. A finding listed with two tasks is split across them; the first is the primary. Lane files live in `docs/review/lanes/`. Rejected findings are listed at the end with the reason.

| ID | Sev | Category | Title | Lane file | Task |
| --- | --- | --- | --- | --- | --- |
| SHELL-001 | high | god-type | shellModel god type: 51 fields, 300 methods, no sub-model Update/View | app-shell.md | T-149 |
| SHELL-002 | high | god-file | shell.go 2912-line god file: split map | app-shell.md | T-053, T-055 |
| SHELL-003 | high | smell | LiveChatClient dead in production | app-shell.md | T-048 |
| SHELL-004 | high | boundary | Live chat adapters and value types live in the UI package | app-shell.md | T-095 |
| SHELL-005 | medium | smell | Recorder capabilities found by anonymous interface assertions | app-shell.md | T-093 |
| SHELL-006 | medium | smell | ServiceChatSource.handle 106-line switch on magic "upstream_overflow" | app-shell.md | T-094, T-080 |
| SHELL-007 | medium | concurrency | Moderation delivery blocks and couples capture to UI speed | app-shell.md | T-038 |
| SHELL-008 | medium | error-handling | ServiceIRCClient shadow fields, swallowed rejoin errors, duplicated delta logic | app-shell.md | T-039 |
| SHELL-009 | high | god-type | channelState 26-field god struct mutated from 6 files (lane title says 28) | app-shell.md | T-138 |
| SHELL-010 | medium | ddd | Ingest/reveal/moderation pipeline embedded in the Tea model | app-shell.md | T-139 |
| SHELL-011 | high | smell | Overlay exclusivity as six booleans; list repeated in eight places | app-shell.md | T-137 |
| SHELL-012 | low | duplication | handleOverlayMouse repeats row-to-selection logic 3x | app-shell.md | T-136 |
| SHELL-013 | medium | smell | shellLayout 35 fields with eight data clumps | app-shell.md | T-136 |
| SHELL-014 | medium | performance | clampScroll and reveal settling rebuild all row blocks per message | app-shell.md | T-018, T-154 |
| SHELL-015 | low | duplication | Author-grouping rule encoded twice | app-shell.md | T-054 |
| SHELL-016 | low | docs | Misattached doc comments; "mock" names on live reveal machinery | app-shell.md | T-052 |
| SHELL-017 | low | smell | Animation/avatar modes stored as strings | app-shell.md | T-135 |
| SHELL-018 | medium | test | Test-only nil fallbacks in production code | app-shell.md | T-134 |
| SHELL-019 | medium | correctness | Line editing reimplemented 4x; not grapheme-aware; caps inconsistent | app-shell.md | T-028 |
| SHELL-020 | medium | ddd | misc.go is Stream Markers under a junk-drawer name | app-shell.md | T-057 |
| SHELL-021 | medium | god-file | Central routing forces shell.go edits per async feature | app-shell.md | T-150 |
| SHELL-022 | medium | smell | statusLine 90-line method, 11 width thresholds | app-shell.md | T-151 |
| SHELL-023 | low | duplication | ClientOptions duplicates twitchServices; unused programOptions param | app-shell.md | T-120, T-133 |
| SHELL-026 | low | smell | ServiceChatSource construction/teardown smells | app-shell.md | T-094 |
| SHELL-027 | medium | duplication | Mock source wired into model; bootstrap duplicated | app-shell.md | T-133 |
| SHELL-028 | medium | concurrency | readerChanged runs blocking joins on chatservice goroutine | app-shell.md | T-039 |
| SHELL-029 | low | test | Test doubles and test-only constructors in production files | app-shell.md | T-049 |
| SHELL-030 | low | test | shell_test.go 3168-line test god file | app-shell.md | T-056 |
| SHELL-031 | medium | duplication | Helix command plumbing copied 7x; five 5s timeouts | app-shell.md | T-120 |
| FEAT-001 | high | god-type | Overlay system shotgun surgery: six independent open flags | app-features.md | T-137 |
| FEAT-002 | medium | duplication | Four picker line builders repeat one skeleton | app-features.md | T-140 |
| FEAT-003 | medium | duplication | handleFilterListKey result ignored; category picker re-implements keys | app-features.md | T-140 |
| FEAT-004 | low | ux | Picker clamping differs; channel picker cancels on highlighted row 0 | app-features.md | T-140 |
| FEAT-005 | medium | ux | Picker headers replace typed query; raw category errors | app-features.md | T-141 |
| FEAT-006 | medium | correctness | styleFormLines colors rows by substring | app-features.md | T-025 |
| FEAT-007 | medium | duplication | Styled-text primitives duplicated | app-features.md | T-142 |
| FEAT-008 | medium | smell | Cell-width utilities scattered; duplicate render helpers | app-features.md | T-077 |
| FEAT-009 | medium | god-file | command_palette.go hosts reconnect lifecycle | app-features.md | T-058 |
| FEAT-010 | medium | duplication | Command palette is a hard-coded parallel keymap | app-features.md | T-147 |
| FEAT-011 | medium | smell | streamInfoState boolean soup; mixed I/O/state/view | app-features.md | T-059 |
| FEAT-012 | medium | correctness | Four editors delete one rune per backspace | app-features.md | T-028 |
| FEAT-013 | medium | performance | Config file written synchronously inside Update | app-features.md | T-144 |
| FEAT-014 | medium | ddd | Composer send-state reused as status bus | app-features.md | T-145 |
| FEAT-015 | medium | ux | OFFLINE on unknown status; own follower counts on other channels | app-features.md | T-026 |
| FEAT-016 | medium | boundary | Test doubles and mock-mode code in production app package | app-features.md | T-049, T-133 |
| FEAT-017 | medium | boundary | history_chat.go SQLite adapter in UI package | app-features.md | T-095 |
| FEAT-018 | medium | boundary | system_notification mixes policy and OS adapter; no rate limit | app-features.md | T-125 |
| FEAT-019 | medium | ddd | Audience/classification domain logic in UI; no badge-role owner | app-features.md | T-085, T-148 |
| FEAT-020 | low | performance | Per-frame recomputation in View | app-features.md | T-164 |
| FEAT-021 | low | accessibility | Status colors as decoration; emoji pane icons | app-features.md | T-166 |
| FEAT-022 | low | correctness | Splash and bitrate read wall clock | app-features.md | T-162 |
| FEAT-023 | low | correctness | Mention completion inserts display name | app-features.md | T-027 |
| FEAT-024 | low | ux | Keyboard inconsistency across lists and editors | app-features.md | T-141 |
| FEAT-025 | medium | smell | Slash commands parsed in three files | app-features.md | T-146 |
| FEAT-026 | low | smell | Composer send path smells | app-features.md | T-146 |
| FEAT-027 | low | smell | debug.go mixes shell and LiveChatClient logging | app-features.md | T-048 |
| FEAT-028 | low | accessibility | NO_COLOR, focus cues, goroutine panics; programOptions ignores cfg | app-features.md | T-166, T-133 |
| FEAT-029 | medium | correctness | Late async results resurrect closed channels | app-features.md | T-024 |
| FEAT-030 | low | ddd | composerText has eight writers; one enforces cap | app-features.md | T-028 |
| CLI-001 | high | god-file | cli.go 1394-line god file | cli.md | T-060 |
| CLI-002 | high | god-package | internal/cli god package | cli.md | T-132 |
| CLI-003 | medium | god-type | runner 20-field service locator | cli.md | T-126 |
| CLI-004 | medium | error-handling | ~200 magic exit codes; scattered classifiers | cli.md | T-087 |
| CLI-005 | medium | correctness | chat --allow-send resolves credentials twice | cli.md | T-023 |
| CLI-006 | medium | smell | Unreachable legacy refresh-persist path | cli.md | T-050 |
| CLI-007 | medium | duplication | Producer bootstraps duplicate Resolve/PermitRole/ack | cli.md | T-111 |
| CLI-008 | low | duplication | TokenCredentials built by hand at 5 sites | cli.md | T-092 |
| CLI-009 | high | ddd | twi record re-implements capture lifecycle; copies disagree | cli.md | T-097, T-096 (part) |
| CLI-010 | high | god-type | consumeHistory 290-line use case in CLI | cli.md | T-101 |
| CLI-011 | medium | smell | runProduce 218-line closure loop | cli.md | T-111 |
| CLI-012 | medium | duplication | Producer validation duplicates service rules | cli.md | T-110 |
| CLI-013 | medium | ddd | producer returns CLI exit codes; imports runtimeauth | cli.md | T-110 |
| CLI-014 | high | god-type | chatservice.Service.run 261-line god function | cli.md | T-068 |
| CLI-015 | medium | ddd | Readiness re-derived per consumer; untyped gap reasons | cli.md | T-080 |
| CLI-016 | medium | duplication | Command list duplicated 4x; usage omits account | cli.md | T-127 |
| CLI-017 | medium | ddd | Credential resolution is an unnamed context | cli.md | T-107 |
| CLI-018 | low | boundary | Helix wiring in CLI; newEmoteIndex bypasses adapter | cli.md | T-132 |
| CLI-019 | low | smell | Variadics as hidden optional args | cli.md | T-126 |
| CLI-020 | medium | smell | Long parameter lists; option structs as app config | cli.md | T-126 |
| CLI-021 | medium | error-handling | Browser vs device login diverge | cli.md | T-129 |
| CLI-022 | low | duplication | Five short-write wrappers | cli.md | T-088 |
| CLI-023 | medium | boundary | output mixes mapping and encoding; TUI imports it | cli.md | T-099 |
| CLI-024 | low | boundary | Debug-log secure open lives in cli | cli.md | T-076 |
| CLI-025 | medium | ddd | runtimeapp setters, helix DTO ports, scope literals | cli.md | T-109, T-086 |
| CLI-026 | medium | concurrency | runtimeauth lock across network I/O; borrows quota lock | cli.md | T-108 |
| CLI-027 | low | ux | Three flag-parse idioms; help on stdout vs stderr | cli.md | T-127 |
| CLI-028 | low | smell | Default values duplicated as literals | cli.md | T-088 |
| CLI-029 | medium | test | cli_test.go 2678-line test god file | cli.md | T-061 |
| CLI-030 | low | smell | Exported Run reachable only from tests | cli.md | T-131 |
| CLI-031 | low | correctness | profile set and theme parser disagree on colors | cli.md | T-042 |
| CLI-032 | medium | duplication | Channel-list parsing in four forms | cli.md | T-128 |
| CLI-033 | low | docs | Detached doc comments, import groups, shadowing | cli.md | T-060 |
| CLI-034 | medium | correctness | openBrowser kills $BROWSER process on return | cli.md | T-022 |
| NET-001 | medium | security | EventSub never sanitizes display text | transport.md | T-029 |
| NET-002 | medium | correctness | IRC emote ranges applied after textsafe removed runes | transport.md | T-030 |
| NET-003 | medium | correctness | IRC Send returns nil for lines later rejected; kills session | transport.md | T-032 |
| NET-004 | medium | correctness | Limiter records before permit; retry gets duplicate | transport.md | T-033 |
| NET-005 | high | god-type | irc client.go god file/type: 23 fields | transport.md | T-116 |
| NET-006 | medium | god-file | irc normalize.go mixes five families | transport.md | T-067 |
| NET-007 | medium | smell | 12-callback chatSession mirrors gempir | transport.md | T-115 |
| NET-008 | medium | duplication | OAuth refresh implemented twice; IRC copy dead | transport.md | T-050 |
| NET-009 | medium | error-handling | errors.New(redacted) drops cause chain | transport.md | T-035 |
| NET-010 | medium | boundary | EventSub subscription bypasses helix transport | transport.md | T-090 |
| NET-011 | medium | ddd | Fat Event union; repeated provenance; RawEvent.TODO | transport.md | T-118, T-051 |
| NET-012 | medium | concurrency | Join holds c.mu across fsync IO | transport.md | T-116 |
| NET-013 | medium | correctness | Producer phantom room; ignores NOTICE failures | transport.md | T-034 |
| NET-014 | medium | duplication | IRC wire knowledge duplicated | transport.md | T-031 |
| NET-015 | medium | boundary | Overflow policy differs per adapter | transport.md | T-091 |
| NET-016 | medium | god-package | sendquota four concerns; copied private-file code | transport.md | T-113 |
| NET-017 | low | duplication | 100-channel cap restated across packages | transport.md | T-082 |
| NET-018 | medium | smell | helix ignored knobs (RequestTimeout, readAction) | transport.md | T-089 |
| NET-019 | low | duplication | helix pagination hand-written twice | transport.md | T-089 |
| NET-020 | medium | error-handling | Rate-limit wait returns bare ctx error | transport.md | T-036 |
| NET-021 | medium | ddd | Wire DTOs and HTTP status leak past adapter | transport.md | T-112 |
| NET-022 | low | test | Test-only code in production packages | transport.md | T-049, T-113 |
| NET-023 | low | ddd | AssetRef.Kind stringly typed; vocab diverges | transport.md | T-083 |
| NET-024 | low | docs | Package docs drift; EmoteIndex no in-flight dedupe | transport.md | T-172 |
| NET-025 | low | performance | Producer holds one lease per channel | transport.md | T-113 |
| NET-026 | low | smell | eventsub run 108-line loop | transport.md | T-069 |
| NET-027 | low | ux | ErrRateLimited text hard-codes 20/30s | transport.md | T-113 |
| NET-028 | low | ddd | twitch root mixes subdomains in flat files | transport.md | T-119 |
| NET-029 | medium | error-handling | One malformed EventSub notification kills session | transport.md | T-037 |
| SEC-001 | high | ddd | Five credential DTOs; plain-string secrets | security.md | T-104 |
| SEC-002 | high | duplication | Four OAuth token-endpoint clients | security.md | T-105, T-050 (part) |
| SEC-003 | medium | god-file | storage/credentials.go 912-line god file | security.md | T-063 |
| SEC-004 | medium | security | config.toml loaded without permission check | security.md | T-021 |
| SEC-005 | medium | security | Debug logger secret set frozen at open | security.md | T-019 |
| SEC-006 | medium | security | Delete/re-save refuse too-open credential file | security.md | T-020 |
| SEC-007 | medium | duplication | Private-filesystem policy duplicated 4x | security.md | T-074 |
| SEC-008 | low | security | OAuth callback consumes first request regardless of state | security.md | T-041 |
| SEC-009 | medium | security | Release/Pages workflows grant write to build steps | security.md | T-004 |
| SEC-010 | medium | god-file | cli/login.go 602-line god file | security.md | T-062, T-107 (part) |
| SEC-011 | medium | concurrency | runtimeauth write lock across network refresh | security.md | T-108 |
| SEC-012 | medium | boundary | Credential use cases in cli; two refresh-persist paths | security.md | T-107 |
| SEC-013 | low | security | textsafe passes C1 in invalid UTF-8; omits ALM | security.md | T-029 |
| SEC-014 | low | security | Ingest sanitisation missing in EventSub | security.md | T-029 |
| SEC-015 | low | smell | Test fakes exported from production packages | security.md | T-049 |
| SEC-016 | low | duplication | Four redaction vocabularies; regex lacks boundaries | security.md | T-079 |
| SEC-017 | low | god-file | doctor.go not read-only, imports UI | security.md | T-066, T-078 (part) |
| SEC-018 | low | boundary | config depends on theme and twitch | security.md | T-121 |
| SEC-019 | low | error-handling | Device login hides storage cause | security.md | T-087 |
| SEC-021 | low | smell | Device validation in one-line compound conditions | security.md | T-105 |
| SEC-022 | low | duplication | Setup wizard re-implements channel normalisation | security.md | T-043 |
| SEC-023 | low | smell | History SQL alias rewriting by string replace | security.md | T-103 |
| SEC-024 | low | build | Release provenance unsigned; no attestation | security.md | T-047 |
| SEC-025 | low | ux | Credential dir is config dir; stray entry fails listing | security.md | T-173, T-020 |
| SEC-026 | low | security | Remote text in OAuth errors unsanitised | security.md | T-040 |
| SEC-027 | medium | security | No logout for default store; no revocation | security.md | T-106 |
| SEC-028 | medium | correctness | Login browser killed when login returns | security.md | T-022 |
| DATA-001 | high | god-package | internal/history god package | data.md | T-102 |
| DATA-002 | medium | smell | Store.open 149 lines driven by bool pair | data.md | T-070 |
| DATA-003 | medium | ddd | Migrations scattered; magic versions | data.md | T-016 |
| DATA-004 | high | duplication | Recorder loop duplicated; drifted | data.md | T-097, T-096 (part) |
| DATA-005 | high | boundary | No read-side history port | data.md | T-101 |
| DATA-006 | medium | smell | appendRecord 94-line mixed routine | data.md | T-071 |
| DATA-007 | medium | smell | Record kinds stringly typed; dead kinds | data.md | T-071 |
| DATA-008 | medium | ddd | Persisted payload is public DTO | data.md | T-100 |
| DATA-009 | medium | duplication | Row decoding / IN-list / high-water duplicated | data.md | T-103 |
| DATA-010 | medium | ddd | Cursor codec bound to Store; checkpoint misplaced | data.md | T-101, T-075 |
| DATA-011 | low | correctness | SQL aliases rewritten by ReplaceAll | data.md | T-103 |
| DATA-012 | medium | smell | Query flag-laden; invalid SQL on empty Channels | data.md | T-103 |
| DATA-013 | medium | smell | Hidden global clock; magic constants | data.md | T-103 |
| DATA-014 | medium | smell | Prune 104-line routine | data.md | T-072 |
| DATA-015 | medium | boundary | Output DTOs in store package | data.md | T-072 |
| DATA-016 | medium | concurrency | Attachment holds mutex across SQLite I/O | data.md | T-097 |
| DATA-017 | low | correctness | Writer capability implicit | data.md | T-103 |
| DATA-018 | low | smell | Snapshot production API used only by tests | data.md | T-051 |
| DATA-019 | medium | god-file | config.go seven responsibilities | data.md | T-065 |
| DATA-020 | medium | ddd | Config mixes credentials/runtime/UI; imports theme | data.md | T-121 |
| DATA-021 | medium | error-handling | Feature modes untyped; silent fallback | data.md | T-122 |
| DATA-022 | low | duplication | Settings registry repeats entries | data.md | T-122 |
| DATA-023 | high | duplication | Private-file/atomic-write policy five times | data.md | T-075, T-074 |
| DATA-024 | low | boundary | Platform path resolution scattered | data.md | T-011 |
| DATA-025 | medium | god-file | storage/credentials.go god file | data.md | T-063 |
| DATA-026 | low | test | Memory/Failing credential stores exported | data.md | T-049 |
| DATA-027 | low | smell | CredentialFilePlan single-valued; stale comment | data.md | T-063 |
| DATA-028 | low | docs | storage doc stale; doctor-only probes | data.md | T-066 |
| DATA-029 | medium | god-file | doctor.go 664 lines, 16 checks | data.md | T-066 |
| DATA-030 | low | correctness | Doctor read-only contract broken | data.md | T-046 |
| DATA-031 | low | duplication | Doctor duplicates env names | data.md | T-122 |
| DATA-032 | low | docs | debuglog stale ref; file policy in cli | data.md | T-076 |
| DATA-034 | medium | performance | Moderation channel-wide UPDATE scans | data.md | T-017 |
| DATA-035 | low | correctness | validateDirectory rejects any symlinked ancestor (needs-check) | data.md | T-075 |
| DATA-036 | medium | boundary | ChatRecorder hides Loss/ChannelLost/Fail | data.md | T-093 |
| UI-001 | high | god-file | render/message.go god file | render.md | T-064 |
| UI-002 | medium | boundary | Display vocabulary in UI packages | render.md | T-078 |
| UI-003 | medium | god-package | animation bundles three contexts | render.md | T-123 |
| UI-004 | high | performance | Minute-truncated Now in cache key | render.md | T-153 |
| UI-005 | medium | smell | chatRenderParams copies Options by hand | render.md | T-143 |
| UI-006 | high | performance | Quadratic reveal Frame | render.md | T-124 |
| UI-007 | medium | performance | 100ms frame clock vs 200ms+ motion | render.md | T-159 |
| UI-008 | low | performance | theme.For at 22 call sites | render.md | T-157 |
| UI-009 | medium | performance | Identity color recomputed per row | render.md | T-157 |
| UI-010 | high | performance | Styled row strings rebuilt every frame | render.md | T-158 |
| UI-011 | high | accessibility | Muted below 4.5:1 in 21 presets | render.md | T-165 |
| UI-012 | high | accessibility | Faint below 3:1 on Surface everywhere | render.md | T-165 |
| UI-013 | medium | accessibility | Emote chip / semantic colors unchecked | render.md | T-165 |
| UI-014 | medium | accessibility | SoftBadge/Selection unchecked; duplicate derivations | render.md | T-165 |
| UI-015 | medium | correctness | Text-presentation symbols classified as emoji | render.md | T-044 |
| UI-016 | low | performance | Emoji classified twice; oversized slice | render.md | T-163 |
| UI-017 | medium | duplication | Cell arithmetic written 6+ times | render.md | T-077 |
| UI-018 | low | duplication | Tab bar sanitizer bypasses textsafe | render.md | T-168 |
| UI-019 | medium | ddd | render bypasses design tokens | render.md | T-143 |
| UI-020 | low | duplication | Near-duplicate render helpers | render.md | T-143 |
| UI-021 | low | smell | Dead or over-exposed API | render.md | T-051 |
| UI-022 | low | docs | Stale comments | render.md | T-168 |
| UI-023 | low | ux | Narrow rows lose styling | render.md | T-168 |
| UI-024 | low | accessibility | Reduced motion still animates (product decision) | render.md | T-167 |
| UI-025 | low | performance | Reveal queue retains completed items | render.md | T-124 |
| UI-026 | low | smell | render hidden time.Now fallback | render.md | T-143 |
| UI-028 | low | duplication | Continues-group rule twice | render.md | T-054 |
| UI-029 | low | test | No micro-benchmarks or contrast matrix | render.md | T-009 |
| UI-030 | medium | ddd | Author identity has 6+ implementations | render.md | T-084 |
| UI-031 | high | performance | visibleChatRowBlocks copies backlog by value | render.md | T-152 |
| UI-032 | medium | god-file | Chat-row pipeline inside shell.go | render.md | T-054 |
| ARCH-001 | high | ddd | No context map or target layering | architecture.md | T-001 |
| ARCH-002 | high | god-package | internal/app god package | architecture.md | T-095 |
| ARCH-003 | high | smell | live_chat.go dead production code | architecture.md | T-048 |
| ARCH-004 | high | god-type | shellModel 300 methods; anemic feature states | architecture.md | T-149 |
| ARCH-005 | high | god-file | shell.go split map | architecture.md | T-053 |
| ARCH-006 | high | duplication | Capture implemented three times | architecture.md | T-097 |
| ARCH-007 | medium | boundary | IRC unreachable refresh owns type cli depends on | architecture.md | T-050 |
| ARCH-008 | high | boundary | No repo-wide import-boundary test | architecture.md | T-002 |
| ARCH-009 | medium | ddd | automation.Record reused as SQLite schema | architecture.md | T-100, T-099, T-081 |
| ARCH-010 | medium | ddd | twitch mixes chat, broadcast, identity | architecture.md | T-120 |
| ARCH-011 | medium | boundary | Anonymous capability assertions; three port names | architecture.md | T-095 |
| ARCH-012 | medium | god-file | cli.go split map | architecture.md | T-060 |
| ARCH-013 | medium | god-type | runner 20-field god struct | architecture.md | T-126 |
| ARCH-014 | medium | ddd | TUI receives 9 Helix ports | architecture.md | T-120 |
| ARCH-015 | medium | boundary | Whole Config with secrets in TUI; sync writes | architecture.md | T-121 |
| ARCH-016 | medium | duplication | Setting value sets scattered; doctor imports UI | architecture.md | T-078 |
| ARCH-017 | medium | ddd | Channel primitive obsession | architecture.md | T-082 |
| ARCH-018 | medium | boundary | sendquota hidden global dependency | architecture.md | T-113 |
| ARCH-019 | medium | smell | chatservice run god function; blocking callback | architecture.md | T-068, T-039 |
| ARCH-020 | medium | god-file | storage/credentials.go god file | architecture.md | T-063 |
| ARCH-021 | medium | test | Test doubles in production packages | architecture.md | T-049 |
| ARCH-022 | medium | duplication | Private-file and lock primitives duplicated | architecture.md | T-074 |
| ARCH-023 | low | boundary | Secret kernel inside auth | architecture.md | T-079 |
| ARCH-024 | medium | god-file | irc client.go god file | architecture.md | T-116 |
| ARCH-025 | low | god-file | render/message.go mixed | architecture.md | T-064 |
| ARCH-026 | medium | ddd | Language conflicts; stringly transports | architecture.md | T-001, T-081 |
| ARCH-027 | low | docs | Architecture docs drift | architecture.md | T-001 |
| ARCH-028 | low | test | Test god files and cross-layer fixtures | architecture.md | T-178 |
| ARCH-029 | medium | boundary | runtimeauth/runtimeapp import helix | architecture.md | T-108 |
| ARCH-030 | low | smell | producer.Config function soup; scope literals | architecture.md | T-110, T-086 |
| ARCH-031 | medium | correctness | Overflow coverage semantics differ | architecture.md | T-096 |
| PERF-001 | critical | performance | History append scans channel per reply | performance.md | T-015, T-017 |
| PERF-002 | high | performance | Moderation JSON scans; rewrites redacted rows | performance.md | T-015, T-017 |
| PERF-003 | high | performance | Every message rebuilds backlog in Update | performance.md | T-018, T-154 |
| PERF-004 | high | performance | One Update and View per message | performance.md | T-155 |
| PERF-005 | medium | performance | visibleChatRowBlocks copies 416-byte messages | performance.md | T-152 |
| PERF-006 | high | performance | Row cache invalidated each minute; wholesale clear | performance.md | T-153 |
| PERF-007 | medium | performance | Animation-off renders twice | performance.md | T-156 |
| PERF-008 | medium | performance | Reveal frames rebuilt; fixed 20ms tick | performance.md | T-124 |
| PERF-009 | medium | performance | Color math per visible row | performance.md | T-157 |
| PERF-010 | low | performance | theme.For recomputed per call | performance.md | T-157 |
| PERF-011 | medium | performance | Sidebar styles every channel; selection off-screen | performance.md | T-160 |
| PERF-012 | medium | performance | Styled strings never cached | performance.md | T-158 |
| PERF-013 | medium | correctness | Stripe parity flips on head trim | performance.md | T-045 |
| PERF-015 | medium | performance | Attachment queue 100; overflow ends capture | performance.md | T-098 |
| PERF-016 | low | performance | Unprepared SQL per record | performance.md | T-103 |
| PERF-017 | low | performance | Moderation forces re-read of whole batch | performance.md | T-103 |
| PERF-018 | low | performance | Filters re-classify every rebuild | performance.md | T-161 |
| PERF-019 | low | performance | Debug attrs built when disabled | performance.md | T-162 |
| PERF-022 | low | performance | RawTags cloned and retained (needs-check) | performance.md | T-161 |
| PERF-023 | low | performance | Bitrate O(window) trim per message | performance.md | T-162 |
| PERF-024 | low | performance | ReadMemStats every second | performance.md | T-162 |
| PERF-025 | medium | test | Cold benchmarks; no CI perf gate | performance.md | T-010 |
| PERF-029 | low | performance | Render cache-miss path allocates heavily | performance.md | T-163 |
| PERF-031 | high | performance | message_id lookups skip partial index | performance.md | T-014 |
| TEST-001 | high | test | No characterization net for code moved first | tests-site.md | T-008 |
| TEST-002 | high | test | Tests read private fields directly | tests-site.md | T-006 |
| TEST-003 | high | god-file | shell_test.go 3168 lines | tests-site.md | T-056 |
| TEST-004 | medium | smell | Shared fakes in unrelated test files | tests-site.md | T-005 |
| TEST-005 | medium | boundary | live_chat_test mixes adapter and shell | tests-site.md | T-048 |
| TEST-006 | medium | test | Real-time waits in reconnect tests | tests-site.md | T-174 |
| TEST-007 | high | god-file | cli_test.go 2678 lines | tests-site.md | T-061 |
| TEST-008 | medium | test | CLI reads process env directly | tests-site.md | T-130 |
| TEST-009 | medium | duplication | Copy-pasted CLI test scaffolding | tests-site.md | T-013 |
| TEST-010 | medium | boundary | Test doubles compiled into production | tests-site.md | T-049 |
| TEST-011 | medium | concurrency | irc package-level session factory | tests-site.md | T-114 |
| TEST-012 | medium | god-file | irc_client_test.go 1258 lines | tests-site.md | T-117 |
| TEST-013 | high | test | No whole-frame goldens; stale screenshots | tests-site.md | T-007 |
| TEST-014 | medium | test | Published schemas untested | tests-site.md | T-012 |
| TEST-015 | high | boundary | Boundaries enforced by two ad-hoc tests | tests-site.md | T-002 |
| TEST-016 | medium | build | No file-size ratchet | tests-site.md | T-003 |
| TEST-017 | low | duplication | Terminal-bounds assertion copy-pasted | tests-site.md | T-005 |
| TEST-018 | low | test | Multi-scenario mega-tests | tests-site.md | T-176 |
| TEST-019 | medium | concurrency | No goroutine-leak checks | tests-site.md | T-175 |
| TEST-020 | medium | security | Pages build job has deploy perms | tests-site.md | T-004 |
| TEST-021 | medium | docs | Site content contradicts code | tests-site.md | T-169 |
| TEST-022 | medium | security | Inline CSS/JS; no CSP | tests-site.md | T-073 |
| TEST-023 | medium | accessibility | Keyboard focus, skip link, mobile nav | tests-site.md | T-170 |
| TEST-024 | medium | accessibility | Site text contrast below AA | tests-site.md | T-170 |
| TEST-025 | low | accessibility | Site semantics and motion | tests-site.md | T-170 |
| TEST-026 | low | performance | Site image dims, eager SVGs, og:image | tests-site.md | T-171 |
| TEST-028 | low | smell | Walkthrough script smells | tests-site.md | T-171 |
| TEST-029 | medium | test | irc tests write lease files into $HOME | tests-site.md | T-011 |
| TEST-030 | medium | ddd | Published language scattered over four packages | tests-site.md | T-177 |

### Rejected or merged findings (no task)

| ID | Lane | Reason |
| --- | --- | --- |
| SHELL-024 | app-shell | Duplicate of SHELL-005. |
| SHELL-025 | app-shell | Refuted: send/reconnect outcomes are logged; the rejoin-failure gap is folded into SHELL-008 (T-039). |
| SEC-020 | security | Merged into SEC-008 (T-041). |
| DATA-033 | data | Taste only. |
| UI-027 | render | Presets data file: rejected as taste. |
| TEST-027 | tests-site | Taste only. |
| PERF-014 | performance | Duplicate of DATA-016 (T-097). |
| PERF-020, PERF-027 | performance | Target LiveChatClient, which is dead code (deleted by T-048). |
| PERF-021 | performance | Duplicate of NET-011 (T-118). |
| PERF-026 | performance | Duplicate of SHELL-002/SHELL-010. |
| PERF-028 | performance | Duplicate of DATA-001/002/003/006. |
| PERF-030 | performance | Duplicate of NET-012 (T-116). |
| (CLI) capitalized errors | cli | Taste only; never numbered. |

---

## 9. Critic notes

A completeness critic checked this plan against the lane files and the code at b7702a9. Each check was run with a script or `grep`. Edits were made in place. This section lists what changed and what is still open.

### 9.1 Checks and results

| Check | Result |
| --- | --- |
| Every lane finding id appears in the section 8 index | Pass. 299 lane headings, 299 index rows, 13 rejected/merged ids listed. No duplicates. |
| Every index row maps to an existing task; every task is referenced | Pass (178 of 178). |
| Task **Findings** lines agree with the index | 5 secondary references were missing from the index. Fixed (see 9.2 item 9). |
| Dependency graph is acyclic | Pass. 8 forward references (for example T-097 -> T-099) are legal and not cycles. |
| Builds green incrementally | One missing edge: T-063 edits the `internal/cli/credentials.go` that T-060 creates. Fixed. T-075 and T-082 named `internal/config/config.go`, which T-065 splits first. Fixed. |
| No two tasks in one wave share a file | **Failed** in the old 7.3 table: 50+ same-wave pairs shared a file. The table is recomputed (9.2 item 1). The new table has zero overlaps except `CHANGELOG.md`, which is now an explicit shared append-only file. |
| Hot-file table is complete | **Failed.** Rows were missing about 70 tasks that edit those files (for example `internal/cli/cli.go` was missing T-019, T-021, T-042 and T-063). Rows were regenerated. |
| Split maps cover every top-level symbol | `cli.go`: 64 of 64. `shell.go`: 9 declarations were missing (const blocks, `shellTabs`, tint constants, `var _ tea.Model`). Added to 4.1. `live_chat.go`: 8 `LiveChatClient` methods (806-950) and the error var block were missing. The error vars have production callers, so deleting them would break the build. Added to 4.4. |
| Target tree has no cycles and respects the layer rules | The tree has no cycles. The layer rules contradicted table 3.3 in six places, and `internal/assets` was missing. Fixed (9.2 items 4-6). |
| Verification commands are real | `scripts/profile-tui.py --check`, `scripts/release-dry-run.sh --skip-docker`, `BenchmarkTUIWorkload`, `scripts/verify-action-pins.py`, `go tool staticcheck|govulncheck|cover|nm` and `shellcheck` all exist. `actionlint` is not installed, and T-004 already says "if installed". The gates were missing the environment isolation from `docs/development.md`. Added to 5.1. |
| Claims about code (spot-check) | 12 checked. 11 true: `shellModel` has 51 fields and 300 methods in 38 files; `shellLayout` has 35 fields; `irc.Client` has 23 fields; `runner` has 20 fields; SHELL-011 (overlay booleans at `shell.go:130-139`), FEAT-006 (`components.go:269`), SEC-005 (`debug.go:64-71`, `WithSecrets` only in `login.go`), SEC-004 (`config.go:334` plain `os.Open`), CLI-005 (`cli.go:487` + `producer_bootstrap.go:127`), ARCH-022 (`owned` returns false in history and true in sendquota), NET-004 (`rate_limit.go:71-72` commits before `reserveSend`), FEAT-012 (`shell.go:2717-2718`, `filter_list.go:73-74`), DATA-016 (blocking send at `attachment.go:82`, `SetMaxOpenConns(1)` at `store.go:142`). 1 wrong: `channelState` has 26 fields, not 28 (counted with `go/ast`). The lane's own grouping lists 26, and the old 4.3 table named a non-existent `groupSeq` field. Fixed. |

### 9.2 What the critic changed

1. **7.3 waves recomputed.** The rules are dependencies, phase order, file disjointness (brace expansion, globs), hot rows, and at most one `internal/app` task per wave in phases 3 and 6. The algorithm text is in 7.3, and the table is a fixed point of it. Phase 1 now has 5 waves. Phase 5 has 14. Phase 6 is serial (19 waves) because of the existing `internal/app` cap. The critical path is unchanged (16 tasks).
2. **6.0 lane rule clarified.** Lanes name ownership and review skills. They do not limit parallelism; file overlap does. The old text said "one agent per lane at a time", but its own wave table broke that rule.
3. **6.0 hot-file table regenerated.** Rows now run in wave order and are complete. Conditional `*` notes are kept. `CHANGELOG.md` is declared a shared append-only file with a conflict rule.
4. **3.1 layer table made consistent with 3.3:**
   - `automation/fromtwitch` moves to L2 as pure translation, because `capture` (L2) imports it.
   - `doctor` moves to L3 as a read-only diagnostics adapter. It may import `config` and `storage`.
   - The adapter-to-adapter exception list now includes `irc`/`eventsub` -> `sendquota` and `debuglog`.
   - L4 now has explicit exceptions for `app` -> `config`, `debuglog` and `assets`.
   - L5: `cli` may import `config`, `output`, `debuglog`, `doctor` and `theme`. It must never import `bootstrap`, because bootstrap imports cli and the reverse edge would be a cycle.
   - New known compromise: `credentials` -> `storage` and `config`. T-107's own design uses `storage.CredentialRecord.WithRefreshedTokens`, `storage.Describer` and `config.TwitchConfig`.
5. **`internal/assets` added.** It exists at b7702a9 (used by `app/emote_picker.go`, `emote_lookup.go`, `mock_source.go`, `shell.go` and `cli/cli.go:261`) but was missing from the context map, 3.1, 3.2 and 3.3. It is now an L3 adapter in the Presentation context with its own 3.3 row.
6. **3.4 knownViolations seed completed** from `go list` at b7702a9. The old list missed 13 denied edges, each now mapped to its removing task: `app -> auth|automation|chatservice`, `animation -> render`, `cli -> animation|assets|sendquota`, `config -> twitch`, `output -> twitch|textsafe`, `producer -> sendquota`, `runtimeauth -> twitch/jsonbody|sendquota`.
7. **4.1, 4.3, 4.4 split maps completed** as described in 9.1. `channelState` is corrected to 26 fields in 3.5, 4.3 and the SHELL-009 index row.
8. **Task fixes:**
   - T-048 step 2 keeps and moves `ErrReconnectUnavailable`, `ErrReconnectInProgress` and `ErrLiveChatClientClosed`.
   - T-048's accept grep now uses word boundaries. The plain `grep LiveChatClient` would always match the kept `ErrLiveChatClientClosed`, so it could never pass.
   - T-063 now depends on T-060.
   - T-075 and T-082 now point at the post-T-065 `config` files.
   - T-118 targets `internal/app/history_chat.go`, because `internal/livechat` does not exist until T-095, which runs later.
9. **Section 8 index** lists the partial secondary tasks: SEC-002 (T-050), SEC-017 (T-078), DATA-004 and CLI-009 (T-096), SEC-010 (T-107).
10. **5.1 gates:**
    - Added the credential- and XDG-isolating environment block from `docs/development.md`.
    - Added the checkpoint smoke commands. Without a TTY, `chat --mock` prints one frame and exits (`mock_source.go:39-41`).
    - Noted that `profile-tui.py --check` needs `rg` and that its timing budgets only bind on comparable hardware.

### 9.3 Open questions (none blocks phase 0)

| # | Question | Affects | Critic default |
| --- | --- | --- | --- |
| 1 | `app -> assets`: keep it as a declared exception, or add a consumer-owned `emoteLookup` port in `app` with `assets.EmoteIndex` injected by bootstrap? No task does the latter today. | 3.1, 3.3, T-132 | Keep the exception. Revisit after T-132. |
| 2 | Relax the "one `internal/app` task per wave" cap in phase 6 for disjoint pairs (for example T-142 with T-143, T-144 with T-133)? | 7.3 phase 6 (19 serial waves) | Keep the cap. A human may approve pairs whose files are disjoint and that rename no `shellModel`/`channelState` fields. |
| 3 | Which task removes `producer -> sendquota`: T-110 (`Quota` port) or T-113 (`Store`)? Neither task's Accept says so. | 3.3, 3.4 | needs-check. Add the import check to T-110's Accept when it is implemented. |
| 4 | Does `output` keep sanitising with `textsafe` after T-099? | 3.3 `output` row | needs-check. If it does, allow `textsafe` in 3.3 rather than seeding a violation. |
| 5 | Replace the `credentials -> storage/config` compromise with a `credentials.Store` port over `auth.Credential`? | 3.1, T-107 | Defer until after T-104/T-107. |
| 6 | T-112 and T-110 both list `internal/producer/ports.go` (new) in consecutive waves. | 5.0 -> 5.1 | Whichever lands first creates the file. The second rebases. No dependency added. |
| 7 | Moving `doctor` to L3 in 3.1 is a critic decision. | T-001 (ADR 0011) | The ADR author confirms or puts it back in L2 with an explicit `config`/`storage` exception. |
| 8 | The wave computation treats globs such as `internal/cli/*` and `internal/app/*_test.go` as touching every matching file. That is conservative and serialises some phase-5 cli work. | 7.3 | Narrow a task's **Files** glob to real paths when the task starts, then recompute. |

### 9.4 Not checked

- Lane evidence beyond the 12 spot-checks. The other 287 findings are taken as written.
- Phase-internal step correctness (for example whether each T-1xx step list compiles as described). Only file-level ordering was checked.
- `go test`, `-race`, staticcheck and govulncheck were not re-run. The plan's claim that the gates are green at b7702a9 is unverified by the critic.
- Whether every task's **Files** list is complete. The waves are only as good as those lists. 7.1 step 2 still asks each agent to compare its files with in-flight work.

## 10. Phase 0 implementation notes (2026-11-28)

Phase 0 (T-001..T-013) landed on branch `refactor/deep-review-phase0`. This section records what implementing it taught us. Where it conflicts with an earlier section, this section wins.

### 10.1 New tasks

#### T-179 - build: bump Go toolchain to a patched release (security)
- **Phase** 1 | **Lane** LI + LC | **Effort** S | **Depends on** none
- **Findings** new (found at checkpoint C0 by `go tool govulncheck ./...`)
- **Evidence** `govulncheck` reports GO-2026-6859 (`net/http@go1.27.2`, fixed in go1.27.4) and GO-2026-6809 (`crypto/x509@go1.27.2`, fixed in go1.27.3), both with reachable traces. The issue predates the review; `main` at b7702a9 has the same `toolchain go1.27.2`.
- **Files** `go.mod` (`toolchain`), `Dockerfile` (`GO_VERSION`), `snap/snapcraft.yaml` (channel comment and workaround), `docs/development.md`, `docs/docker.md`, `docs/release.md`, `docs/adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md` (verification date), `CHANGELOG.md`
- **Steps**
  1. Verify the latest stable patch on go.dev/dl, and check that the matching `golang:<ver>-bookworm` image and the Snap Store Go channel both exist.
  2. Update every pin above in one commit. Record the verification date in ADR 0006.
  3. Re-run `go tool govulncheck ./...` and `scripts/release-dry-run.sh --skip-docker`.
- **Accept** govulncheck reports no reachable standard-library vulnerabilities.
- **Verify** `go version` inside the module shows the new toolchain; `go tool govulncheck ./...` exits 0.

#### T-180 - fix(schemas): declare emitted fields in published JSON schemas (behavior: docs contract)
- **Phase** 1 | **Lane** LK | **Effort** S | **Depends on** T-012
- **Findings** new (found by the T-012 contract tests)
- **Evidence**
  - `automation.Record` emits 7 properties that `docs/schemas/event-v1.schema.json` does not declare: `delivery_id`, `fragments`, `reason`, `source_channel`, `source_message_id`, `target_message_id`, `target_user_id`.
  - `history.Status` emits `captures_truncated` and `gaps_truncated`, which `history-status-v1.schema.json` does not declare.
  - TEST-014's claim that Record has 28 json fields matching 28 schema properties is wrong: it has 35.
- **Files** `docs/schemas/event-v1.schema.json`, `docs/schemas/history-status-v1.schema.json`, `docs/schemas/fixtures.jsonl`, `internal/automation/contract_test.go`, `internal/history/contract_test.go`, `CHANGELOG.md`
- **Steps** Declare each property, with its type and when it is present. Add fixture lines that exercise them. Empty `recordFieldsMissingFromEventSchema` and `statusFieldsMissingFromSchema`.
- **Accept** both allowlists are empty and the contract tests pass.

#### T-181 - refactor(irc): inject channel-lease reservation into irc.Client
- **Phase** 5 (fold into T-114 if convenient) | **Lane** LD | **Effort** S | **Depends on** T-011
- **Findings** TEST-029 (premise corrected)
- **Evidence** The `$HOME` leak came from `Client.Connect` in `internal/twitch/irc/client.go`, which calls `sendquota.ReserveChannels` and offers no seam. It did not come from `producer_test.go:78`. T-011 contained the leak with a package `TestMain` in `producer_test.go` that points `XDG_STATE_HOME` at a temp dir.
- **Steps** Add a `ReserveChannels` func field (or a small interface) on the irc client options, defaulting to `sendquota.ReserveChannels`. Use a stub in `irc_client_test.go`. Move `TestMain` to `main_test.go`, or delete it once no test needs it.
- **Accept** irc tests pass without the `TestMain` guard; the T-011 `$HOME` check still passes.

### 10.2 Changes to existing tasks

- **T-165:** add the pair Solarized Light body text on Canvas to its scope. T-009 measured it at 3.64:1 (below 4.5:1). No UI finding covered it; it sits in `knownLow` as "unfiled (found by T-009)". Canvas sits behind the splash, theme settings and pane labels. T-165's accept line ("matrix passes for all 57 presets") is unreachable without it.
- **T-110:** must also add a factory seam to `newProducerDelivery`. Until it does, transport selection cannot be tested; T-008 covered only the paths that fail before network use.
- **T-098:** move `TestAttachmentSurvivesBurst` from `internal/history/ingest_scaling_test.go` to `internal/capture/burst_test.go`.
- **T-014:** three subtests of `TestMessageIDLookupsUseIdentityIndex` skip until T-014 lands. A guard requires the new SQL to appear in the package source.
- **T-158:** set `viewAllocBudget` (placeholder 0). The baseline is 41,248 allocations per warm View, recorded in `docs/tui-performance.md`.
- **T-010 Verify regex:** `-run 'Budget|Scaling|Plan|Moderation|Burst'` does not match 5 of the plan's own test names. Run the tests by name instead.
- **Perf baselines** in `docs/tui-performance.md` and `docs/history-performance.md` came from a heavily loaded host (load average about 100). Re-measure them on an idle machine before any phase 1 or phase 7 task uses them as its "before" figure.

### 10.3 Current-behaviour pins that phase 1 must flip

T-008 pinned these as today's behaviour. Each test carries a comment naming its finding. The fixing task must change the assertion, not delete it.
- SHELL-019: backspace deletes one rune, not one grapheme.
- SHELL-005:
  - a recorder without `Fail` loses errors silently;
  - a recorder without `Loss` records no overflow gap;
  - LiveChatClient reports a recorder failure as "connected".
- SHELL-007: a full moderation stream blocks `handle`, which stalls capture.
- SHELL-028 / SHELL-008: a hanging rejoin holds Reconnect for 30s, and the error is swallowed.
- CLI-004: an invalid `--account` exits 4.
- CLI-003: `newAcknowledgedSender` bypasses the `r.producerDelivery` seam.

### 10.4 Guardrail facts for later agents

- `internal/archtest` holds 32 known import violations, each naming its owning task. Third-party imports are limited by deny lists, not strict allowlists (open decision: tighten to allowlists?).
- Budgets apply to `_test.go` files too: 800 lines per file, 60 lines per function, 5 parameters. Never raise an entry in `budgets.json`. Run `go test ./internal/archtest -run Budget -args -ratchet` only to lower entries after a split, and review the diff.
- `scripts/check-test-coupling.sh` ratchets `updated.(shellModel)` casts (baseline 245) and `activeChannelState()` calls (baseline 317) in app tests. New app tests use `shellHarness` (`internal/app/harness_test.go`).
- Whole-frame goldens live in `internal/app/testdata/views/` and are exempt from whitespace checks through `.gitattributes`. Regenerate them with `go test ./internal/app -run ViewGolden -update`, only in commits flagged `behavior:`.
- `internal/paths` owns every XDG and home path. Add new paths there.

### 10.5 Phase 1 findings (2026-11-28)

Phase 1 implementation surfaced the items below. Each new task gets the next free id. Phases follow plan §5: a correctness or security fix goes into the next open wave of its lane, and test work goes with T-174.

#### New tasks

| Task | Type | Lane | Depends on | What and why | Source |
| --- | --- | --- | --- | --- | --- |
| T-182 | fix(history) | LF | T-017 | `open()` leaks the writer lock and DB connection on every refusal. The named result `s` is nil, so the deferred `Close` does nothing, and a retry in the same process gets `ErrWriterBusy`. The DATA-003 claim was false. | T-016 |
| T-183 | fix(security) | LG | none | The redactor over-redacts: errors read "exchange Twitch OAuth code: <redacted> returned HTTP 400", probably because `credentialKeyPattern` matches `code: Twitch`. Also sanitise centrally in `cli/login.go printLoginError` and the doctor printer. | T-040 |
| T-184 | fix(cli) | LC | none | `twi setup --non-interactive` saves config-file channels without `twitch.ParseChannel`. The invalid-channel notice echoes input without `RedactDisplayValue`. | T-043 |
| T-185 | docs | LI | none | `docs/config.md:114-115`, `docs/auth.md:272-273` and `docs/architecture.md:108` still say "exact modes". Change to "0600/0700 or stricter". Note the setgid-directory edge case: the `chmod 700` hint does not clear setgid. | T-020 |
| T-186 | fix(cli) | LC | none | `newProducerDelivery` does not map `irc.JoinRefusedError` to an exit status (it reports 0). | T-034 |
| T-187 | fix(app,irc) | LA + LD | none | `app` `isRateLimited` ignores `twitch.ErrSendQueueFull`. The irc `Depart` fail-fast enqueue still closes the session on a full queue during PART. `requireConnected` is checked before queueing (TOCTOU). | T-032 |
| T-188 | fix(config) | LL | none | Hand-edited theme colours (`theme_accent = "fff"`) reach lipgloss unnormalized. lipgloss reads `fff` as no colour and `123456` as ANSI 123. Normalize at config load with `theme.NormalizeHex`. | T-042 |
| T-189 | fix(runtimeauth) | LG | none | `runtimeauth/manager.go` builds credential-safe errors without a cause. Wrap the cause as T-035 did, with redacted text. | T-035 |
| T-190 | perf(history) | LF | T-182 | The inline deleted-notice check in `appendRecord` should use the `event_deleted_notice` index (pin it with `assertNoChannelScan`). `internal/cli/history.go:37` duplicates the 168h retention default; use the history default. | T-017, T-016 |

#### Folded into existing tasks

- **T-174** (test hygiene) now also covers:
  - Make `eventsub TestDirectedHandoverRetainsOldNotifications` deterministic. It flaked once at load 36.
  - Remove the real ~2s sleep in `helix TestHelixUsersClientRateLimitLikeResponse`.
  - Fold the `irc/normalize_escape_test.go` field walker into `twitch/adaptertest.AssertDisplaySafe`.
  - Find the `internal/cli -race` flake seen once at load ~50 (re-run at C1 with `-count=5`).
- **T-138:** must cut `channelState` fields. A one-time raise to 27 (`headGroupSeq`, T-045) was approved.
- **T-057** (stream_info/status split): also moves the status bar helpers into `status_bar_metrics.go`. This is the deferred step 4 of T-026.
- **T-066:** delete `storage.ProbeWritableDir`, which has no callers since T-046.
- **NET-015 / T-090** (eventstream): surface `eventsub.MalformedNotifications()`.

#### Decisions recorded

- **Budgets.** `fix`, `feat` and `perf` commits may raise `package-lines:` entries, by the net lines the fix needs, stated in the commit body. A `refactor` commit may raise them by new-file header overhead only. File, func, params and type entries never rise, except the one approved `channelState` raise.
- **History migrations** run under the caller's context, not open()'s 10s startup timeout, because a 1M-row upgrade takes about 13s. An interrupted upgrade rolls back.
- **Race and timing.** Wall-clock budget tests skip under `-race` as they do under `-short`. Scaling tests take the best of three samples.
- **Moderation SLO.** A single ban costs 6–7 ms at 50k rows. A batch of 10 bans that each redact 400 rows has p99 about 270 ms. Rewrite the `docs/history-performance.md` SLO per transaction kind at T-152.
- **Accepted risks.** OAuth state is visible on the browser's argv (SEC-008/SEC-020). Two identical concurrent IRC sends can both pass the local duplicate check; Twitch rejects the second.

#### Checkpoint C1 (2026-11-28): passed

Phase 1 is done: T-014..T-047 and T-179..T-190, except T-180 (schema drift). T-180 was missed at C1 and landed in Phase 3 (fix(schemas) commit).

All gates ran in the isolated env, and every one passed:
- gofmt, vet, `go test ./...`, `go test -race ./...`
- `-race -count=5 ./internal/cli`. The earlier flake did not reproduce.
- `TestReplyIngestDoesNotScaleWithStoreSize` and `TestModerationCostIsIndexed` in non-short mode
- view and render goldens under `TZ=Asia/Tokyo`
- staticcheck, govulncheck ("No vulnerabilities found"), `go mod tidy`
- archtest, the coupling ratchet (243/317), the workflow, site and pin scripts
- `$HOME` isolation
- smoke commands, `git diff --check`, `release-dry-run.sh --skip-docker`

Follow-ups noted after §10.5 was written:
- **T-087:** `internal/cli/history.go` hard-codes the `"1GiB"` budget; export `history.DefaultMaxBytes`. The auth Redactor lacks the `Authorization: OAuth <token>` pattern that debuglog has.
- **T-121:** must move `config/theme_colors.go` together with `ResolveTheme`.
- **T-173:** document the invalid theme-colour warning.

### 10.6 Phases 2–3 (2026-11-28)

#### Checkpoint C3: passed

Phase 2 (T-048..T-051) and Phase 3 (T-052..T-073) are done. So are the new tasks T-180 and T-191..T-197, and the early test-hygiene slice T-174a.

All gates ran in the isolated env, and every one passed:
- gofmt, vet, `go test ./...`, `go test -race ./...`
- view, render and doctor goldens under `TZ=Asia/Tokyo`
- staticcheck, govulncheck ("No vulnerabilities found"), `go mod tidy`
- archtest, the coupling ratchet (243/317), the workflow, site and pin scripts
- `$HOME` isolation
- smoke commands, `git diff --check`, `release-dry-run.sh --skip-docker`

Non-test files over 600 lines: only `theme/presets.go` (720, data table) and `twitch/irc/client.go` (753, split in phase 5 by T-114..T-116). The C3 test count baseline is 1242 `Test*` functions.

God files removed in phases 2–3: `app/shell.go`, `app/live_chat.go`, `cli/cli.go`, `cli/cli_test.go`, `app/shell_test.go`, `storage/credentials.go`, `render/message.go`, `config/config.go`, `irc/normalize.go`; plus `doctor.go`, `app/misc.go` and `app/stream_info.go` reduced to small files.

#### New tasks done during phases 2–3

| Task | What | Source |
| --- | --- | --- |
| T-191 | A reconnect with an already-cancelled context no longer stops the live session. | T-048 |
| T-192 | A failed reconnect returns a credential-safe error. | T-048 |
| T-193 | A failed first start returns redacted text and keeps the auth hint. | T-192 |
| T-194 | Login flags moved to `login_flags.go`; explicit parameters; exit 2 for an unknown capability pinned (already true). | T-062 |
| T-196 | Helix screen errors (Stream Info, Markers, Clip, category search, follow list) are redacted, with Helix-specific auth wording. | T-059 |
| T-197 | The auth Redactor covers `Authorization: OAuth <token>`; debuglog reuses it. | T-183/T-196 |
| T-174a | Load-flaky tests fixed. This found and fixed a real EventSub handover bug: in-flight notifications on the old socket were dropped. History scaling tests now count pages read, and wall-clock budgets run only with `TWI_PERF_BUDGETS=1`. | T-038/T-051 |

#### New task, still open

| Task | Type | Lane | Depends on | What |
| --- | --- | --- | --- | --- |
| T-195 | refactor(app) | LB | T-146 | Stream info state machine. First move the stream info tests (`stream_info_test`, `category_picker_test`, `components_test`, `view_golden_test`) onto `shellHarness` or accessors. Then add `asyncStatus` and the values array, and cut `streamInfoState` below 16 fields. |

#### Folded into existing tasks

- **T-149:** also move `shellModel.selfBroadcasterID` into `broadcaster.go` (wrapper type).
- **T-080:** fold the duplicated "gap if observed, then reconnect" pair and the duplicated startup-readiness-timeout emit in `chatservice`. Add a compile-time check that `eventsub.Client` implements the chatservice capability interfaces, if import rules allow it.
- **T-090:** use `eventsub.Config.Now` in tests. Replace the `1<<20` decode literal. Add a `closeSocket` helper so `run` drops to 60 lines or fewer.
- **T-095:** `app.ChatClient` has no production implementer; decide whether to keep or remove it. Check other app start paths (`NewHistoryChatSource`) for errors that carry tokens.
- **T-105/T-110:** add a token-URL seam so the `sharedIRCRefresh` glue (Persist error to `OnOAuthRefresh`) can be tested. The runtimeauth Validate-triggered refresh does not update the credential holder when it adopts another process's token (pre-existing).
- **T-132:** `configureStoredRuntimeAuth` is called from `live_data.go` and `producer_bootstrap.go`.
- **T-173 (docs):**
  - fix stale references to `cli/cli.go` and `cli/runtime_auth.go` in ADR 0011;
  - note that the site swatches need JavaScript;
  - document the invalid theme-colour warning.
- **T-174 (rest):**
  - the helix real sleep;
  - the `internal/cli` `-race` flake (did not reproduce at C1 or C3);
  - CLI-033 import regrouping in `live_data.go`, `consume*.go`, `history.go`, `output/encode.go`.
- **SHELL-013 (T-141 or similar):** rename `layout.miscHeight`, `miscContentHeight` and `miscFramed` to body geometry.
- **FEAT-027 remainder (T-147):** `err.Error()` to `debuglog.Err` in app debug, and an event-name const block.

#### Decisions recorded in phases 2–3

- **Display-queue overflow** in `ServiceChatSource` drops the newest message; the deleted `LiveChatClient` dropped the oldest. Kept as is.
- **Reveal frames** now group with the previous author by the same `EqualFold` rule as settled rows (T-054 fix).
- **Accepted risks:**
  - the `http.Header` `%v` form (`map[Authorization:[OAuth x]]`) is not redacted;
  - a letters-only `code: value` is not caught by the redaction pattern (explicit secrets still are).
- **Process.** A `refactor` commit may raise `package-lines:` by the header overhead of new files, and by the const-block and import lines that a move needs. A behaviour step that needs test edits is split out of a move task into its own task.

### 10.7 Phase 4 (2026-11-29)

#### Exit check: passed

Phase 4 (T-074..T-092) is done, plus the follow-up T-078b. Exit criteria:
- **No Phase 4 alias remains.** The only `type X = Y` in production is `twitch.TokenScope = auth.Scope`, which predates the review.
- **knownViolations removed:** doctor → render/animation/theme, debuglog → auth, app → auth, cli → animation and runtimeauth → sendquota.
- **No `Flock` outside `privatefs`.** `knownFlockSites` is empty.
- The full suite is green.

New kernel packages:
- `privatefs`, with ADR 0013 and the trusted-symlink-ancestor rule after an adversarial review;
- `termtext`;
- `display`;
- `secret`;
- `twitch/eventstream`, with one drop-oldest Sink.

New typed vocabularies:
- `chatservice.GapReason`
- `automation.Transport`
- `twitch.AssetKind`
- `twitch.Role`
- the `twitch.Channel` cap and `ErrInvalidChannel`
- the auth scope constants
- the cli exit codes

Behaviour fixes shipped in phase 4, each with a CHANGELOG line:
- EventSub overflow drops the oldest event.
- EventSub emote and badge asset refs now match IRC.
- Login-less authors are coloured by user ID, and labels are trimmed.
- State directories behind a trusted symlink work again; untrusted ancestry and `..` targets are refused.
- `--request-timeout` bounds every Helix call; a repeated pagination cursor stops the walk.
- EventSub subscriptions are created through Helix, four at a time.
- `twi login` exits 7 when the credential store fails; chat UI and authorization exit codes are consistent.
- The `--request-timeout` help text is accurate.

#### New tasks

| Task | Type | Lane | Depends on | What |
| --- | --- | --- | --- | --- |
| T-198 | feat(chatservice,app) | LK + LA | T-080 | Surface `eventsub.MalformedNotifications()` through a capability interface that chatservice reads and the app status line or debug log shows. Never route it through `DroppedEvents`, which would report false `upstream_overflow` gaps. |
| T-199 | fix(cli) | LC | T-087 | Pass the IRC chat `live chat: %v` and `start Twitch IRC chat: %v` prints through `config.RedactDisplayValue`. Chat exits 7, not 1, when saved credentials fail to load, as produce and consume do. consume/record keep exit 4 for a runtimeauth store failure: that is the ADR 0007 contract, so document it rather than change it. |
| T-200 | refactor | LK + LG + LI | T-081, T-079 | Domain cleanup bundle: `automation.Transport.IsReader()` replaces the 4 hand-written checks; constants for the time sources (`irc_server`, `eventsub_envelope`) and record types (`message`, `notice`, `user_notice`); a `secret.Secret` GoString that prints `secret.Secret(<redacted>)`; the glossary says `AuthorKey` is trimmed and compared with EqualFold, not lowercased; `docs/development.md` drops "filesystem probes used by diagnostics" for storage. |

#### Folded into existing tasks

- **T-098/T-100:** `history.Query.Channels` stays `[]string` because of the cursor fingerprint (ADR 0008); type it with the history ports.
- **T-121:** config channel parse-once, and removing `config -> twitch`.
- **T-128:** the cli double parse in `validateDataOptions` and `makeDataReader`.
- **T-131/T-159:**
  - type `animationMode` as `display.MotionMode`;
  - `defaultTextStep` now lives in `animation/text_step.go`.
- **T-114/T-116 (irc split):**
  - the irc and sendquota `io.ErrShortWrite` checks could share a helper;
  - consider a compile-time check that `irc.Client` implements the chatservice reader capabilities.
- **T-147:** followed-channels does not mark an incomplete list.
- **T-173 (docs):** ADR 0013 records the credential owner check as an open change.

#### Decisions recorded in phase 4

- **privatefs ancestry rule:**
  - every directory holding a path component must be owned by the user or root, and not other-writable unless sticky;
  - group write is allowed (user-private-group umask 0002);
  - a `..` after a name in a symlink target is refused;
  - a relative path is joined onto the real working directory.
  - The group-write swap risk remains documented in ADR 0013.
- **Redaction:** SEC-016 over-redaction (`authcode:`, `unicode: y`, `status code: 500`) is kept as the secure default.
- **CLI-004:** the pin is satisfied at command level; every command rejects an invalid `--account` with exit 2.
- **Budgets:** besides new-file headers, a `refactor` may raise `package-lines:` by the import lines that a retype or a move needs, stated in the commit body.

### 10.8 Phase 5 (2026-11-29)

#### Checkpoint C5: passed

Phase 5 (T-093..T-132) is done, plus the new tasks T-201..T-204 and the follow-ups T-002b, T-107b and T-126b. Full gates pass in the isolated env (plan §5.1):
- gofmt, vet, `go test ./...`, `go test -race ./...`, staticcheck, govulncheck ("No vulnerabilities found"), `go mod tidy` with no diff;
- view, render, doctor and cli goldens under `TZ=Pacific/Kiritimati`;
- archtest, the coupling ratchet (243/317), the workflow-permission, site and action-pin scripts;
- the HOME isolation check, the smoke commands (`--help`, `chat --mock`, `doctor`, `config path`, `logout --local-only`), `git diff --check` and `scripts/release-dry-run.sh`.
- Test count: 1659.

C5 accept criteria, all met:
- `go list -deps ./internal/app` has no `history/sqlite`, `storage`, `twitch/irc|helix|eventsub` or `output`.
- livechat, capture, chatservice and producer have no `charm.land` dependency.
- runtimeauth and runtimeapp do not import helix.
- The `"upstream_overflow"` literal appears only in `chatservice/gap.go`.
- cli imports no irc, helix, eventsub or history/sqlite. `TestOnlyBootstrapImportsTransportAdapters` makes `internal/bootstrap` the only production importer of transport adapters.

Non-test files over 400 lines, all grandfathered in `budgets.json`: `theme/presets.go` (720, data table), `auth/oauth.go` (489), `app/channel_state.go` (469, T-138), `animation/text.go` (434).

#### What phase 5 built

- **New packages:** `livechat` (chat sources out of app), `capture` (one Recorder for the TUI and `twi record`), `history/replay`, `history/historytest`, `history/sqlite` (the SQLite adapter; the `history` root is domain only), `broadcast` (+`broadcasttest`, one `Session` over nine ports), `credentials` (Resolve, Holder, rotation, `LoginService`, `DeviceLoginService`), `bootstrap` (composition root).
- **Context moves:** identity and token-validation types to `auth`; `twitch` now imports no internal package; `producer` returns an `Outcome` over named ports; `runtimeauth` takes an injected validator, refresh and env; `config` no longer imports `theme`.
- **cli:** command table generating usage and completion; runner of 7 fields in 5 dependency groups; injected process environment (178+ cli tests parallel); `cli.New(bootstrap.Dependencies(environ)).RunContext(ctx, cli.Process{...})`.
- **Budget:** `package-lines:internal/cli` ended at 5068. It peaked at 5785 after accepted raises (see decisions); T-132 moved composition out.

Behaviour fixes and features shipped in phase 5, each with a CHANGELOG line:
- One capture Recorder applies the ADR 0008 addendum gap rules on both paths; `twi record` writes one storage-failure gap; `--record-history` no longer pauses chat during a write; the recorder survives bursts (bounded at 1,224 queued events).
- `twi chat` redacts its IRC start and terminal errors; every chat path exits 7 when saved credentials cannot load.
- Token managers (`runtimeauth`, `runtimeapp`) never hold their lock across network I/O; concurrent refreshes share one grant on a detached context; `twi chat` keeps one token manager per session.
- A refresh saves expiry, token type, scopes and update time; the credential holder follows a token another process saved; a refreshed token is saved only over the token it replaced; login and logout take the per-store credential lock.
- `twi logout` (and `account remove`) revoke the bare access token at Twitch, then delete; exit 4 when revocation is unconfirmed.
- `--help` to stdout, exit 0, everywhere; flag errors and usage to stderr.
- `twi chat`/`twi login` warn about setting values twi cannot use; `twi doctor` lists them.
- `twi setup` drops repeated default channels.
- The IRC "could not save refreshed credentials" warning names only its own refresh.

#### New tasks (all done in phase 5)

| Task | Type | What |
| --- | --- | --- |
| T-002b | refactor(archtest) | Split `imports_test.go` (804 lines) into engine, rule tables and known-violation files. |
| T-107b | refactor + fix | Login flows into `credentials`; remove the error-smuggling Persist wrapper (SEC-012 step 4). |
| T-126b | refactor(cli) | Drop the produce account shim; `DeliverySettings` and the `openDelivery` seam. |
| T-201 | test(capture) | `TestRecorderPartChannelLeavesOthersHealthy` raced under `-race` (wait condition also true before capture opened). |
| T-202 | fix(runtimeapp) | App-token `Tokens` held its lock across network I/O (T-108's pattern). |
| T-203 | fix(cli) | `twi setup` saved duplicate channels as typed. |
| T-204 | fix(auth,runtimeauth,runtimeapp,credentials,cli) | Four findings of an independent security review: revoke sent the `oauth:`-prefixed token; a failed save let the next refresh adopt the stale saved token; a shared refresh ran on the first caller's ctx; a rotation save could overwrite a concurrent login/logout (now compare-and-swap plus the per-store lock). |

#### Open follow-ups for later phases

| Item | Owner |
| --- | --- |
| `cli -> storage` edge: needs a `credentials.Store` port (`credentials.Opener` returns `storage.CredentialStore`; cli login/logout/account use storage record types). | new task T-205 (phase 6 or 9; not app-facing, may run in parallel with phase 6) |
| cli package is 5068 lines against T-132's ≤ 4,000 target; the rest is command code. | T-205 / T-174 |
| Typed `ReaderRequest.Channels` (double parse): parsing first would report an invalid channel before missing credentials on `chat --transport eventsub`, so it is a behaviour change. | fix task if wanted |
| `newIRCClient` wrapper returns `irc.NewClient` straight through as an interface (typed-nil risk; pre-existing). | T-174 |
| Validate-path IRC token save failure goes to the debug log only; `irc.Config` lacks a non-fatal hook. | phase 7/9 irc follow-up |
| runtimeauth tests still use ~20 `t.Setenv` (a zero `Env` means the process env). | T-174 |
| `UIPreferences` mode fields are still strings. | T-144 |
| Capture heartbeat/prune use the cancellable ctx; no queue high-water mark exposed. | T-152 era |
| Other capture `eventually` waits may share T-201's flaw; 1s deadlines on slow CI. | T-174 |
| Flakes: cli `TestFutureUntilFollowDrainsFinalInterval` (60 ms window), `TestOpenBrowserSucceedsWhenCommandExitsZero` (ETXTBSY with parallel exec). | T-174 |
| No test for the livechat per-channel `Healthy` health path. | T-174 |
| `twitch.EventDropCounter` lives in `errors.go`. | small move, any phase |
| `logout --local-only` with nothing saved prints "Deleted the saved credentials". | T-174 |
| Docs: README/auth.md client-secret-required-for-refresh, `docs/config.md` doctor cache probe and new warnings, ADR 0011 historical "until T-110" text, stale irc `doc.go` callback comments. | T-206 (done; the irc `doc.go` comments were already fixed by T-172) |
| main `run(ctx, args, signals) int` with a no-subprocess signal test; `send_transports_test` passes the real `os.Environ()`. | T-174 |
| Notify throttle per-key map never pruned (bounded by channels × kinds). | T-152 era |
| Producer ignores `lease.Errors()`; lease leak window between opening and storing a lease. | T-174 |
| Selection vs reply target (FEAT-026 step 4, §7.5): j/k selection sets `composer.replyTo`, so picking a message to inspect also arms reply mode. If selection should not imply reply, add `channelState.selectedMessageID`, have inspect read it, and have `r` copy it into `replyTo`. T-146 recorded it and changed nothing. | human decision, then a `feat(app)` task |
| Palette "Clear local chat" vs ctrl+l (FEAT-010 step 5): ctrl+l asks before it clears, the palette row clears at once. T-147 kept that, treating "find the row, press enter" as the deliberate second step, and documented it beside the row in `command_registry.go`. For parity, route the row through the ctrl+l confirmation (note that `pendingClearChat` is disarmed by any key but ctrl+l). | human decision, then a `feat(app)` task if parity is wanted |

#### Decisions recorded in phase 5

- **ADR 0008 addendum** rules 2/4/5 (T-096) are the canonical capture-gap semantics; T-097 implemented them.
- **Layering:** the `twitch` root is the L1 value kernel (imports no internal package), so `config -> internal/twitch` (root only) is an allowed edge. `cli -> history/sqlite` was temporary and is gone. Only `bootstrap` (and `cmd/twi`) import transport adapters.
- **Budgets:** `package-lines:internal/cli` raises were accepted case by case where a refactor replaced closures or long parameter lists with named types, or moved code in from another package: T-095 +73, T-111 +68, T-126 +150, T-121 +12, T-109 +2, T-108 +4 (moved lines). T-132 paid them back (5785 → 5068). `-ratchet` rewrites `package-lines` upward too; review its diff.
- **Exit codes:** `twi logout` exits 4 when Twitch does not confirm the revocation (the credentials are still deleted) and 7 when the store cannot be opened, locked or deleted. consume/record keep exit 4 for a runtimeauth store failure (ADR 0007).
- **Data commands keep the strict channel parser** (ADR 0007 JSONL diagnostics); the producer record channel keeps `twitch.ParseChannel`.
- **Obsolete steps:** T-111's oversized-record receipt (already correct since b7702a9); T-101 step 7 (`app/boundary_test.go`; folded into archtest).
- **Infeasible without a behaviour change:** ARCH-013's single generic `sendingSource` (the app asserts optional capabilities on its source); T-121 channel parse-once (changes pinned `WriteNonSecretFile` output).
