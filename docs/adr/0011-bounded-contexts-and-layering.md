# ADR 0011: bounded contexts, layering, and allowed imports

Status: accepted 2026-11-28. Supersedes the composition part of
[ADR 0010](0010-explicit-accounts-and-shared-live-runtime.md) (the cli runner
constructing concrete adapters); the rest of ADR 0010 stands. Replaces the
target structure in [PLAN.md §9](../../PLAN.md#9-architecture-and-code-structure).

Task ids (`T-nnn`) and finding ids (`ARCH-nnn`, `SEC-nnn`, ...) refer to the
restructuring plan from the 2026-11-28 architecture review
(`docs/review/00-master-plan.md`). That plan holds per-task steps and
acceptance criteria; this ADR holds the decisions they implement.

## Context

Nothing written down mapped the bounded contexts or the allowed dependency
direction. Every extraction so far (`chatservice`, `producer`, `runtimeauth`,
`history`) was placed case by case. At commit `b7702a9`:

- `internal/app` (15,072 non-test lines) mixes the Bubble Tea shell with chat
  adapters (`service_chat.go`, `service_irc.go`), recording orchestration and a
  SQLite history reader. `shellModel` has 51 fields and 300 methods.
- `internal/cli` (5,394 lines) is both command adapter and composition root and
  imports every Twitch adapter directly.
- `internal/history` mixes domain values, ports, replay and the SQLite adapter.
  The public `automation.Record` DTO doubles as the storage schema.
- PLAN.md §9 proposed `internal/bootstrap`, `internal/chat`,
  `internal/history/sqlite` and `internal/output/schema_v1.go`. None exist.
  `internal/chat` was replaced by `chatservice` + `producer` + `sendquota`; the
  bootstrap package was dropped in favour of the ADR 0010 per-invocation runner,
  which has since grown into a 20-field locator.
- Only two package-local boundary tests exist (`internal/twitch`,
  `internal/chatservice`) and there is no size ratchet, so any split can regress.

The import graph has no cycles, `twitch` is a near-leaf (imports only `auth`),
and the adapters `twitch/irc`, `twitch/helix` and `twitch/eventsub` already
point inward. The structure is worth keeping; it needs a written target and a
test that holds it.

## Decision

`twi` stays a modular monolith: one binary, no services, no plugin system, no
DI framework. Packages follow bounded contexts, and dependencies point inward:
domain <- application <- adapters and UI <- composition root. A package is
created only when a task moves code into it; nothing is created empty.

The vocabulary for each context is defined in [the glossary](../glossary.md).

### Context map

| Context | Subdomain class | Packages at `b7702a9` | Target packages | Relationship |
| --- | --- | --- | --- | --- |
| **Chat** (read side: connect, join, receive, moderate; write side: send from the TUI) | core | `twitch` (chat model), `chatservice`, `twitch/irc`, `twitch/eventsub`, `app/service_chat.go`, `app/service_irc.go`, `app/chat.go`, dead `app/live_chat.go` | `twitch` (pure model), `chatservice` (session runtime), `livechat` (Source/Sender ports and adapters consumed by the TUI), `twitch/irc`, `twitch/eventsub`, `twitch/eventstream` | Adapters are an anti-corruption layer from Twitch wire formats to `twitch.Event`. `livechat` is customer of `chatservice`. |
| **Automation / Producer** (headless send and consume contract) | core | `producer`, `sendquota`, `automation`, `output`, `cli/produce*.go`, `cli/consume*.go` | `producer` (Outcome, ports), `sendquota` (Store/Limiter), `automation` (published language, leaf), `automation/fromtwitch` (translation), `output` (encoders only) | `automation` is the published language for external consumers (JSON Schemas in [`docs/schemas`](../schemas)). |
| **Recording / History** (durable capture, coverage, cursors, replay) | supporting | `history` (all of it), `cli/record.go`, `cli/consume_history.go`, `app/history_chat.go`, `app/recording.go` | `capture` (Recorder use case), `history` (domain values, ports, replay), `history/sqlite` (adapter) | Today conformist on `automation.Record` as storage schema. Target: `history.StoredRecord` wraps the published record; `capture` translates `chatservice.Event`. |
| **Broadcast metadata** (channel info, markers, clips, followers, stream status) | supporting | Helix-shaped ports in `twitch` (`channel.go`, `marker.go`, `clip.go`, ...), `app/broadcaster.go`, `twitch/helix` | `broadcast` (types, ports, `Session`), `twitch/helix` (adapter) | Conformist to Helix naming. `broadcast.Session` hides the nine ports from the TUI. |
| **Identity & Access** (OAuth login, credentials, refresh, validation, app tokens) | generic | `auth`, `storage`, `runtimeauth`, `runtimeapp`, `cli/credential_holder.go`, `cli/runtime_auth.go`, credential parts of `cli/cli.go`, IRC refresh code | `secret` (kernel), `auth` (credential value types, OAuth protocol client, TokenEndpoint), `credentials` (resolution, rotation, persistence use cases), `storage` (credential file store), `runtimeauth`, `runtimeapp` | One credential model (`auth.Credential`) crosses the context. Adapters reveal secrets only at the wire. |
| **Presentation** (TUI) | supporting | `app`, `render`, `animation`, `theme`, `emoji`, `textsafe`, `assets` | `app` (shell and routing), `app/{chatview,timeline,markers,streaminfo,themesettings,palette,pickers}`, `render`, `reveal`, `animation` (text effects), `theme`, `display` (vocabulary leaf), `assets` (emote metadata adapter, unchanged) | Customer of `livechat`, `broadcast` and `capture` through consumer-owned interfaces. |
| **Configuration** | generic | `config` | `config` (file adapter, typed settings, diagnostics), `display` for mode vocabularies | `config` does not import UI packages. |
| **Diagnostics** | generic | `doctor`, `debuglog` | `doctor` (checks registry), `debuglog` (logger, secure file open) | `doctor` is a read-only consumer of config, `paths` and `auth` token validation. `debuglog` opens its log through `privatefs`. |
| **Platform kernel** (shared, small, explicit) | generic | copies spread over storage, history, sendquota, config, cli; `textsafe`, `emoji` | `privatefs`, `paths`, `termtext`, `secret`, `textsafe`, `emoji` | Shared kernel: stdlib (plus `x/sys` in `privatefs` and `x/ansi` in `termtext`) only, no domain types. |

The "Packages at `b7702a9`" column is a snapshot of that commit. Some files
it names are gone: `cli/cli.go`, `cli/runtime_auth.go` and
`cli/credential_holder.go`. Credential resolution now lives in
`credentials` (T-107); the holder moved there too and was removed on 2026-12-18.
The runtimeauth and transport wiring lives in `bootstrap` (T-132).

Relationships to keep explicit:

1. Twitch IRC, EventSub and Helix wire formats -> adapters (ACL) -> `twitch`
   model. Adapters own display sanitisation.
2. `chatservice` -> `livechat` (customer/supplier). `livechat` never imports UI.
3. `chatservice.Event` -> `capture` (translation) -> `history.CaptureWriter`
   port -> `history/sqlite`. `capture`'s retention runs through
   `history.Pruner`; `history.Writer` is both plus `Close`.
4. `twitch.Event` -> `automation/fromtwitch` -> `automation.Record` (published
   language).
5. Presentation consumes `livechat.Source`, `broadcast.Session` and preference
   ports. It never imports `history/sqlite`, `storage`, `twitch/irc`,
   `twitch/helix` or `twitch/eventsub`.
6. Identity has one `auth.Credential` model. Adapters reveal secrets at the
   wire only.
7. Shared kernels (`secret`, `privatefs`, `paths`, `termtext`, `textsafe`,
   `emoji`, `display`) are small, stdlib-based and jointly owned. Anything
   larger is duplicated per context instead.
8. IRC `Connect` does not reconnect; `internal/chatservice` owns the
   reconnect policy (T-172).

### History stores the published record

`history` keeps storing `automation.Record`, wrapped in `history.StoredRecord`
(sequence plus published record, T-100), instead of introducing a
history-owned row type now. A separate row type is deferred until an on-disk
schema change forces it. Until then a change to `automation.Record` is also a
history storage change and must respect ADR 0007 and ADR 0008.

### Layers

| Layer | Packages | Rule |
| --- | --- | --- |
| L0 Kernel | `secret`, `textsafe`, `emoji`, `termtext`, `display`, `paths`, `privatefs`, `automation` | Stdlib only, plus `golang.org/x/sys` (`privatefs`) and `github.com/charmbracelet/x/ansi` (`termtext`, for cell width and grapheme segmentation only). `emoji` reads emoji presentation from a table generated from pinned Unicode data, not from a library. No internal imports except `secret` from others in L0, and `secret` -> `textsafe` (`Redactor.RedactDisplay` strips terminal controls before redacting, T-183). `automation` imports nothing internal. |
| L1 Domain | `twitch` (chat model), `auth` value types (`Credential`, `SavedCredential`, `Scope`, `RefreshResult`, `TokenIdentity`, `TokenValidationResult`, `AuthorizationGrant`) | May import L0. No I/O packages (`net`, `net/http`, `os/exec`, `database/sql`) in `twitch`. |
| L2 Application | `chatservice`, `livechat`, `capture`, `producer`, `credentials`, `runtimeauth`, `runtimeapp`, `broadcast`, `history` (root: domain values, ports, policy), `history/replay`, `automation/fromtwitch` (pure translation, no I/O) | May import L0, L1, and other L2 packages by declared edge (table below). Never imports adapters (L3) except through ports defined in L2 (declared exception: `credentials` -> `config` for `TwitchConfig`; the earlier `credentials` -> `storage` sentinel exception was closed by moving `auth.ErrUnsupportedCredentialPlatform` to L1). Never imports UI (L4), composition (L5), `charm.land/*`, `modernc.org/sqlite`, `github.com/gempir/*` or `github.com/coder/websocket`. |
| L3 Adapters | `twitch/irc`, `twitch/helix`, `twitch/eventsub`, `twitch/eventstream`, `twitch/jsonbody`, `auth` OAuth protocol files (`oauth.go`, `device.go`, `tokenendpoint.go`), `history/sqlite`, `storage`, `output`, `notify`, `config`, `debuglog`, `sendquota`, `assets` (emote metadata, public asset cache), `doctor` (read-only diagnostics) | Implement L2 ports. May import L0, L1, and the L2 package whose port they implement (for its types only). Never import UI or composition. Adapters do not import each other except: anyone may import `twitch/jsonbody` and `twitch/eventstream`; `twitch/irc` and `twitch/eventsub` may import `sendquota` (permits); `doctor` may import `config` (read-only checks). |
| L4 Presentation | `app`, `app/*` subpackages, `render`, `reveal`, `animation`, `theme` | May import L0, L1 and L2 ports (`livechat`, `broadcast`). Never imports L3 or L5, with three declared exceptions for `app` and `app/widget` only, as their rows list: `config` (UI preference types; `app` takes `config.ShellSettings`, never `config.Config`), `assets` (`EmoteIndex`), `notify` (`Throttle` only, a pure rate limit, `app/widget`; delivery goes through app's `SystemNotifier` port, T-125). `app/<sub>` never imports `app`. |
| L5 Composition | `bootstrap`, `cli`, `cli/parse`, `cli/account`, `cli/dataflags`, `cli/historycmd`, `cmd/twi` | `bootstrap` wires adapters into application services and into `cli.Dependencies`. `cli` parses flags and maps errors to exit codes. It imports L2 and L4 entry points (`app.RunClientWithOptions` and `app.RunMockWithOptions`, `theme` presets for the `profile` command) and its own port types, never L3 except `config`, `output`, `debuglog` and `doctor` (enforced since T-132; `storage` since T-205, see Composition root). `cli/parse` and `cli/account` hold the shared flag parser and the login, logout, account and setup commands (T-132); `cli/dataflags` holds what the data commands share and `cli/historycmd` the history commands (2026-12-18). `cli` never imports `bootstrap`: bootstrap imports cli, and the reverse edge is a cycle. `cmd/twi` imports `cli` and `bootstrap` only. Nothing else imports L5. |

Amendment 2026-12-18: `termtext` measures and segments text with
`github.com/charmbracelet/x/ansi` grapheme width instead of `uniseg`. lipgloss
joins and sizes the frame, and the shell checks it, with x/ansi. Below
U+30000 uniseg disagreed on keycaps (`1\uFE0F\u20E3`: 1 cell against 2), on
75,090 code points followed by VS16 (U+FE0F) and on 434 single code points
(U+2630 1 cell against 2, U+2E3B 4 against 1). A row cut exact by one
measure was too wide by the other, so one chat message with a keycap wrapped
the 80x24 frame to 39 lines. `termtext` may import x/ansi for cell width and
grapheme segmentation only; `textsafe` and `emoji` keep uniseg. A package
whose row denies charm libraries through its imports cannot take `termtext`.

Amendment 2026-12-18 (reveal): `reveal` cuts text into typewriter units with
`termtext.Clusters`, the clusters the renderer measures and wraps, and its
row denies uniseg. The two segmenters disagree on Indic conjuncts: uniseg
splits `क्षि` into `क्` and `षि`, x/ansi keeps it whole. With uniseg,
`नमस्ते क्षि` revealed in 7 steps against 5 rendered clusters, and two frames
drew half a conjunct that the finished row never shows. Production code now
imports uniseg in `emoji` and `twitch/irc` only. `twitch/irc` keeps it in
`sanitize.go` for wire-length truncation: it cuts outbound text to Twitch's
limit in runes, a wire rule rather than a cell layout. Text typed in the TUI
reaches it already capped at x/ansi cluster boundaries by the composer
(`app/widget/line_editor.go`).

Amendment 2026-12-18 (Unicode data): supersedes "`textsafe` and `emoji` keep
uniseg" in the first amendment above, and the reveal amendment's note that
`emoji` and `twitch/irc` import uniseg. No production package imports uniseg
now. The reason is one segmentation model, not upstream maintenance.

- `emoji` is stdlib only. A lone base is an emoji when the sender adds FE0F
  or when it has Emoji_Presentation=Yes. `presentation_table.go` holds those
  code points as sorted ranges. `gen_presentation.go` (`go generate
  ./internal/emoji`) writes it from a pinned copy of the Unicode 17.0
  `emoji-data.txt` in `internal/emoji/testdata`, and a test re-reads that
  file and checks every code point against the table. The old check was
  uniseg measuring the base as two cells, but cell width is not
  presentation. uniseg v0.4.7 has Unicode 15.0 tables, so 14 Unicode 16 and
  17 emoji (U+1FAE9 🫩, U+1F6D8 🛘 and 12 more) were text, and 43 wide
  enclosed ideographs that are not emoji, such as U+1F200 🈀 and U+1F210 🈐,
  were emoji chips. Text-default symbols that x/ansi measures as two cells,
  such as U+2630 ☰ and U+3030 〰, stay text unless the sender adds FE0F.
- `twitch/irc` cuts outbound text to Twitch's limit on clusters from
  `github.com/clipperhouse/uax29/v2/graphemes`, the segmenter under x/ansi,
  so the wire cut and the composer's `termtext` cap agree. uniseg v0.4.7 has
  no Indic conjunct rule (GB9c): a `/me` whose wire text crossed 500 runes
  inside `क्ष` went out ending in `क्` and a dangling virama. uax29 was
  already linked through x/ansi; it becomes a direct requirement, not a new
  module.
- The `reveal` row keeps its uniseg deny. `termtext`, `textsafe`, `emoji` and
  `display` stay separate packages. Since 2026-12-18 no test imports uniseg
  either: the width oracles measure with `termtext` and x/ansi, so uniseg is
  an `// indirect` requirement that lipgloss pulls in.

Known compromises:

- `auth` holds both identity value types (L1) and OAuth HTTP flows (L3) in one
  package. Do not split it unless a cycle forces it. The import test treats
  `auth` as L1 for importers and allows its `net/http` and `twitch/jsonbody`
  use.
- `credentials` (L2, T-107) returns `config.TwitchConfig` from `Resolve`;
  the edge `credentials -> config` is declared. The earlier `credentials ->
  storage` compromise (for `storage.ErrUnsupportedCredentialFilePlatform`) is
  closed: the sentinel moved to `auth.ErrUnsupportedCredentialPlatform` (L1),
  and `storage.ErrUnsupportedCredentialFilePlatform` aliases it.
  Amendment 2026-11-29 (T-205): `credentials.Store` (load, save, delete an
  `auth.SavedCredential`) is the port to a saved-credential store, with the
  optional `credentials.Describer` (`Label`, `Location`; the location keys
  the store's credential lock). The record moved from `storage` to
  `auth.SavedCredential`, and the account-name rule to
  `auth.ValidateAccountName`, so `storage` implements the port structurally
  and still imports no L2 package.
  As built: `Resolve(ctx, base, open, account)` takes a store opener, so
  open and load failures share one tolerance rule; `PersistRotation` and
  `ReloadSaved` back the `runtimeauth` Persist and Reload hooks, and
  Persist receives the whole `auth.RefreshResult`; `Holder` learns rotated
  secrets through its own `SecretSink` port, so `credentials` does not
  import `debuglog`. The cli keeps flag parsing, printing and the login
  flows (`LoginService` is not extracted yet).
  Amendment 2026-12-18: `credentials.Holder` is removed. A live
  chat's credentials are its one `runtimeauth.Manager`, which bootstrap
  builds (`cli.Dependencies.NewChatAuth`, or an EventSub chat's first
  reader into `cli.SessionAuth`, ADR 0010) and which its transports or
  readers, Helix features and `--allow-send` delivery share.
  `credentials.SecretSink` stays: the managers bootstrap builds learn every
  token they install through it, and `credentials` still does not import
  `debuglog`. `auth.Credential.WithRotatedTokens`, which only the holder
  used, is removed with it.

### Composition root

`internal/bootstrap` is the composition root (T-132). It builds adapters
and application services and hands them to `cli` through cli-owned port types.
This supersedes the part of ADR 0010 that made the cli runner construct
concrete adapters. The runner stays: it is the per-invocation command adapter
that tests override, and ADR 0010's rule against shared mutable globals still
holds.

Amendment 2026-11-29 (T-132), as built:

- `cli.Dependencies` is the port: the headless reader (`NewReader`), the
  producer delivery (`OpenDelivery`), the live IRC transport
  (`NewChatTransport`), the chat UI's Helix features
  (`NewLiveClientOptions`), the token validator, the system notifier and
  the history store openers. Since 2026-12-18 it also builds the live IRC chat's token manager
  (`NewChatAuth`): `NewChatTransport` takes the manager,
  `NewLiveClientOptions` takes its `Token`, and the chat's `OpenDelivery`
  receives it as `DeliverySettings.Session`. An EventSub chat's `NewReader`
  builds its manager into `ReaderRequest.Session`, and its `OpenDelivery`
  receives that one. `HistoryReadStore` and `HistoryWriteStore` are
  cli-owned interfaces over the `history` ports. `cmd/twi` runs
  `cli.New(bootstrap.Dependencies(environ)).RunContext(ctx, process)` with
  one `os.Environ()` for both.
- The runner keeps its seams. `newRunner(deps, environ)` fills their
  defaults from `Dependencies`, and cli tests replace a seam or wire
  `testDependencies`, which fail on any network adapter.
- `cli` still resolves config and saved credentials; bootstrap builds
  transports, token managers and stores over what cli resolved.
- bootstrap injects the runner's environment: refresh locks
  (`runtimeauth.Config.Env`), one `sendquota` Store for every client, and
  the default history path. No adapter it builds reads the process
  environment.
- Only `internal/bootstrap` may import `twitch/irc`, `twitch/helix`,
  `twitch/eventsub` and `history/sqlite` (archtest
  `TestOnlyBootstrapImportsTransportAdapters`). Nothing imports bootstrap
  except `cmd/twi`; bootstrap imports cli, so cli can never import it.
- Amendment 2026-11-29 (T-205): cli no longer imports `storage`.
  `cli.Dependencies` carries `OpenCredentialStore(env, account)` (a
  `credentials.Store`; an empty account is the default store) and
  `ListAccounts(env)`, which bootstrap backs with the credential file store.
  cli passes the runner's environment, so tests that change it still reach
  the matching store. Login, logout, account and the credential lock work
  on `credentials.Store` and `auth.SavedCredential`.

Amendment 2026-12-01 (T-132): `internal/cli` stays the command dispatcher. Login,
logout, account and setup live in `internal/cli/account`. The shared flag
parser, exit-code values and session-config load live in `internal/cli/parse`,
which imports `theme` for the session-config color warnings. `cli` imports
both. Neither imports `cli` or `bootstrap`. Nothing else imports them.

Amendment 2026-12-18 (`cli/dataflags`): `internal/cli` was 22 lines
under its package-lines budget. What consume, record, produce and history
share moved out unchanged into `internal/cli/dataflags`: the common data flags
and their validation (`dataflags.Options`), the diagnostic writer, the
`--since`/`--until` and `--max-bytes` parsers, the history failure exit
codes, the cancellable output streams, and the connect-timeout and history
budget defaults. It imports `cli/parse` for the exit codes, `automation` for
the diagnostic record, `history` for the storage sentinels, `twitch` for the
channel rules and `output` for the checked writer. `cli` imports it; it
imports neither `cli` nor `bootstrap`, and nothing else imports it.

Amendment 2026-12-18 (`cli/historycmd`): `twi history status`,
`prune`, `upgrade` and `search` moved unchanged into
`internal/cli/historycmd`, which now defines the store ports `ReadStore` and
`WriteStore`; `cli.HistoryReadStore` and `cli.HistoryWriteStore` are aliases
of them, so `cli.Dependencies` and `bootstrap` did not change. As with
`cli/account`, cli bridges the commands with a `historycmd.Hooks` of the
runner's openers, filled when the command starts, and a
`historycmd.Invocation`. The hooks carry the read-only and the
existing-store writer openers only: no history command creates a store.
`consume --history`, `record` and the chat recorder stay in cli.
`historycmd` imports `cli/parse`, `cli/dataflags`, `automation`, `history`
and `output`; it imports neither `cli`, `bootstrap` nor `history/sqlite`, and
only `cli` imports it.

Amendment 2026-12-18 (`history sessions` and `history backup`): the
two commands join `historycmd`, and its hooks gain `OpenSessions`, a
read-only opener of the `historycmd.SessionStore` port (`history.SessionReader`
plus `Close`; `cli.HistorySessionStore` aliases it), and `Backup`.
`cli.Dependencies` gains `OpenHistorySessions` and `BackupHistory`, which
bootstrap fills from `history/sqlite`: the `sqlite.SessionReader` wrapper,
which keeps `Store` within its method budget, and `sqlite.Backup`. A backup
writes a new file at the destination the user names, never at a store path,
so still no history command creates a store. No import edge changed.

### Allowed import edges

Read as "package may import these internal packages". Anything not listed is
denied. Third-party: a package may import directly only the roots its row
lists, and "none" means stdlib and module packages only. The short names are
bubbletea (`charm.land/bubbletea`), lipgloss (`charm.land/lipgloss`), x/ansi
(`github.com/charmbracelet/x/ansi`), uniseg (`github.com/rivo/uniseg`),
uax29 (`github.com/clipperhouse/uax29/v2`), x/sys, x/sync and x/term
(`golang.org/x/...`), gempir
(`github.com/gempir/go-twitch-irc`), coder/websocket
(`github.com/coder/websocket`) and modernc sqlite (`modernc.org/sqlite`).

| Package | May import (internal) | Third-party allowed | Must never import |
| --- | --- | --- | --- |
| `secret` | `textsafe` (`RedactDisplay`, T-079) | none | everything else internal |
| `display`, `paths` | none | none | everything internal |
| `textsafe`, `emoji` | none | none | everything internal |
| `termtext` | none | x/ansi (cell width and grapheme segmentation only) | everything internal, every other UI or adapter library |
| `privatefs` | none | x/sys | everything internal |
| `automation` | none | none | everything internal |
| `twitch` | none | none | `auth` (after T-120), any adapter, `net`, `net/http`, `encoding/json/...` (v1, json/v2 and jsontext), gempir |
| `auth` | `secret`, `textsafe`, `twitch/jsonbody` | none | UI, L2, L5 |
| `chatservice` | `twitch`, `auth` (identity values, T-120) | none | UI, `livechat`, `capture`, `history`, adapters |
| `livechat` | `twitch`, `auth` (identity values, T-120), `chatservice`, `history` (ports only), `automation`, `secret` | none | `app`, `render`, `theme`, `animation`, `charm.land/*`, `history/sqlite`, `twitch/irc\|helix\|eventsub` |
| `capture` | `chatservice`, `history`, `automation`, `automation/fromtwitch`, `twitch` | none | UI, `cli`, `history/sqlite`, adapters |
| `producer` | `twitch`, `auth` (identity values, T-120), `automation`, `textsafe` | none | `runtimeauth`, `sendquota` (both edges removed by T-110), UI, `cli` |
| `credentials` | `auth`, `secret`, `twitch`, `config` (`TwitchConfig` in `Resolve`) | none | UI, `cli`, `storage`, `twitch/irc\|helix` |
| `runtimeauth` | `auth`, `secret`, `twitch`, `privatefs`, `paths` (the refresh lock's state directory, T-075) | x/sync (singleflight) | `twitch/helix`, `twitch/jsonbody`, `sendquota`, UI |
| `runtimeapp` | `auth`, `secret`, `twitch`, `broadcast` (`ModeratedChannelLookup` role proof, T-120); app tokens stay in memory, so no lock or state directory | x/sync (singleflight) | `twitch/helix`, `twitch/jsonbody`, `sendquota`, UI |
| `broadcast` | none | none | adapters, UI |
| `history` (root) | `automation`, `twitch`, `privatefs` (cursor files, T-075) | none | `database/sql`, `modernc.org/sqlite`, `chatservice`, `output`, adapters, UI |
| `history/replay` | `history` | none | `history/sqlite`, UI, `cli` |
| `history/sqlite` | `history`, `automation`, `privatefs` | modernc sqlite, x/sys (free-space check) | UI, `cli`, `chatservice` |
| `doctor` | `config`, `auth` (`TokenValidator`), `paths` (cache directory), `secret` (redacts check details) | x/sys (writable-directory check) | `render`, `animation`, `theme`, `charm.land/*` |
| `twitch/irc` | `twitch`, `auth`, `secret`, `textsafe`, `twitch/eventstream`, `sendquota` (permits) | gempir, uax29 (wire-length truncation) | UI, L2 except `twitch`, `config`, `storage`, `history`, `cli` |
| `twitch/eventsub` | `twitch`, `auth`, `textsafe`, `twitch/eventstream`, `sendquota` (permits) | coder/websocket | UI, L2 except `twitch`, `config`, `storage`, `history`, `cli` |
| `twitch/helix` | `twitch`, `auth`, `secret`, `textsafe`, `twitch/jsonbody`, `broadcast` (the ports it implements, T-120) | none | UI, L2 except `twitch` and `broadcast`, `config`, `storage`, `history`, `cli` |
| `twitch/eventstream`, `twitch/jsonbody` | `twitch` (eventstream only) | none | everything else |
| `storage` | `auth`, `secret`, `privatefs`, `paths` | none | UI, L2 |
| `sendquota` | `twitch`, `privatefs`, `paths` | x/sys | `auth`, UI, L2 |
| `output` | `automation`, `textsafe` (the text format sanitises fields) | none | `twitch`, UI |
| `automation/fromtwitch` | `automation`, `twitch` | none | UI, L2 |
| `config` | `display`, `secret`, `auth` (`TokenCredentials`, T-120), `twitch` (root only: the L1 channel and IRC token rules, T-122), `privatefs`, `paths` | none | `theme`, `twitch/irc\|helix\|eventsub`, UI, `cli` |
| `debuglog` | `secret`, `privatefs` | none | `auth` (after T-079) |
| `notify` | `termtext`, `secret` (redacts notification text before it leaves the process, T-125) | none | UI, L2 |
| `assets` | `twitch` | x/sync (singleflight) | UI, L2, `cli` |
| `theme` | none | none | `app`, `render`, `cli` |
| `render` | `twitch`, `theme`, `textsafe`, `secret` (redacts credential-bearing OSC 8 URL payloads), `emoji`, `termtext`, `display` | lipgloss, x/ansi, xurls (`mvdan.cc/xurls/v2`, strict `http`/`https` OSC 8 links) | `animation`, `reveal`, `app`, L2, adapters |
| `reveal` | `render`, `termtext` (reveal units are its clusters), `display` | none | `app`, bubbletea, uniseg |
| `animation` | `theme`, `termtext`, `display` | lipgloss | `render`, bubbletea, `app` |
| `app` | `termtext`, `textsafe`, `display`, `twitch`, `livechat`, `broadcast`, `render`, `reveal`, `animation`, `theme`, `config` (`ShellSettings` and UI preference types only; `shell_config_test.go` fails a non-test file that names `config.Config` or a `config` function returning one, such as `Default` or a `Load` function, or dot-imports `config`), `assets` (`EmoteIndex`, declared exception), `app/timeline` (T-139), `app/widget`, `app/chrome` | bubbletea, lipgloss, x/ansi, x/term (`IsTerminal`) | `cli`, `bootstrap`, `history/sqlite`, `storage`, `twitch/irc\|helix\|eventsub`, `output`, modernc sqlite, gempir, coder/websocket (these three also through an import) |
| `app/timeline` | `twitch`, `broadcast` (`Follower` for `Roster.ApplyFollowers`), `render`, `reveal` (T-139) | none | `app`, bubbletea (also through an import), lipgloss (its own import; `render` may) |
| `app/widget` | `twitch`, `livechat`, `broadcast`, `render`, `theme`, `config`, `assets`, `notify`, `secret`, `termtext`, `textsafe`, `display`, `app/timeline` | bubbletea, lipgloss, x/ansi | `app`, `cli`, `bootstrap`, `history/sqlite`, `storage`, `twitch/irc\|helix\|eventsub`, `output`, modernc sqlite, gempir, coder/websocket (these three also through an import) |
| `app/chrome` | `app/widget`, `livechat` (`ConnectionStatus`), `theme`, `termtext`, `display` (`MotionMode`) | lipgloss, x/ansi | `app`, `animation`, `debuglog`, `config`, `cli`, `bootstrap`, `history/sqlite`, `storage`, `twitch/irc\|helix\|eventsub`, `output`, modernc sqlite, gempir, coder/websocket (these three also through an import) |
| other `app/<sub>` | none until the package has its own row here and in archtest, which fails a package without one | none | `app` |
| `cli` | `secret`, `textsafe`, `paths`, `automation` (L0); `twitch`, `auth` (L1); `chatservice`, `livechat`, `capture`, `producer`, `credentials`, `runtimeauth`, `history`, `history/replay`, `automation/fromtwitch` (L2 entry points); `app` (`RunClientWithOptions` and `RunMockWithOptions` entries), `theme` (presets for `profile`), `config`, `output`, `debuglog`, `doctor`, `cli/parse`, `cli/account`, `cli/dataflags`, `cli/historycmd` | x/term (`IsTerminal`) | `bootstrap` (cycle), `animation`, `twitch/irc\|helix\|eventsub`, `history/sqlite`, `storage` (since T-205), `sendquota`, `assets`, `notify`, modernc sqlite, gempir, coder/websocket (these three also through an import) |
| `cli/parse` | `config`, `twitch` (channel rules), `debuglog`, `paths`, `secret`, `auth` (account names), `theme` (session-config color warnings) | none | `cli`, `bootstrap`, `twitch/irc\|helix\|eventsub` |
| `cli/account` | `cli/parse`, `config`, `auth`, `credentials`, `secret`, `debuglog`, `display`, `paths` | none | `cli`, `bootstrap`, `theme`, `twitch/irc\|helix\|eventsub` |
| `cli/dataflags` | `cli/parse` (exit codes), `automation` (diagnostic record), `twitch` (channel rules), `history` (storage sentinels), `output` (checked writer) | none | `cli`, `bootstrap`, `twitch/irc\|helix\|eventsub`, `history/sqlite` |
| `cli/historycmd` | `cli/parse`, `cli/dataflags`, `automation` (history_status, history_prune, history_session and history_backup records), `history` (store ports), `output` (record encoders) | none | `cli`, `bootstrap`, `twitch/irc\|helix\|eventsub`, `history/sqlite` |
| `bootstrap` | everything except `app` internals and `cmd/twi`; the only importer of `twitch/irc\|helix\|eventsub` and `history/sqlite` | all | `cmd/twi` |
| `cmd/twi` | `cli`, `bootstrap` | none | everything else |
| `goldentest` | none | none | everything internal; stdlib only, imported by `_test.go` files alone |
| `automation/schematest` | none | jsonschema-go (`github.com/google/jsonschema-go`) | everything internal, so `automation`'s own tests can import it; imported by `_test.go` files alone |
| any production file | | | any `*test` support package (`twitchtest`, `authtest`, `storagetest`, `livechattest`, `historytest`, `broadcasttest`, `adaptertest`, `goldentest`, `automation/schematest`, `archtest`) |

Edges at `b7702a9` that this table denies are recorded as known violations,
each with the task that removes it: `app -> auth` (T-079), `app -> automation`,
`app -> chatservice`, `app -> history` (T-095), `app -> output` (T-099),
`animation -> render`, `animation -> charm.land/bubbletea` (T-123),
`cli -> animation` (T-078),
`cli -> assets|sendquota|storage|twitch/irc|twitch/helix|twitch/eventsub`
(T-132; `storage` by T-205), `config -> theme` (T-121), `debuglog -> auth`
(T-079), `doctor -> render|animation|theme` (T-078),
`history -> database/sql`, `history -> modernc.org/sqlite`,
`history -> paths` (T-102),
`output -> twitch`,
`output -> textsafe` (T-099), `producer -> runtimeauth`,
`producer -> sendquota` (T-110), `runtimeapp -> twitch/helix` (T-109),
`runtimeauth -> twitch/helix`, `runtimeauth -> twitch/jsonbody` (T-108),
`twitch -> auth` (T-120).

That list is the historical seed of the ratchet. Every edge in it has been
removed, or allowed by an amendment below (`output -> textsafe`).
`internal/archtest/imports_known_test.go` is the current list. T-110 removed
the last seed edge, `producer -> sendquota`: the Quota port names `Role` and
`ErrLimited`, and bootstrap maps those onto sendquota.

T-099 moved the record translation from `output` to `automation/fromtwitch`.
The one caller in `app` (`service_chat.go`, the recorder hand-off) now
imports `automation/fromtwitch` instead of `output`, so the known violation
`app -> output` became `app -> automation/fromtwitch`. It leaves `app` with
`service_chat.go` (T-095), which decides whether the translation sits in
`livechat` (amend its row) or behind `capture`. `output` keeps `textsafe`:
its text format must escape and sanitise record fields for the terminal, so
T-099 allowed the edge instead of moving the sanitiser out (plan 9.3 #4).

T-095 moved the chat sources from `app` to `livechat`, and the translation
went with them: `livechat` may import `automation/fromtwitch` until T-097's
`capture.Recorder` observes `chatservice.Event` directly and the import
leaves `livechat`. The IRC source logs failed rejoins; `livechat` imported `debuglog` for its
`Logger` until it got a consumer-owned `DebugLogger` on 2026-12-18.
The history source first read local history through a livechat-owned
`HistoryFeed`, because `history` still linked SQLite; T-101 kept it, since
`livechat -> history` would have made `app` reach `modernc.org/sqlite`
through `livechat`. Once T-102 moved the adapter out of `history`, the
source reads through `livechat.HistoryStore`: `history.Reader` plus the
`Healthy` check of `history.CoverageReader`. `cli` injects the opener.

T-097 added `capture`, the one recorder for `twi record` and
`twi chat --record-history`. It imports `history` for its gap and batch
types. `history` still links SQLite until T-102, so archtest lets `capture`
reach `modernc.org/sqlite` through `history` only; `capture` never imports
it, and T-102 restores the full deny list. The chat UI path then moved
onto it: `livechat` offers every `chatservice.Event` to its consumer-owned
`livechat.Recorder`, which `capture.Recorder` implements, so the translation
to `automation.Record` happens in `capture` and the `livechat ->
automation/fromtwitch` edge is gone. `livechat` does not import `capture`.

T-101 moved the snapshot-then-follow replay from `cli` into `history/replay`
over the `history.Reader` and `history.CoverageReader` ports. The edge
`history/replay -> history` is allowed, but until T-102 moves the SQLite
adapter out of the `history` root it reaches `modernc.org/sqlite` through
`history`'s own known violation. It is recorded as a known violation owned by
T-102, so the ratchet fails as a stale entry once T-102 lands.

T-102 moved the SQLite adapter out of the `history` root into
`history/sqlite`: `Store`, opening and migrations, appends and moderation,
reads, coverage, retention, search, status and the store's private-file
checks. The root keeps the domain: record kinds, policy constants and
defaults, records, queries, gaps, captures, errors, cursors, checkpoints and
the ports. It exports the rules the adapter applies (`KindOf`, the `Is*Kind`
predicates, `NormalizeObserved`, `Redact`, `CheckFile`, `TimeField.Column`,
`Retention.Cutoff`). The known violations `history -> database/sql`,
`history -> modernc.org/sqlite`, `history -> paths` and
`history/replay -> history` are gone, and `capture` has the full deny list
again. `config -> twitch` was not removed but allowed (T-122): once T-120
left `twitch` importing no internal package, its root became the L1 value
kernel, and config uses it to normalize channel names and the IRC OAuth
token form the same way the chat adapters do. Copying those rules into
config would let them drift; the adapters `twitch/irc|helix|eventsub` stay
denied. Until T-132 created `bootstrap`, `cli` opened the stores in
`compose_history.go` under a declared temporary `cli -> history/sqlite`
edge; T-132 moved the file to `bootstrap/history.go` and removed the edge.

T-120 moved the token-validation identity types (`TokenValidator`,
`TokenCredentials`, `TokenIdentity`, `TokenValidationResult`,
`AuthorizationGrant`) from `twitch` to `auth`, which removed `twitch -> auth`.
The packages that named them through `twitch` now import `auth` for those L1
values: `chatservice`, `livechat` and `producer` (L2) and `config` (L3).
The last callers (`cli/chat_live.go` and `livechat/service_source.go`)
switched once T-199 and T-097 landed, the forwarders were deleted, and
`twitch` now imports no internal package.

T-120 also moved the broadcast-metadata types and ports (`channel.go`,
`marker.go`, `clip.go`, `follower.go`, `subscription.go`, `stream.go`,
`game.go`, `user.go`, `followed_channel.go`, `moderated_channels.go`) from
`twitch` to `broadcast`. `twitch/helix` implements those ports, so it may
import `broadcast`; `runtimeapp` reads moderator-role proof through
`broadcast.ModeratedChannelLookup`.

T-139 added `app/timeline`, the first `app` subpackage: the rules of one
channel's chat timeline (ingest, reveal settling, moderation redaction and
the user's own USERSTATE). The shell keeps the storage and implements the
package's `Store`, `Moderated`, `View` and `SelfRoster` interfaces. The
package imports `reveal` for the queue and `render` for the rows it carries,
so it reaches lipgloss through `render`; its own row denies a direct
lipgloss import and denies Bubble Tea even through an import. archtest
gained a `denyDirect` field for the first of those.

Amendment 2026-12-18 (allow lists match the graph): archtest's
`productionRules` granted 31 internal edges that no package had, and the
table drifted the same way, so any of them could land with no test failure
and no amendment here. The rows above and `productionRules` now list only
edges the graph has, and `TestImportAllowlistsAreUsed` fails on an allow
entry that no package its row governs imports. `twitch`, `broadcast` and
`theme` import nothing internal. `livechat` does not import `capture`.
`runtimeapp` keeps app tokens in memory and imports neither `privatefs` nor
`paths`. `doctor` imports no `storage`, `privatefs`, `display` or `twitch`.
Each Twitch adapter has its own row. `app` and `app/widget` have separate
rows: `app` imports neither `capture` nor `history`, and `notify` moved to
`app/widget`, which may not import `animation` or `debuglog`. A new `app`
subpackage needs its own row. Restoring a removed edge amends this table in
the same change.

Amendment 2026-12-18 (third-party column): archtest checked third-party
imports against deny lists only, so eight direct imports had no cell in the
"Third-party allowed" column: x/term in `app` and `cli` (`IsTerminal`),
x/sync in `runtimeauth`, `runtimeapp` and `assets` (`singleflight`), uniseg in
`twitch/irc` (wire-length truncation), and x/sys in `doctor` (the
writable-directory check) and `history/sqlite` (the free-space check). Their
rows now list them, and `doctor` drops the unused "x/term (if used)". Each
rule's `allowThirdParty` is its row's cell: a direct import whose first path
element contains a dot fails unless the row lists its root, and `bootstrap`'s
"all" is the pattern `...`. `cli`, `app` and `app/widget` also deny modernc
sqlite, gempir and coder/websocket through any import; none reaches them.

Amendment 2026-12-18 (`app/chrome`): the shell chrome (the tab strip, the
two-zone status bar and the pane frame title row) moved out of `app` and
`app/widget` into `app/chrome`, so `app` stays under its package-lines
budget. The package draws from plain values the shell copies in
(`chrome.StatusSnapshot`, `chrome.TabBar`, `chrome.PaneTitle`) and returns
strings and hit-test geometry; it holds no state and reads no clock.
`app` keeps the snapshot assembly and hands mouse hit tests the same
`chrome.LayoutTabBar` the renderer draws, so a click and the pill under it
cannot disagree. The row above is its own: it may import `app/widget` for
the run and SGR helpers, and reaches Bubble Tea only through it. The
channel sidebar's rows and footer hint followed (`chrome.SidebarInks`,
`chrome.SidebarRow`); `app` keeps the channel window and the hit test,
which measures `chrome.SidebarClose`. The composer's input card and the help
bar followed too (`chrome.ComposerCard`, `chrome.ReplyChip`,
`chrome.RenderHelpBar`); `app` keeps choosing what the card and the bar show,
and the help hints still come from the `app/widget` keymap table. The theme
page and its preview card moved from `app/widget` last (`chrome.ThemePicker`,
`chrome.ThemePageLines`); `app` keeps the picker state and hands the page the
theme names, the selection and the live palette.

### Enforcement

`internal/archtest` (test-only, run by plain `go test ./...`) enforces this
ADR:

- `imports_test.go` and `imports_rules_test.go` (T-002) encode the
  allowed-edge table, a `knownViolations` ratchet seeded with the edges above,
  a rule that no production file imports a `*test` support package, and a
  rule that only `privatefs` calls `Flock`. A known violation that no longer
  exists fails as a stale entry, and an allow entry that no package its row
  governs imports fails as unused (`TestImportAllowlistsAreUsed`). A direct
  third-party import whose root the row's "Third-party allowed" cell does not
  list fails (`allowThirdParty`).
- `budget_test.go` (T-003) enforces size budgets with a ratchet allowlist in
  `internal/archtest/testdata/budgets.json`: non-test file <= 400 lines, test
  file <= 800, function body <= 60, methods per type <= 25, fields per struct
  <= 15, parameters per function <= 5, non-test lines per package <= 3,750
  (4,000 until iteration 5 lowered it to just above the largest package
  without an entry), and operations per struct type <= 60
  (`type-ops:<pkg>.<T>`, since 2026-12-18): its distinct method names plus the
  package's non-test functions whose first parameter is `T` or `*T`.
  Checkpoint C6 is measured on `type-ops`, not `type-methods`: `app` keeps
  most `shellModel` behaviour in free functions over `*shellModel`, which a
  method count does not see, so turning a method into such a function no
  longer lowers the measure.
- `coupling_test.go` counts, in the same walk, how often the
  `internal/app` tests outside `harness_test.go` reach past `shellHarness`
  into the model: `.m` selectors, `shellModel` type assertions,
  `shellHarness{}` literals, calls of the `newMockModel` and `newLiveModel`
  constructors, of `activeChannelState` and of `.channel(`. Each count is a
  `test-coupling:internal/app.<metric>` key with a budget of 0, held to its
  `budgets.json` entry like a size budget. It replaces
  `scripts/check-test-coupling.sh`, whose grep counts also matched comments
  and strings, and its baseline file.

Entries only ratchet down. A task that earns a lower value lowers the entry in
the same commit.

Amendment 2026-12-18: `app`, `livechat` and `twitch/irc` no longer
import `debuglog`. Each owns the logger interface it uses: `app.DebugLogger`
(`Log`, `Enabled`), `livechat.DebugLogger` (`Log`) and `irc.DebugLogger`
(`Log`, `AddSecrets`), and each treats a nil logger as a no-op;
`debuglog.Logger` satisfies all three and `cli` and `bootstrap` pass it.
`app/widget` no longer imports `reveal`: `NewSystemNotifications` takes a
`now func() time.Time`. `app` takes `config.ShellSettings` (`Config.Shell()`:
UI preferences, session identity, scrollback limit and the debug flag, no
credential) instead of `config.Config`, and an archtest check fails a
non-test file that names `config.Config` or a `config` function returning
one (`Default`, the `Load` functions), or dot-imports `config`.
`app.ClientOptions.Sender` carries the sender the composer submits through,
so `cli` hands the acknowledged Helix sender to the shell instead of
wrapping the source in a type per source kind.

Amendment 2026-12-18, test-only modules: a third-party module that
only tests use still needs a home. `github.com/google/jsonschema-go` is
imported by `automation/schematest` alone (its row above, enforced by
`allowThirdParty`), and `github.com/rogpeppe/go-internal` (`testscript`) by
`cmd/twi/script_test.go` alone. archtest checks the third-party imports of
production files only, so `cmd/twi`'s row does not govern that test file;
neither module is a dependency of the `twi` binary. A new third-party
module, test-only or not, amends this ADR and its archtest row in the same
change.

Amendment 2026-12-19, clickable links in render: `internal/render` adds
`mvdan.cc/xurls/v2` (BSD-3, stdlib-only dependencies) for strict
`http`/`https` URL detection (`StrictMatchingScheme`) and `internal/secret`
(L0 kernel) to redact credential-bearing URLs alongside `internal/textsafe`
before emitting OSC 8 escape sequences. Every wrapped line closes and reopens
its own OSC 8 span so no hyperlink crosses a line break unterminated.
`render` remains UI-only and never imports `animation`, `reveal`, `app`, L2
services, adapters, or `cli`.

### Naming decisions

| Topic | Decision | Why |
| --- | --- | --- |
| TUI chat adapter package | `internal/livechat` | Distinct from `chatservice`; matches glossary "Source". |
| Recorder use case | `internal/capture` | One owner for capture semantics; keeps `history` a ports-and-adapter package. |
| Private-file kernel | `internal/privatefs` with `Lock`, `TryLock` and `LockHeld` | One policy, one lock implementation. |
| Path resolution | `internal/paths` (includes `StateDir`) | Superset of the proposals. |
| Cell math | `internal/termtext` | `animation`, `app`, `notify` and `render` all need it; `notify` and `animation` must not import `render`. |
| Display vocabulary | `internal/display` leaf; `config.Validate` uses it | Removes doctor's UI imports; config stays UI-free. |
| Secret kernel | `internal/secret`; `auth.Credential` uses `secret.Secret` | `debuglog` and `storage` need redaction without the OAuth package. |
| Credential use cases | `internal/credentials` | |
| Exit codes file | `internal/cli/exitcode.go` | |
| Twitch -> record translation | `internal/automation/fromtwitch` | Usable by output, capture and history replay; `automation` root stays a leaf. |
| Composition root | `internal/bootstrap`, introduced last (T-132); cli keeps the runner as command adapter | Removes adapter imports from cli. |
| History source location | `livechat/history_source.go` over the `history.Reader` port with an injected opener | Avoids `history` importing `livechat`. |
| UI-free timeline | `internal/app/timeline` | Matches glossary. |
| Text input | `internal/app/widget/line_editor.go` with `widget.LineEditor` | One file name. |
| Overlay registry | `overlay_registry.go`, interface `overlayPanel` | |
| Size ratchet | Go test in `internal/archtest` | One mechanism, works on every platform. |
| Fakes location | `livechat/livechattest` after T-095; before that `app/fake_chat_test.go` plus a cli-local stub | Avoids an import cycle between `app` tests and `livechat`. |

### Migration order

A strangler sequence of behaviour-preserving moves behind characterization
tests. Moves and behaviour changes never share a commit. Phases group work;
only the checkpoints marked hard are barriers.

| Phase | Goal | Exit |
| --- | --- | --- |
| 0 Guardrails | This ADR and the glossary; `internal/archtest` import rules and budgets; CI least privilege; test helpers, shell harness, whole-frame goldens, characterization tests; test isolation from `$HOME`. | Hard checkpoint C0. |
| 1 Correctness, security, data loss | Fix confirmed bugs against today's layout, each with a failing test first; history ingest cost first. | Hard checkpoint C1. |
| 2 Dead code | Delete `LiveChatClient` and production test doubles. | No `*test` package in the binary's dependencies. |
| 3 God-file splits | Same-package moves until no non-test file exceeds 600 lines (except listed exceptions). | Hard checkpoint C3. |
| 4 Shared kernels | `privatefs`, `termtext`, `display`, `secret`, typed `GapReason` and `automation.Transport`, value types. | No forwarding alias left. |
| 5 Context extraction | `livechat`, `capture`, `history` ports + `replay` + `sqlite`, `credentials`, `broadcast`, `producer` ports, `bootstrap`. | Hard checkpoint C5: `app` imports no SQLite, storage or Twitch adapter. |
| 6 UI model decomposition | `shellModel` <= 15 fields and <= 120 methods; one overlay registry; sub-models own Update/View. | Hard checkpoint C6. |
| 7 Performance | Ingestion and frames independent of backlog size. | Measured with benchstat. |
| 8 Accessibility, UX, site, docs | Readable tokens across presets; docs current. | Contrast and site checks pass. |
| 9 Test hygiene | No real-time sleeps; fixtures within their layer. | Final checkpoint CF. |

## Alternatives considered

- **Keep placing packages case by case.** Rejected: that is how `app` absorbed
  adapters and `history` became conformist on the public DTO.
- **Big-bang rewrite into the target tree.** Rejected: behaviour is solid and
  covered by tests; a rewrite discards that and blocks feature work.
- **Microservices or a plugin framework.** Rejected: one desktop binary with
  no deployment or team boundary that would justify either.
- **A history-owned row type now.** Deferred: no schema change forces it yet,
  and a second mapping layer would add code without a behaviour gain.
- **A bash size-check script (TEST-016).** Replaced by a Go test in
  `internal/archtest`: same behaviour, one mechanism, no extra CI step.

## Consequences

- Every new package or import edge has a stated home. A change that needs an
  edge the table denies amends this ADR in the same change.
- `docs/architecture.md` and `docs/code-style.md` point here instead of
  restating layering rules.
- Import and budget rules fail `go test ./...`, so regressions surface in CI
  without a new tool.
- The known-violation and budget allowlists are debt registers. They only
  shrink.
- `profile` keeps meaning a theme preset (PLAN A25); the CLI command name stays.
