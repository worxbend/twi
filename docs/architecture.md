# Architecture

`twi` keeps Twitch transport, authentication, rendering, assets, storage, and Bubble Tea state separated so each lane can be tested without a real Twitch account or a specific terminal.

## System Shape

`twi` is a modular monolith: one binary whose packages follow bounded contexts,
with dependencies pointing inward (domain <- application <- adapters and UI <-
composition root). [ADR 0011](adr/0011-bounded-contexts-and-layering.md) is the
source of truth for the context map, the layers, and the allowed import edges;
[the glossary](glossary.md) defines each context's terms. The rules are
enforced by the import and budget tests in `internal/archtest` (T-002, T-003).

Context map (arrows are "depends on"). It names today's packages, not a
migration target. [ADR 0011](adr/0011-bounded-contexts-and-layering.md) is the
allowed-edge list.

```text
                        cmd/twi
                           |
                    internal/bootstrap -> internal/cli
       +---------------+-----------+-------------+------------------+
       v               v                         v                  v
 Presentation     Chat                     Automation /       Recording /
 app,             chatservice,             Producer           History
 app/timeline,    livechat                 producer,          capture,
 app/chrome,                               sendquota,         history,
 render, reveal,                           automation,        history/replay,
 animation, theme,                         fromtwitch, output history/sqlite
 assets, notify
       |               |                         |                |
       +-------+-------+-------------------------+----------------+
               v
         Chat domain: twitch  <----  Adapters (anti-corruption layer):
               |                     twitch/irc, twitch/eventsub,
               v                     twitch/eventstream, twitch/helix,
 Identity & Access:                  twitch/jsonbody
 auth, credentials, storage, runtimeauth, runtimeapp
 Broadcast metadata: broadcast (ports); twitch/helix implements them
 Configuration: config     Diagnostics: doctor, debuglog
 Platform kernel: secret, privatefs, paths, termtext, textsafe,
                  emoji, display
```

## Packages

Every package in `go list ./...`. Layers are ADR 0011's: L0 kernel, L1 domain,
L2 application, L3 adapters, L4 presentation, L5 composition. `test` is a
support package; production code must not import it.

| Package | Context | Layer | Owns today |
| --- | --- | --- | --- |
| `cmd/twi` | Composition | L5 | Process entrypoint, signals, exit code. |
| `internal/bootstrap` | Composition | L5 | Composition root: builds transports, API clients and stores, and hands them to commands as `cli.Dependencies`. Only `cmd/twi` imports it. |
| `internal/cli` | Composition | L5 | Command parsing, dispatch, and exit codes. It does not wire adapters. |
| `internal/cli/parse` | Composition | L5 | Shared flag parsing, exit-code values, and session-config loading. |
| `internal/cli/account` | Composition | L5 | `login`, `logout`, `account`, and `setup`. |
| `internal/cli/dataflags` | Composition | L5 | What the data commands share: the common data flags and their validation, diagnostics, the history failure exit codes, cancellable output streams, and the connect-timeout and history-budget defaults. |
| `internal/cli/historycmd` | Composition | L5 | `history status`, `prune`, `upgrade`, `search`, `sessions`, and `backup`, and the history store ports and backup hook `cli.Dependencies` hands them. |
| `internal/app` | Presentation | L4 | Bubble Tea shell and per-channel UI state. |
| `internal/app/timeline` | Presentation | L4 | One channel's chat timeline: ingest, reveal settling, moderation redaction, the chatter roster, and filter predicates. No Bubble Tea types. |
| `internal/app/widget` | Presentation | L4 | Shared TUI kit moved out of the shell package so package-lines stay under the ratchet: grapheme-cluster line editor and bounded sent-history, ranked search matching (`exact > prefix > word start > substring`), filter-list state and key/value form rows, keymap table, clip offsets, status notices, components (keycaps among them), chat message card rows, the activity log and its rows, @mention chips, pane geometry and column joins, notification throttle, and preference saving. It does not import `internal/app`. |
| `internal/app/chrome` | Presentation | L4 | Shell chrome drawn from plain values: the segmented tab strip with its identity chip and click geometry, the two-zone status bar that drops whole segments by priority, rounded pane frames and title icons, the channel sidebar's rows (connection mark, unread pill, close affordance) and footer hint, the composer's input card, cursor-aware input line and reply chip, searchable filter-list rows and styling, the startup splash and progress bar, the keycap help bar that drops whole hints by priority, and the theme page with its live preview card. Stateless; it does not import `internal/app`. |
| `internal/render` | Presentation | L4 | Normalized messages to width-bounded terminal rows. |
| `internal/reveal` | Presentation | L4 | Chat-row reveal sequences and the bounded reveal queue. |
| `internal/animation` | Presentation | L4 | Chrome text effects. |
| `internal/theme` | Presentation | L4 | Palettes, presets, derived tokens, contrast correction. |
| `internal/assets` | Presentation | L3 | Emote metadata index for autocomplete. |
| `internal/notify` | Presentation | L3 | Desktop notifications. The shell decides the text and reaches this package through its `SystemNotifier` port. |
| `internal/chatservice` | Chat | L2 | Live transport sessions: readiness, bounded ingestion, reconnect, gap accounting. |
| `internal/livechat` | Chat | L2 | Source and Sender ports the UI reads and sends through, the optional source capabilities the UI discovers by type assertion (`ChannelJoiner`, `ModerationSource`, `Reconnector` and the like), plus the adapters over chatservice and local history. The shell sends through the `Sender` its options carry (the acknowledged Helix sender under `--allow-send`), else through the source when it is a `Sender`. |
| `internal/twitch` | Chat | L1 | Chat domain model and the ports through which twi reaches Twitch. |
| `internal/twitch/irc` | Chat | L3 | IRC adapter: twi's own managed session, with go-twitch-irc as its message parser. |
| `internal/twitch/eventsub` | Chat | L3 | EventSub WebSocket chat reader. |
| `internal/twitch/eventstream` | Chat | L3 | Bounded event stream shared by the IRC and EventSub adapters. Drops the oldest unread event. |
| `internal/twitch/helix` | Chat, Broadcast metadata | L3 | Helix HTTP adapter: acknowledged send, identity, stream, metadata endpoints, and the broadcast ports. |
| `internal/twitch/jsonbody` | Chat | L3 | Size-bounded JSON response decoding shared by adapters. |
| `internal/broadcast` | Broadcast metadata | L2 | Broadcaster-side metadata and its ports: channel info, markers, clips, followers, subscriptions, stream status, categories. No Helix client. |
| `internal/producer` | Automation / Producer | L2 | Acknowledged send use case: authorization, routing, quota, outcome. |
| `internal/sendquota` | Automation / Producer | L3 | Cross-process send permits, connection permits, channel leases. |
| `internal/automation` | Automation / Producer | L0 | Published language: versioned JSONL records and constants. |
| `internal/automation/fromtwitch` | Automation / Producer | L2 | Pure translation from the twitch chat model to the published automation record. |
| `internal/output` | Automation / Producer | L3 | JSONL and text encoders for automation records. |
| `internal/capture` | Recording / History | L2 | The one recorder for `twi record` and `twi chat --record-history`. |
| `internal/history` | Recording / History | L2 | Domain values, policy, cursors, checkpoints and the Reader, CoverageReader and Writer ports. |
| `internal/history/replay` | Recording / History | L2 | Snapshot-then-follow over the history ports. The caller owns flags, cursors, encoding and exit codes. |
| `internal/history/sqlite` | Recording / History | L3 | The SQLite store behind the history ports: migrations, appends, moderation, reads, coverage, retention, search. |
| `internal/auth` | Identity & Access | L1 + L3 | Credential value types (L1) plus OAuth protocol flows (L3); a declared compromise. |
| `internal/credentials` | Identity & Access | L2 | Which credentials a command uses, what a token rotation writes, and the live credentials of a chat session. |
| `internal/storage` | Identity & Access | L3 | Unix credential-file persistence and account records. |
| `internal/runtimeauth` | Identity & Access | L2 | User-token capability validation and refresh coordination. |
| `internal/runtimeapp` | Identity & Access | L2 | App-token sending authorization. |
| `internal/config` | Configuration | L3 | Flat config from defaults, files, environment and CLI overrides. |
| `internal/doctor` | Diagnostics | L3 | Read-only `twi doctor` checks. |
| `internal/debuglog` | Diagnostics | L3 | Opt-in redacted JSON-line debug logs and hardened file opens. |
| `internal/secret` | Platform kernel | L0 | Self-redacting `Secret` values, and the redactor for text bound for a terminal, a log or an error. |
| `internal/privatefs` | Platform kernel | L0 | Private-file checks (mode, owner, symlink, ancestors), held private directories (`Dir`), and the only `Flock` caller. |
| `internal/paths` | Platform kernel | L0 | Config, cache and state locations from an injectable environment. |
| `internal/termtext` | Platform kernel | L0 | Terminal-cell measurement and cuts that never split a grapheme. |
| `internal/display` | Platform kernel | L0 | Display-preference vocabulary: message layouts, badge modes and motion modes. |
| `internal/textsafe` | Platform kernel | L0 | Strips terminal control sequences from remote text. |
| `internal/emoji` | Platform kernel | L0 | Emoji cluster classification. |
| `internal/archtest` | — | test | Import-edge and size-budget tests. No production files. |
| `internal/auth/authtest` | Identity & Access | test | Auth test doubles. |
| `internal/broadcast/broadcasttest` | Broadcast metadata | test | Scripted fakes of the broadcast ports. |
| `internal/goldentest` | — | test | Golden-file assertion with one `-update` flag and `TWI_UPDATE_GOLDENS=1`. |
| `internal/history/historytest` | Recording / History | test | In-memory history store and the `history.Reader` contract test. |
| `internal/livechat/livechattest` | Chat | test | Scripted livechat Source and Sender. |
| `internal/storage/storagetest` | Identity & Access | test | Credential-store doubles and the `CredentialStore` contract test. |
| `internal/twitch/adaptertest` | Chat | test | Display-safety helpers shared by the Twitch adapter tests. |
| `internal/twitch/twitchtest` | Chat | test | Twitch test doubles. |

`internal/storage` is opened by `internal/bootstrap` and imported by
`internal/credentials` (the declared use-case edge). Production code in
`internal/app`, `internal/cli` and `internal/doctor` does not import it.
Edges that ADR 0011 denies today are listed there with the task that removes
each. Verify any edge with `go list -deps ./internal/<pkg>` before relying on
it.

The app consumes normalized messages and app-facing interfaces. It does not import concrete Twitch IRC callback types, and it does not perform network or disk I/O from `View`.

## Message Flow

Live chat starts in `internal/cli`, which loads config, resolves credentials, and validates OAuth when reachable. It takes the IRC transport and the Twitch API and asset clients from the `cli.Dependencies` that `internal/bootstrap` builds, then hands `internal/app` the credential-free `config.ShellSettings` (`Config.Shell()`) and app-facing options.

`internal/twitch/irc` converts IRC callbacks into normalized chat messages, notices, moderation events, room state, connection state, and send results. Raw tags are retained for redacted diagnostics, not for main chat rendering.

`internal/app` stores per-channel history, unread counts, composer drafts, reply context, selected-message inspect state, send status, scroll offsets, local filters, and connection state. Channel switching changes the active view without losing per-channel state. The open channel set is dynamic: the `/channels` picker adds and the sidebar removes channels at runtime, joining and parting through the optional `ChannelJoiner` transport capability rather than reconnecting, and an empty set is a normal state rather than an error.

`internal/render` converts normalized messages into width-bounded rows. It handles timestamps, badges, usernames, mentions, replies, action messages, notices, deleted messages, emoji fallbacks, emote-token fallbacks, avatar initials. Username color is a deterministic, case-normalized hash of the Twitch login (falling back to display name or author ID), selected for readable contrast against both message surfaces; the same author therefore keeps the same distinct color without UI-owned mutable color state.

## Asset metadata flow

Helix global/channel emote metadata feeds asynchronous autocomplete through
`internal/assets.EmoteIndex`. Message badges and emotes already carry normalized
IRC/EventSub metadata. Rows render text, initials, badge labels, emote tokens,
and native Unicode. There is no image downloader/cache/preparer or terminal
image protocol in the shipped rendering path.

## Credential Flow

Credential precedence is:

```text
CLI channel/config flags > environment > flat config > Unix saved credentials > defaults
```

Saved credentials are Unix-only. The restrictive credential file uses a private platform config directory, `0700`-or-stricter directory permissions, `0600`-or-stricter file permissions, rejection of special mode bits, symlink rejection, no-follow opens, and atomic replacement. Non-Unix saved credentials are out of scope and must keep returning a redacted unsupported-platform error.

## Debug Flow

Debug logs are JSON lines written only when explicitly enabled. Callers send curated fields through `internal/debuglog`; auth, config, storage, transport, asset, and render code must not dump raw private data. `internal/app`, `internal/livechat` and `internal/twitch/irc` do not import it: each logs through its own `DebugLogger` interface, which a nil logger turns into a no-op, and `internal/cli` and `internal/bootstrap` pass the `debuglog.Logger`. Debug-log files are opened by `debuglog.OpenFile` (`internal/debuglog/file.go`), which refuses a symlink at the final path, a non-regular file, and a file group or other may access, before writing; `internal/cli` only picks the path and the secrets to redact.

## Extension Points

The project can grow without collapsing boundaries:

- A future transport can implement the app-facing chat client without changing the renderer.
- New metadata providers can extend autocomplete behind typed interfaces.
- More diagnostics can emit redacted debug fields without exposing raw structs.

Extension work should keep the same rule: the UI depends on internal interfaces and normalized models, not on external service types.

## Theming And Animation

`internal/theme` resolves a `Palette` (background, foreground, accent, muted,
border, surface, warning, error, success) from either a built-in preset name
or a custom hex palette (`theme.Resolve`, fed the `config.ThemeColors` a config
file spells; config itself does not import theme); `internal/app` reads
one active palette (`shellModel.theme`) and every widget derives its colors
from it. The full viewport and terminal OSC background use a slightly darker
derived canvas, while framed panes share a raised surface, a rounded quiet
frame with a single-cell glyph and the title in its top border, and an accent
left rail. Adding a widget therefore means reading `m.theme` and using the
shared pane primitive rather than adding new literals. Which token each surface
uses, the chrome glyph set and the degradation rules are in the
[design system](design-system.md).

A single shared `frameMsg` tick (`internal/app/frame_clock.go`,
as fast as the fastest motion on screen and skipped when `animation_mode = "off"`) drives every chrome animation
effect — the auxiliary focused pane-title/rail, focused composer frame and
splash gradients, pulsing status-bar LIVE/REC pills and incoming-message card bars, the staged
block-logo splash, and a command-palette typewriter reveal that reuses the same
`reveal.Sequence` machinery (`internal/reveal`) built for chat-row reveals — instead of each
effect running its own ad hoc ticker. The Chat pane frame and title are kept
static even while its message content reveals.

Chrome labels reach that clock through `animation.TextFrame`
(`internal/animation/text.go`), which renders a label under one of four
effects — `typewriter`, `gradient-wave`, `shimmer`, `bounce` — as a pure
function of elapsed time. It returns styled cells rather than escape
sequences, keeping the package free of terminal I/O; `internal/app`
(`animated_text.go`) paints those cells over the surface background and pads
them. Every effect preserves its label's display width on every frame, so an
animated label cannot reflow the pane around it, and `animation_mode = "off"`
collapses each one to its static frame with the wording and layout unchanged.
`animation_mode = "reduced"` keeps those effects and still moves them: it
slows each step instead of freezing the frame. `gradientPhase`
(`internal/app/gradient.go`) does not return 0 for reduced motion. It returns
0 only when motion is off, the painted width is not positive, or the shared
clock has not started. Reduced gradients rotate on a 400 ms period
(`gradientPeriodReduced`) instead of the 200 ms fast period. The alternative,
stopping continuous decorative motion and returning 0 from `gradientPhase`
under reduced mode, was rejected (UI-024). `off` is the static setting.
The splash tagline and strapline and the no-channels-open empty state are
drawn this way. Chat message text stays on `Sequence`, which keeps chat
readable and scroll-stable. After local filtering, adjacent
messages are grouped by normalized Twitch login (then stable author ID/display
name fallbacks); authorless events receive separate message/event-identity
groups instead of being conflated by event type. Consecutive messages in one author group form one card:
a left accent bar in the author's identity color over a background tinted
toward it, and the author named once. A blank, non-selectable gap row is
inserted only when the visible author changes, and never drawn as the
window's first row, where the row above it shows instead. These decorations and their
scroll/mouse row accounting are added at the app layout boundary so the
normalized message renderer stays reusable.
Moving gradients use a mirrored `start → end → start` palette whose first
and last colors match, avoiding a hard seam when phase rotation wraps at either
side of a line or rail.
The composer follows the same boundary: `chrome.ComposerCard` draws it as a
rounded input card whose frame lights up and whose left edge turns heavy while
it has the keys, with a shared-clock block cursor, a reply chip above the draft,
and a bottom border that carries the @mention chips while a name is being
completed and the channel and send state otherwise. None of it changes the
per-channel draft or send-queue model. On terminals 16 rows tall or less it is
the compact card (the draft over the bottom border), and below that plain text.
A future animated widget should hook into this same tick rather than
scheduling a second clock.

The real-broadcast LIVE indicator (`internal/twitch/helix.StreamsClient`) and
emote autocomplete (`internal/assets.EmoteIndex`) are wired independently of
rendering in `internal/bootstrap` (`newStreamStatusResolver`,
`newEmoteIndex`) since neither needs a disk cache or terminal image
capability — only `stream_status_mode`/`emote_autocomplete_mode` and Twitch
API credentials. Both are `nil`-able app-facing interfaces so `--mock` mode
and credential-free runs degrade to simulated/sample data instead of failing.

The status bar separates channel-scoped from account-scoped telemetry. The
LIVE/OFFLINE badge and viewer count describe the active channel, and the badge
appears only once a Get Streams poll has reported that channel
(`channelState.stream.known`): with no resolver, or before the first poll
answers, it shows neither LIVE nor OFFLINE. Follower and subscriber counts are
polled for the logged-in account (`Twitch.Username`), so they appear only while
the active channel is that account's own; on any other channel they are hidden
rather than shown with a `my ` prefix, which would still sit next to another
channel's viewers.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.

### Headless runtime ownership

`internal/chatservice` owns live readiness, bounded ingestion, reconnect gaps,
and periodic auth checks. Its reader port requires Connect/Close only; EventSub
does not pretend to send. Each consumer sets its reconnect budget: headless
`consume` and `record` keep five attempts (about 8 s of backoff, then exit 4
for their service manager to restart them), while the TUI reconnects with
backoff capped at 16 s until the user quits. An authentication failure or a
terminal reader error ends either at once. `internal/runtimeauth` validates
capability scopes and coordinates token rotation using private account locks.
A live chat has one token manager, built by bootstrap and shared by the
`--allow-send` sender and the chat's IRC connections and Helix features, or
its EventSub readers, so a single-use refresh token one of them rotates is
the one the others use next. `internal/sendquota`
reserves global/account and canonical channel permits before producer/TUI sends.
`internal/history/sqlite` owns private SQLite WAL transactions, deduplication, retention,
moderation redaction, coverage, and opaque cursors. `internal/automation` owns
versioned public DTOs; `internal/output` encodes safe JSONL/text records. CLI
composition supplies cancellation and streams without starting terminal state
for headless commands.

`livechat.ServiceSource` records each live event before it hands the event to
the UI, on one goroutine, so UI delivery must never block capture. Messages,
user states and memberships drop at once when their UI buffer is full.
Moderation events (deletions, bans, timeouts) get a bounded wait of 250 ms,
because a dropped one leaves removed text visible. After one timeout they drop
at once until the UI reads again, so a burst costs one wait in total. Dropped
messages and moderation events count into the status bar's dropped counter;
history still holds them.

IRC socket lifetime is managed by twi. go-twitch-irc is used only as a parser
and for its message types: `internal/twitch/irc` never runs its client, so none
of its connection errors or hidden reconnects reach twi, and the adapter has
its own session-closed and login-rejected errors. Reconnects are never allowed
to bypass authentication permits. Control writes and joins use separate bounded queues so
rate waits preserve PING/PONG handling. IRC and EventSub hand events to their
reader through one bounded stream, `internal/twitch/eventstream`, that never
blocks the socket goroutine: when the reader falls behind it drops the oldest
unread event and counts it (`DroppedEvents`), which chatservice reports as an
`upstream_overflow` gap. IRC/EventSub reserve shared per-account
channel leases before subscribing and release them after socket shutdown.
