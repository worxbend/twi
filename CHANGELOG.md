# Changelog

All notable changes to `twi` are recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
While the major version is `0`, minor releases may change behavior.

Release builds embed `git describe` through linker flags. Development builds
report their build revision and `development` unless an explicit version is supplied.

## [Unreleased]

## [0.21.0] — 2026-12-19

Highlights: opt-in automatic TUI history recording with bounded retention and
runtime-joined IRC channel coverage; richer `twi history search` filtering and
relevance ordering; ranked picker matching and grapheme-cluster composer cursor
editing; clickable OSC 8 links, write-only OSC 52 clipboard copy, and opt-in
terminal-escape desktop notifications; 75.8× faster group-committed
`consume --cursor-file` replay on disk; SIGHUP exit 129 and consistent
subcommand `--help` exit 0; deprecation warnings for lenient JSONL producer
keys; and `zizmor` + Renovate maintenance automation.

### Added

- **Ranked picker matching and composer cursor editing:** searchable pickers
  and autocomplete (command palette, emote picker, channel picker, category
  picker, and `@mention` autocomplete) now share an in-house deterministic
  ranker in `internal/app/widget` ordering matches by **exact > prefix > word
  start > substring** with stable tie-breaking in existing order (and zero
  allocations on the ASCII fast path). `widget.LineEditor` gains
  grapheme-cluster cursor movement (`left`/`right` across ASCII, combining
  marks, CJK, flags, keycaps, Indic conjuncts, and ZWJ emoji), start/end jumps
  (`home`/`ctrl+a` and `end`/`alt+e`, leaving `ctrl+e` free for the emote
  picker), word movement (`alt+b`/`alt+f`, `ctrl+left`/`ctrl+right`,
  `alt+left`/`alt+right`), backward word delete (`ctrl+w`/`alt+backspace`),
  forward grapheme delete (`delete`), and per-channel sent-message recall
  (`up`/`down` in the composer when `@mention` autocomplete is closed, stashing
  the unsent draft). The composer highlights the exact 1- or 2-cell wide
  grapheme under the cursor when editing inside a draft, `@mention` completion
  works at the cursor anywhere in a draft, and the contextual help bar lists
  the composer editing keys whenever the composer has focus
  ([quickstart](docs/quickstart.md#3-learn-the-keys),
  [architecture](docs/architecture.md#packages)).
- **Terminal-escape desktop notifications (SSH, tmux, containers):** opt in to
  terminal-escape notifications (OSC 99, OSC 777, or OSC 9 via Bubble Tea,
  with tmux/screen passthrough) using `notification_backend` (env
  `TWI_NOTIFICATION_BACKEND`): `desktop` (default, unchanged: OS notifier
  with bell fallback), `terminal` (always emit terminal escapes), or `auto`
  (use the OS notifier when available and working, else fall back to terminal
  escapes). Both the OS notifier and the terminal path share the L0
  sanitisation and secret-redaction helper in `internal/secret`, and every
  terminal notification payload starts with the fixed `twi: ` prefix to
  prevent ConEmu/Windows Terminal OSC 9 `<digit>;` action injection
  ([config](docs/config.md),
  [ADR 0012](docs/adr/0012-terminal-text-sanitisation.md)).
- **Clickable links (OSC 8):** strict `http://` and `https://` URLs in chat
  messages are wrapped in OSC 8 terminal hyperlinks
  (`ESC ]8;;URL ST ... ESC ]8;; ST`) using `mvdan.cc/xurls/v2`, while other
  schemes (`javascript:`, `file:`, `ftp:`, `data:`, `mailto:`, and RFC 3986
  compound schemes such as `git+https:`), bare hostnames, hostless port-only
  URLs, and deleted messages are never linked. A wrapped URL closes and
  reopens its OSC 8 span on every wrapped row (outside continuation indent
  padding) so a hyperlink never spans a line break unterminated; every URI
  target is sanitised before emission (and URLs carrying explicit credentials
  such as userinfo or token parameters are left unlinked) while the shown
  text stays unchanged. Disable OSC 8 output with `hyperlinks = false` (env
  `TWI_HYPERLINKS=false`, default `true`) for terminals or recorders that
  mishandle hyperlinks ([config](docs/config.md),
  [ADR 0011](docs/adr/0011-bounded-contexts-and-layering.md),
  [ADR 0012](docs/adr/0012-terminal-text-sanitisation.md)).
- **Clipboard copy (OSC 52, write-only):** copy the selected message's text
  (`y`), author login (`Y`), or first `http`/`https` link (`u`) from chat or
  the inspect panel (`K` / `space i`, whose help bar now advertises the copy
  keys and whose fields include a redacted `link` row when a message carries a
  URL) or from the command palette (`Copy message text`, `Copy author login`,
  `Copy message link`). Every payload passes through `textsafe.Display` and
  secret redaction before reaching Bubble Tea's `tea.SetClipboard`; deleted
  message bodies, raw tags, and asset CDN URLs are never copied, clipboard
  reads are never requested, and a short status notice confirms the copy
  request (or explains when nothing was copied). OSC 52 depends on terminal
  support (`tmux` needs `set -g set-clipboard on`, and terminals that ignore
  OSC 52 drop the write silently)
  ([ADR 0012](docs/adr/0012-terminal-text-sanitisation.md),
  [quickstart](docs/quickstart.md#3-learn-the-keys)).
- **Automatic TUI history recording:** `record_history` (default `false`, env
  `TWI_RECORD_HISTORY`) and optional `history_path` (default standard history
  store, env `TWI_HISTORY_PATH`) opt live `twi chat` sessions into automatic
  local history recording, with `twi chat --no-record-history` to disable it
  for one run (conflicting with `--record-history`). Under config-driven
  recording, a busy writer (`ErrWriterBusy`, such as a running `twi record` or
  `twi history backup`) degrades the TUI to unrecorded with a sanitised
  one-line status notice, and `--mock` and `--history` skip recording silently;
  an explicit `--record-history PATH` keeps its fail-closed exit codes. While
  recording, `twi chat` runs the same periodic retention/prune maintenance as
  `twi record` over the store's stored policy, and channels joined at runtime
  on IRC are now recorded from their ready event under the same `tui` session
  (bounded by the transport's channel limit). Retention space reclamation is
  hardened to ignore WAL bytes blocked by a reader checkpoint, drain all
  freelist pages before deleting further rows, and avoid over-deleting or
  reporting a false `ErrStorageFull` on stores over 8 MiB
  ([config](docs/config.md), [automation](docs/automation.md),
  [ADR 0010](docs/adr/0010-explicit-accounts-and-shared-live-runtime.md)).
- **History search:** `twi history search` adds `--prefix` (turns the quoted
  phrase into an FTS5 prefix query while keeping user text out of FTS5 operator
  syntax), `--since` / `--until` (half-open `[since, until)` filter on received
  time, accepting RFC 3339, `now`, or a positive duration before now),
  `--author LOGIN` (canonical author login filter, optional leading `@`), and
  `--order newest|relevance` (default `newest`; `relevance` ranks by FTS5 BM25
  with newest-first tie-breaking). All filters compose and keep driving from
  the FTS5 index with primary-key `events` lookups
  ([automation](docs/automation.md), [history performance](docs/history-performance.md#search-on-a-115-gib-store)).

### Changed

- **Maintenance:** added Renovate configuration (`.github/renovate.json5`) for
  the Mend-hosted app with a 3-day `minimumReleaseAge` cooldown,
  `osvVulnerabilityAlerts` (including Go stdlib advisories), `gomodTidy`
  post-updates, a single grouped `Go toolchain` PR covering `go.mod`
  `toolchain`, `Dockerfile` `ARG GO_VERSION`, enforced toolchain mentions in
  `docs/development.md` and `docs/docker.md`, and the Snap Go minor track in
  `snap/snapcraft.yaml` (keeping Docker `golang:*-trixie` and
  `debian:trixie-slim` aligned with `scripts/check-toolchain.sh`), a grouped
  `Charm stack` PR (`bubbletea/v2`, `lipgloss/v2`, `x/ansi`, `colorprofile`,
  `ultraviolet`), updatable `go.mod` `tool` directive modules (`staticcheck`,
  `govulncheck`, `deadcode`), disabled standalone updates for
  `modernc.org/libc` and `modernc.org/memory` (which move only via
  `modernc.org/sqlite`), and digest-pinned GitHub Actions with `# vX.Y.Z`
  release comments matching `scripts/verify-action-pins.py`. Amended
  [ADR 0006](docs/adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md)
  so Renovate PRs passing full CI count as the verification step and documented
  Renovate grouping and review alongside the manual fallback in
  [development](docs/development.md#updating-dependencies). Kept the weekly
  `go list -m -u all` step in `.github/workflows/dependency-review.yml`
  unchanged until the app is installed.
- **CI:** the `lint` job in `.github/workflows/ci.yml` now audits GitHub
  Actions workflows with `zizmor` (`--persona auditor`, `--strict-collection`,
  and `advanced-security: false` for plain output so `lint` keeps minimal
  read-only permissions) via the SHA-pinned `zizmorcore/zizmor-action`
  (`v0.9.2`, exact `zizmor` `1.33.1`), configured by `.github/zizmor.yml` with
  an explicit `"*": hash-pin` policy and documented suppressions
  (`anonymous-definition` for `ci.yml` and `dependency-review.yml` job ids;
  `secrets-outside-env` for `SNAPCRAFT_STORE_CREDENTIALS` in `snap.yml`).
  Added explicit `concurrency` blocks (`cancel-in-progress: false`) to
  `.github/workflows/dependency-review.yml` and `.github/workflows/snap.yml`,
  and inline explanatory comments on non-default job permissions in
  `dependency-review.yml`, `pages.yml`, and `release.yml`. Removed
  `scripts/check-workflow-permissions.py` and its `scripts/check.sh` step now
  that `zizmor`'s `excessive-permissions` and `cache-poisoning` audits cover
  missing top-level `permissions`, top-level write grants, and release
  `actions/setup-go` cache restoration. Recorded the exact-pinned non-Go CI
  tool policy in
  [ADR 0006](docs/adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md)
  and documented local runs in [development](docs/development.md#ci-jobs).
- **History search:** removed the four unused flags that `twi history search`
  previously inherited from the live data commands without honouring
  (`--account`, `--config`, `--connect-timeout`, and `--quiet`/`-q`). Passing
  any of them now fails with exit 2 (unknown flag). `-J` (which `history search`
  already honoured alongside `--format`) stays supported.
- **Exit statuses:** SIGHUP, which a closing terminal sends, now stops twi
  the way SIGTERM does, and twi exits 129. Before, it killed twi outright:
  `twi record` and `twi consume` stopped without closing what they had
  open, and `twi chat` left a terminal that was still open on the alternate
  screen and in raw mode. twi started with SIGHUP ignored, as `nohup` starts
  it, keeps ignoring it. The example systemd unit
  (`examples/operations/twi-record.service`) counts 129 as a clean stop
  alongside 130 and 143, as systemd counted a death by SIGHUP before.
- **Exit statuses:** every help request exits 0 with the help on stdout.
  `--help` or `-h` after a completion shell (`twi completion bash --help`)
  or an account verb (`twi account list --help`,
  `twi account remove NAME --help`) used to exit 2 with the usage on stderr;
  it now prints the help of `twi completion` or `twi account` and runs
  nothing. Usage errors, such as a missing argument or an unknown flag,
  still exit 2 with the error on stderr.
- **History replay:** `twi consume --cursor-file FILE` writes its output one
  page (up to 256 records) or one follow poll at a time and replaces the
  cursor file once after each such write. Before, it replaced the cursor
  file, with two fsyncs and a rename, after every record. On disk-backed
  ext4, the 2,000-record cursor-file replay benchmark dropped from
  4,068.0 ms (492 records/s) to 53.7 ms (37.3k records/s, 75.8x faster),
  and a 20,000-record replay makes 160 fsyncs instead of 40,160
  ([history performance](docs/history-performance.md#cursor-file-replay)).
  The cursor file still never names a record that was not written in full,
  and a stop at `--count`, a closed pipe or cancellation still leaves it at
  the last record written. A crash between a write and its cursor file may
  now repeat up to one page instead of one record.

### Deprecated

- **Producer input:** `twi produce --input-format jsonl` accepts a key that
  matches a producer-input-v1 field only when case is ignored
  (`{"TEXT":"hi"}`), and keeps the last value of a repeated key
  (`{"text":"a","text":"b"}` sends `b`), although the schema spells each key
  exactly. Such a record now gets a `deprecated_input` warning diagnostic on
  stderr, as text or under `--diagnostic-format jsonl`, that names its input
  index and keys. It is still sent as before, and the exit status does not
  change. A later minor release will reject non-canonical key names and
  duplicate keys as invalid input (exit 2)
  ([automation](docs/automation.md)).

## [0.20.0] — 2026-12-19

The first minor release since 0.19.0. Highlights: a redesigned terminal UI;
`twi history sessions` and `twi history backup` for locally stored chat
sessions; an installer that supports macOS, installs the `twi(1)` man page and
can check the binary's signed build provenance (`TWI_INSTALL_VERIFY=attestation`);
and refreshed dependencies (Go 1.27.5, Bubble Tea 2.4, Lip Gloss 2.1, SQLite
3.54). It includes the Go 1.27.5 security rebuild shipped as 0.19.1.

### Changed

- The tab bar is a row of pills (`1 Chat`, `2 Stream Info`, `3 Misc`) with
  the active one solid and bold instead of a `*` marker, and an
  `@user · #channel` chip on the right. The status bar has two zones: the
  stream and connection on the left (a `● LIVE` pill, uptime,
  `1,284 viewers`, `● connected`, alerts such as a `2 dropped` pill or
  `3 malformed`, and notices) and twi's own telemetry on the right as
  `mem 0MB · chat 0.0KB/s · channels 3 · focus chat` instead of `key=value`
  text. On a narrow terminal both leave out whole segments, least important
  first, and end a shortened label with `…` instead of stopping mid-word.
  Panes have rounded frames and a one-cell glyph before the title
  (`▤ Chat`, `≡ Channels · 3`, `↯ Activity · 8`) instead of an emoji some
  terminals draw two cells wide; no chrome draws an emoji. The chat title
  reads `6 chatters`, counts lose their leading zero, and from 100 columns
  a one-column gap separates the panes.
- Chat messages from one author form a card: a left accent bar in the
  author's color over a tinted background, with the author named once. The
  grouped layout drops the `╭─── name ╮` rule line and the half box, and a
  blank row separates authors. Inline continuations show only the clock and
  the text. Chat rows no longer draw a `✉` icon, emoji no longer get a
  highlight chip, repeated emotes keep single spaces, and a plain-text word
  that names a known channel emote (such as `Kappa`) is styled as an emote.
- The activity column leaves the channel off rows from the channel you are
  watching and gives other channels' rows a short tag in that channel's
  color. Joins or leaves in a row from one channel show as one muted
  `+5 joined` or `−3 left` line (the log still keeps every event). Raids,
  subs, gifts and cheers stand out with a bold glyph and a bold name, a
  Twitch event leads with Twitch's own sentence when it names who did it,
  and text that does not fit ends with `…` instead of stopping mid-word.
- The channel sidebar drops its `>` and `*` markers. The active channel is a
  highlighted row with an accent edge and a bold name, each channel starts
  with a connection mark (`●` connected, `◌` connecting, `✕` disconnected
  or failed), unread counts are a right-aligned pill, and a long name ends
  with `…`. A muted `space c  open channel` hint fills the bottom row when
  there is room. While the sidebar has focus the highlighted row is raised.
- The composer is a rounded input card. Its frame lights up and its left
  edge turns heavy while it has focus, the footer reads `#channel · state`
  with the state in its own color, and the `✉ Chat` label is gone. Replying
  shows one `↩ Replying to @user · excerpt…  esc` chip above the draft, and
  @mention suggestions are chips in the card's bottom border with the
  selected one highlighted. The composer takes three rows (four while
  replying) instead of four (five), and two on terminals 16 rows tall or
  less, so a 48x10 terminal keeps three rows of chat.
- The help bar draws keys as keycaps with short labels (`ctrl+p palette`,
  `? help`, `q quit`) and leaves whole hints out when it runs out of room
  instead of cutting one mid-word. It names `q` once instead of `q quit` and
  `ctrl+c quit` (`ctrl+c` still quits and stays in the `?` help), drops the
  `⌨` glyph, and shows the chat source as one pill. Overlay, sidebar,
  Stream Info and theme page key hints use the same style.
- The theme page shows the highlighted theme's preview card beside the list
  on terminals 90 columns wide or more: a sample tab strip, status bar, chat
  cards, raid row and composer drawn in that palette, and its nine colors
  with their hex values. Each theme is tagged `dark` or `light`, and the
  header shows the list position (`23/58`).
- The command palette and the emote, channel and category pickers open on a
  `❯` search row with the match count on the right (`27 commands`). Palette
  shortcuts are keycaps lined up on the right, an open filter or channel is
  tagged `active` next to them, and the emote picker tags each emote
  `global`, `#channel` or `emoji`. The emote picker no longer repeats
  `Emote search` inside its pane.
- Inspect and Stream Info drop the header row that repeated the pane title.
  Their fields are a two-column table with the names muted and aligned and
  long values wrapped under the value column. Stream Info's save progress or
  result shows under the fields.
- The startup splash lasts 2.5 seconds instead of 10, so the dashboard
  appears sooner. Any key still skips it.
- Drawing chat as the clock crosses a minute costs less. In the grouped
  layout, a header whose time or "seen" age changes is measured and redrawn
  in place instead of being laid out again with its message, so a busy
  grouped channel draws that frame in about a quarter of the time it took.
  The inline layout's takes about a third less. Rendered text is unchanged.
- Inspecting a chat message older than the newest 200 in that channel no
  longer shows its raw IRC tags. The error filter still matches those
  messages.
- The startup splash expires on the frame clock once a frame has ticked, and
  on an injected clock before that, instead of the wall clock at render. The
  status-bar chat rate counts five one-second buckets, and its memory figure
  is read without pausing the process.
- The chat frame clock ticks only as fast as the motion on screen. An open
  channel with nothing else animating repaints with the gradient rail (5fps,
  or 2.5fps when animation is reduced) instead of a fixed 10fps. The splash,
  the no-channels empty state, and a command-palette typewriter still tick at
  their own step. `animation_mode = "off"` still does not tick.
- Help text matches what the commands do. `twi --help` lists every
  environment variable config reads, adding `TWI_MESSAGE_LAYOUT`,
  `TWI_BADGE_MODE`, `TWI_HIGHLIGHT_EMOTES`, `TWI_FULL_USERNAME`,
  `TWI_SIDEBAR_WIDTH`, `TWI_ACTIVITY_WIDTH` and `TWI_SCROLLBACK_LIMIT`.
  `twi login --help` names the `user:read:follows` scope, the `bot-send` and
  `channel-bot` capabilities, and the `--account`, `--capability` and
  `--device` flags. `twi setup --help` says setup writes every non-secret
  persisted setting of the effective config, and spells the mouse flag
  `--enable-mouse[=bool]`. Every command's help starts with
  `Usage: twi <command>`. Exit codes and flags are unchanged.
- `twi doctor` says that without stream status polling the status bar shows no
  LIVE/OFFLINE badge. It used to say the badge would show OFFLINE.
- **Dependency refresh:** the SQLite driver `modernc.org/sqlite` moves from
  v1.60.1 to v1.64.0, which bundles SQLite 3.54.1 instead of 3.53.4. History
  stores keep their schema and need no upgrade. In the history benchmarks a
  100-record append batch makes about 12% fewer allocations and takes about
  7% less time. `github.com/coder/websocket`, which carries EventSub, moves to
  v1.8.17 and `golang.org/x/term` to v0.49.0. When the EventSub server answers
  the WebSocket handshake with any HTTP status but 101, the error now reads
  "EventSub WebSocket handshake rejected" instead of "EventSub WebSocket
  connection failed".
- **Docker images on Debian 13 trixie:** the image builds on
  `golang:1.27.5-trixie` and runs on `debian:trixie-slim` instead of the
  bookworm images. The non-root `twi` user (UID/GID 10001), the `/config`,
  `/cache` and `/state` directories and the entrypoint are unchanged.
- **Terminal UI libraries:** Bubble Tea moves from v2.1.0 to v2.4.1, Lip Gloss
  from v2.0.6 to v2.1.1 and `github.com/charmbracelet/x/ansi` from v0.11.9 to
  v0.12.1. An idle chat UI stops its frame ticker after about half a second
  without changes and starts it again on the next one, and Lip Gloss no longer
  loops forever drawing a border whose edge characters have zero width, which
  twi's rounded borders never hit. Chat views and screenshots are unchanged.
  On quit, Bubble Tea now returns a frame write the terminal refused during
  the session (EAGAIN on a terminal left non-blocking, EIO or EPIPE after a
  hangup); the interactive `twi chat` still exits 0 for it, as before. When
  stdout is not a terminal, `twi chat` still exits 1 if the one frame it
  prints cannot be written.
- **Faster history reads:** `twi history search` for a word many stored
  messages contain no longer sorts every match before it keeps the newest
  `--limit`. In a 200,000-message store where every message matched, a
  search took 0.55 ms instead of 360 ms. `twi consume --last N` and
  `twi chat --history` start reading a tail at the earliest of its channels'
  first messages instead of at the oldest stored record: at 50,000 messages
  a single-channel `--last 10` tail reads 44 database pages instead of 263.
  In a tail of several channels, a quiet channel whose tail starts early
  still makes every channel read from that point. Results and their order
  are unchanged.
- **`twi produce` names the mode flag it rejects:** an invalid `--transport`,
  `--auth`, `--input-format`, `--delimiter`, `--on-error` or `--rate-limit`
  value now reports that flag and its accepted words, such as
  `--rate-limit must be wait or fail`, instead of "unsupported producer
  option" or the combined transport and auth message, and the `--shared-chat`
  message gains the flag's leading dashes. It is still an
  `invalid_arguments` diagnostic in the chosen `--diagnostic-format`, and the
  exit status is still 2.
- **`install.sh` installs on macOS:** the release installer now picks
  `twi_darwin_amd64` or `twi_darwin_arm64` on macOS as well as the Linux
  binaries. When the install directory is not on `PATH`, it adds the line
  only to the startup file of the shell in `$SHELL`: `~/.zshrc` for zsh;
  for bash, `~/.bashrc` on Linux and, on macOS, whose terminals start bash
  as a login shell, the first of `~/.bash_profile`, `~/.bash_login` and
  `~/.profile` that exists, else `~/.bash_profile`. For any other shell it
  prints the line to add instead of writing to both bash and zsh files.
- **Releases are published as drafts first:** a tagged release is created as
  a draft, gets its assets, and only then becomes visible, so an installer
  never sees a release with missing binaries. The release workflow first
  requires a passing CI run for the tagged commit, waiting up to 30 minutes
  for one still queued or in progress, and a tag with a hyphen,
  such as `v0.20.0-rc.1`, is published as a prerelease that never becomes
  Latest.
- `twi login --dry-run` marks a redirect URI the login callback would refuse,
  such as `https://example.com:1337/cb`, with the reason, for example
  `(invalid: redirect URI must use http with localhost or 127.0.0.1)`. The dry
  run still exits 0.
- Feedback that is not a chat send is now a status notice in the status bar,
  apart from the `send:` text: clip progress and results, display toggles,
  preference save failures, enter with no channel open, and a draft cut at
  500 characters. The composer no longer reads "sending" while a clip is
  created or "failed" with no channel open, a toggle no longer replaces send
  feedback such as "rate limited", and toggle and theme notices stay when you
  switch channels. Notices clear after 10 seconds while animation runs; a
  clip in progress stays until its result.
- Concurrent emote-list lookups for one channel (Ctrl+E autocomplete, the
  composer's quick-select row) share one Helix request instead of sending
  one each. A failed request is not cached; the next lookup retries it.
- `twi chat` raises at most one desktop notification per event kind and
  channel every 5 seconds. A burst, such as a gift bomb, notifies once at
  once and once more with a count when the 5 seconds end ("Gift subscription
  x11 in #chan"), instead of one notification per event.
- `twi record` handles an `upstream_overflow` gap like `--record-history`
  does: the capture interval no longer ends and restarts, the gap is written
  only for channels that have joined, and it carries the lost count when
  exactly one channel has joined. `twi history status` shows one capture
  across the overflow, and fewer gap rows when some channels never joined.
  Coverage checks give the same answers as before.
- `twi record` writes a `disconnected`, `reconnecting` or
  `authorization_failed` gap only for channels that had joined. A selected
  channel that never joined has no coverage to interrupt and gets no row.
- `twi record` writes one `recorder_storage_failure` gap per joined channel
  when a write fails. Before, the final flush retried the failed batch and
  wrote the same gap twice. An `upstream_overflow` gap with a missing or
  inverted interval, or a count above 2^63-1, now stops capture with exit 7
  instead of being stored.
- `twi chat --record-history` records through the same recorder as
  `twi record`. When the connection drops it writes a `disconnected`,
  `reconnecting` or `authorization_failed` gap for each joined channel, so
  `twi history status` shows why coverage ended. A recorder failure writes
  its gap only for joined channels, starting at the oldest message not yet
  saved when that is earlier than the last save.
- When the reader falls behind, EventSub chat now drops the oldest unread
  event, as IRC does, instead of the newest, so the latest messages and
  moderation events survive a burst. Dropped events still count toward the
  `upstream_overflow` gap.
- The chat view no longer recounts the whole scrollback after each message
  while it follows the live tail, so busy channels use less CPU and memory.
- Messages typing in build each partial frame once per reveal step and reuse
  it until the next step, and with `animation_mode = "reduced"` the reveal
  timer wakes every 80 ms, its step, instead of every 20 ms. What is shown
  and when is unchanged; busy animated chat allocates less.
- History message deletions and reply-parent checks look up message ids through
  the store's identity index instead of scanning the whole channel.
- History reply batches check for legacy deleted notices once per batch, not
  once per reply, and a repeated ban no longer rewrites rows it already redacted.
- **History store schema 8 (automatic, one-way):** the first writer open
  (`twi record`, `--record-history`, `twi history upgrade`) adds indexed author
  and reply-parent columns, so a ban, timeout or message deletion touches only
  the affected rows instead of scanning the channel (about 6 ms instead of
  290 ms at 50,000 rows). The one-time upgrade rewrites every stored event
  (about 13 s and temporary disk space near the store size for 1,000,000
  rows) and is no longer cut off by the 10-second startup timeout. Older `twi`
  releases refuse a schema 8 store with `unsupported newer history schema 8`.
- `twi login` exits 7 (local storage) when it cannot open or write the private
  credential store, as `twi login --device` already did, instead of 1.
- `twi login --device` prints why the credential store is unavailable (for
  example its insecure mode), redacted, instead of a fixed line, and writes
  redacted begin, wait and save events to the debug log like browser login.
- `twi login` and `twi login --device` share their store, save and report
  steps. Device login now names a missing client ID, a missing credential
  store and a save failure in the same words as browser login
  (`validate login config: ...`, `prepare credential storage: credential store
  unavailable`, `save credentials: ...`). Both flows log the same
  `cli.login.*` debug events, including `cli.login.complete` after a device
  dry run or login, tagged `"flow":"browser"` or `"flow":"device"`; the
  `cli.login.device.*` event names are gone.
- A `twi chat` terminal UI failure exits 1 for every source. `--history` and
  `--transport eventsub` used to exit 7; IRC and `--mock` already exited 1.
- `twi chat` exits 3 (authorization), instead of 2, when the OAuth token is
  missing, expired, malformed or lacks a required scope, or its login cannot
  be determined. An invalid channel still exits 2.
- Laying out a chat message takes about half the time and a sixth of the
  allocations, so a resize or theme switch that re-renders the whole
  scrollback finishes sooner. Rendered text is unchanged.
- Command `--help` names the argument of every flag that printed `value`,
  and of many that printed `string`, as in `-channel login`, `-config path`,
  `-since time` or `-reply-to id`, and the produce, consume, record and
  history flags state their rules and exit codes, such as `--rate-limit`:
  "wait for a send permit, or fail to refuse the record locally (exit 5)".
  `twi produce --help` starts with the same synopsis as its line in
  `twi --help`, which now reads `produce (-P) --channel name
  [--message TEXT | --file PATH] [--dry-run]`. The flags and their behaviour
  are unchanged.
- [SECURITY.md](SECURITY.md) names the supported versions, the latest
  release and `main`, and a patch-release policy: a vulnerability reachable
  in the latest release gets a patch release of that release.

### Added

- Every list in the chat UI takes the same keys: shift+tab steps back (tab
  steps forward), home and end jump to the first and last row, and pgup and
  pgdn move a page. That covers the command palette, the emote, channel and
  category pickers, the theme page and the Stream Info fields; before, none
  had shift+tab and only the theme page had home and end.
- The one-line help footer lists the keys of the surface that has them: the
  focused channel sidebar (j/k, l/enter, x/d/delete, h/esc), the Stream Info
  tab (tab/shift+tab, enter, ctrl+s, esc) and an open picker (enter, esc,
  tab/shift+tab, home/end, pgup/pgdn). These keys were in no help surface.
- `twi logout [--account NAME] [--local-only]` revokes the saved Twitch token
  at Twitch, then deletes the saved credentials; when the access token has
  expired, the refresh token is redeemed once and the fresh access token is
  revoked. When Twitch does not confirm the revocation, the credentials are
  still deleted, a warning names the cause, and it exits 4. `twi account
  remove NAME` now does the same instead of only deleting the local file.
- `twi chat` and `twi login` warn on stderr about setting values twi cannot
  use as written, and `twi doctor` reports them on its config file line. A
  value its setting cannot parse (`enable_mouse = ture`, `sidebar_width =
  abc`) names its file line or environment variable and the value kept
  instead; an unknown mode (`avatar_mode = bogus`) names the setting. The
  values still load with the same fallbacks.
- The status bar shows `N malformed` once EventSub has skipped notifications
  it could not decode, even when their `eventsub_malformed` notices were lost
  to a full buffer. It is kept apart from the `N dropped` count and records
  no capture gap.
- Token refresh no longer needs a client secret. A `twi login --device`
  credential on a public Twitch application now refreshes with its refresh
  token and client ID, so chat keeps running past the 4-hour access token.
  The secret is still sent when configured. If Twitch refuses a refresh sent
  without one, the error says a confidential application also needs
  `TWI_TWITCH_CLIENT_SECRET`. `twi chat` no longer warns at startup about a
  missing secret; it warns only when no client ID is set. `twi doctor`
  reports a missing secret with a refresh token as ok (public client).
- **Opt-in provenance check in `install.sh`:** with
  `TWI_INSTALL_VERIFY=attestation`, the installer also runs
  `gh attestation verify` on the downloaded binary against this repository's
  release workflow and installs nothing if that fails. It needs an
  authenticated GitHub CLI; releases published before attestations were added
  fail the check.
- `twi history sessions [-t CH] [--since TIME] [--limit N]` lists the
  recorder sessions in the history store, newest first, as `history_session`
  records: origin (`record` or `tui`), transport, start and end, whether it
  stopped cleanly and is still healthy, and per channel its capture intervals,
  message count and whether retention has removed part of it. A channel's
  messages in a session export with `twi consume --source history -t CH
  --time-field received --since STARTED --until ENDED --allow-partial`.
- `twi history backup --to PATH [--history PATH]` copies the history store
  into a new private file while no recorder runs, without the search terms
  of moderated or pruned messages, checks the copy, and prints a
  `history_backup` record. A running recorder, an existing destination or an
  unsafe directory exits 7 before anything is written; an interrupted backup
  leaves no file. It replaces the Python snippet in the backup docs.
- `twi doctor` reports the build (version, revision, Go release and
  platform), whether the debug log is on and where it writes, and the history
  store's path and size. Its reachability line now completes a TLS handshake
  with Twitch IRC, the Helix API and EventSub at once, instead of opening a
  TCP connection to IRC only.
- A generated CLI reference, [docs/cli.md](docs/cli.md), and a `twi(1)` man
  page, `docs/man/twi.1`, list every command and flag from the command help,
  with the environment variables and exit statuses. Releases ship `twi.1`
  with its checksum and build provenance attestation, and `install.sh`
  installs it into `share/man/man1` beside the install directory
  (`~/.local/share/man/man1` by default), where `man twi` finds it once the
  install directory is on `PATH`. A release without it, or a man directory
  the installer cannot write, only warns.
- A code of conduct (Contributor Covenant 3.0), bug report and feature
  request issue forms, and a pull request template.

### Fixed

- The chat typewriter reveal steps by the characters the chat draws. A
  Devanagari, Bengali or Gujarati conjunct such as `क्षि` appears in one
  step instead of showing its first half alone for a frame.
- A `twi produce` input that cannot be read keeps its cause in the
  `input_error` diagnostic: the path and the system error of a file that
  would not open, or the read error of stdin. The exit status is still 7.
- A manual reconnect (`ctrl+r`) has 30 seconds, the startup connect budget,
  instead of 5. A session with many channels or a slow Helix no longer fails
  to reconnect after the working session was torn down.
- A channel whose join Twitch refuses shows failed with the reason instead of
  a silent `disconnected`, and the activity column records a refused join or
  part. Opening a channel on a source that cannot join after connecting, such
  as EventSub, says so on the channel's status.
- Quiet status badges and selected rows stay readable on every theme. A
  soft badge walks its hue toward the text, then toward black or white,
  until it clears 4.5:1 on the tinted surface. Selected picker rows and
  the highlighted theme name use a selection color that clears 4.5:1 on
  the selection wash. A hue or foreground that already cleared stays.
- Status-line connection detail, focus, and process vitals stay readable on
  every theme. They draw in a hint color that clears 4.5:1 on the surface
  and the background. A theme whose muted color already cleared that bar
  keeps it. Separators and track glyphs stay faint, raised so they clear
  3:1 on the surface.
- Body text, mentions, badge icons, emoji on a chip, and success, warning,
  and error status text stay readable on every theme. Each clears 4.5:1 on
  the surface it is drawn on. A color that already cleared stays, and solid
  badges keep their original hues. Solarized Light's canvas stops short of
  the usual darkening so body text still clears that bar.
- A token refresh that Twitch answers with an HTTP status keeps that status
  error for diagnosis. The message stays the same redacted text, so a body
  that echoes the refresh token is not printed.
- Timestamps, "[message deleted]", reply quotes, and the author details
  beside a name stay readable on every theme. A theme whose muted color was
  below 4.5:1 against the background or the surface now draws that text in a
  mix toward the foreground. A theme that already cleared the bar keeps its
  muted color.
- Emote text, notices, bit cheers, and the first-message mark stay readable
  on every theme. Emote text on a chip, and success or warning text on the
  page, clear 4.5:1. A theme whose success or warning color already cleared
  that bar keeps it. Emoji keep their own chip wash, separate from emotes.
- The channel and category picker headers always show the prompt and the
  typed query (`Open channel: …`, `Category search: …`), including while the
  query is empty and while a follow list or search is loading or has failed.
  The key hints stay in the footer. A loading, error or empty hint stays on
  the muted row under the header.
- A chat column narrower than 8 cells shows "too narrow" instead of the
  transcript. The renderer cannot keep colours below that width, and the
  pane was drawing the messages as plain text.
- Pane frames use the accent colour, so an emote or category picker no longer
  looks like an error or a warning. Composer focus is a glyph (▌ when the
  composer has the keystrokes, │ when it does not) as well as a colour. A
  panic in a chat source or in the preference save is logged and surfaced as
  "internal error" instead of leaving the terminal unrestored. Pane titles
  keep their emoji; one-cell glyphs are used when emoji icons are off.
- The channel sidebar keeps the highlighted channel on screen when more
  channels are open than the pane can show, and a click selects the channel
  drawn under the cursor. Before, only the first screenful was drawn, so the
  highlight could move off screen.
- The channel and category pickers keep the typed query in their header while
  a request is in flight or after it failed. "loading follows...",
  "searching...", errors and the missing-credentials note now sit in a muted
  row under the header. The category picker hints "type to search Twitch
  categories" before anything is typed, and the channel picker says "no open
  or followed channels - type a name" when it has nothing to list.
- The channel picker fetches the follow list again on the next open after a
  failed fetch, so running `twi login` to grant `user:read:follows` no longer
  needs a restart. A successful fetch is still cached for the session.
- A follow-list fetch that times out after the first page keeps the channels
  already read for the channel picker instead of failing outright. A
  cancelled fetch, or a timeout before any channel arrived, is still an error.
- The channel picker says "showing first N followed channels" in its status
  row when the follow list stopped early (the 1000-follow page cap, a
  timeout, or a repeated pagination cursor). It used to look complete.
- The chat UI saves display toggles (ctrl+g, ctrl+b, ctrl+y, ctrl+n) and the
  theme picker's choice in the background, so a slow or hung config file
  system no longer freezes input and drawing. Enter in the theme picker now
  closes it at once; a failed save keeps the theme for the session and says
  "not saved" in the status bar instead of keeping the picker open.
- Quitting the chat UI right after a display toggle or a theme choice no
  longer loses that change: the shell saves the final preferences on exit,
  waits at most 2 seconds for a slow config file system, and says on stderr
  when the save failed or timed out.
- With `animation_mode = off`, chat timestamps and author ages ("now", "2m",
  "seen 5m") advance as the chat repaints. They used to keep the value a
  message was first drawn with.
- The composer cursor no longer vanishes when the visible end of the draft
  holds a keycap emoji (a digit, `#` or `*` in a key frame) and the draft
  fills the input row.
- A custom theme color left blank, or dropped because it is not a hex color,
  now shows in the terminal's default color on the status line, help overlay,
  pickers and forms, as its warning says. It used to take the row's
  background color, which hid that text.
- History recorders (`twi record`, `twi chat --record-history`) store every
  record they hold before a heartbeat, before parting a channel and before a
  stop ends coverage. A heartbeat now proves that every record handed to the
  recorder before it is on disk; before, a batch still waiting for its flush
  could land after a heartbeat or after the channel's coverage had ended.
- `twi consume --history --follow --until` no longer exits 0 without a
  record received before the until whose batch was stored just after it.
  The follow now ends once each channel's running recorder has heartbeated
  past the until, or no recorder runs any more, so it can end up to 2
  seconds after the until.
- `twi account list` no longer fails on one stray `*.json` entry in the
  accounts directory. It prints the usable accounts and warns on stderr about
  each entry it skips: an invalid name, a symlink or non-file, a mode wider
  than 0600 (with the `chmod` that fixes it), or a file it cannot open. The
  exit code stays 0.
- The project website meets WCAG 2.2 AA for keyboard and low-vision use: a
  skip link, visible focus on every link, button, code block and screenshot
  tab, section links that scroll sideways on phones instead of disappearing,
  no sideways page scroll at 320px, text contrast of at least 4.5:1 (the
  "Get started" button is now solid purple), decorative emoji hidden from
  screen readers, install commands marked up as code, and no smooth scrolling
  or hover lifts under reduced motion.
- The project website no longer shifts as its screenshots load, fetches the
  three hidden screenshot tabs only when opened, and shows a 1200x630 PNG
  card in link previews (regenerate it with `scripts/make-site-card.sh`). It
  also names its canonical URL, and says that the theme swatches need
  JavaScript when it is off.
- The website walkthrough's Pause button pauses when pressed while the demo
  is scrolled out of view, instead of starting it, and the note beside it
  says "Paused while off-screen." when scrolling away stopped it.
- The website walkthrough's Play/Pause button sets `aria-pressed` from the
  reader's pause, so a screen reader can tell that latch from a stop that
  happened only because the demo scrolled out of view.
- `twi setup` drops repeated default channels, ignoring case and `#`, in the
  wizard and in channels it takes from the config file or environment, so
  `a,A,a` is saved as `a`. The first spelling and the order are kept, as the
  `--channel` and `--channels` flags already did.
- In `twi chat`, the "refreshed OAuth credentials but could not save them"
  warning names only the refresh whose save failed. A failed save during the
  hourly token check used to surface later, on an unrelated refresh that had
  saved nothing; it now goes to the debug log as
  `cli.irc.validate_refresh.persistence_failed`, and the refreshed token
  stays in use either way.
- After a refreshed token could not be saved, the next refresh no longer
  swaps it for the stale saved token. It used to take the old token for
  another process's rotation, install an expired access token and drop the
  only live refresh token, so a public client had to log in again. It now
  refreshes again and saves over the stale token. The refresh grant and its
  save also run on their own 30-second budget, so a caller's deadline can no
  longer leave a rotation redeemed at Twitch but unsaved.
- A shared token refresh (user token and app token) no longer fails for every
  waiting caller when the caller that started it gives up. The refresh runs on
  its own time; a caller whose deadline passes stops waiting and reports its
  own `context deadline exceeded`, and one whose deadline has already passed
  starts no refresh. `twi produce --auth app` with an expired setup deadline
  now reports that deadline instead of "app token endpoint unavailable".
- `--help` prints to stdout and exits 0 in every command, so
  `twi consume --help | less` shows it. `chat`, `consume`, `record`,
  `doctor`, `history search`, `config show|path` and `profile list|show|set`
  printed their help to stderr. A flag error and the usage after it go to
  stderr everywhere; `history status|prune|upgrade` printed that usage to
  stdout. `twi --help` now lists `twi account`, and `twi config path` with
  an extra argument says "unexpected positional arguments" like
  `twi config show`.
- A token refresh now saves the new token's expiry, token type, scopes and
  update time in the saved login, not only the two tokens. The credential
  file used to keep the replaced token's `expires_at` and `updated_at`, and
  `twi account show` kept listing the scopes from login time.
- `twi chat` reconnects and Helix calls use the token another twi process
  saved when an IRC connection's token check finds the session token
  expired and adopts it. They used to keep the expired token until the
  session's next own refresh.
- A slow OAuth token validation or refresh no longer stalls `consume`,
  `produce` and `twi chat` IRC: Helix and EventSub calls read the current
  token without waiting for it. Concurrent refreshes of one account in a
  process share one refresh request, so a refresh token Twitch has already
  rotated is not spent twice.
- A slow app-token validation or grant no longer stalls `produce` and
  `twi chat` app-token sends: they read the current app token without
  waiting for it. Concurrent replacements of a rejected app token share one
  client-credentials grant.
- `twi chat` keeps one token manager for the whole IRC session instead of
  one per reconnect. After ctrl+r a token that now belongs to another Twitch
  account is refused, as it already was within one connection.
- `twi chat` exits 7 (local storage), not 1, when saved credentials cannot
  be loaded, as `produce` and `consume` do.
- `twi chat --history PATH --allow-send` exits 7 (local storage), not 4,
  when saved credentials cannot be loaded, like live chat.
- `twi chat --transport eventsub --allow-send` exits 7 (local storage), not
  4, when the sender's saved credentials cannot be loaded, like the other
  chat paths.
- `twi produce` validates a record's action length, reply ID and text with
  the send rules, so the `invalid_input` message matches the one a send
  reports: `IRC action exceeds 491-character framed limit` and `invalid reply
  identifier` (was `IRC action exceeds 491 characters including required
  framing` and `invalid record identifier`). A bad reply ID is now reported
  before a bad text. A bad `client_id` still reads `invalid record
  identifier`.
- `twi chat --record-history` no longer pauses incoming chat while a history
  write is in flight: joins, parts, gaps and messages reach the recorder
  without waiting on the disk.
- Joining a channel in `twi chat` no longer pauses incoming chat while the
  shared channel lease waits for another twi process or a slow disk, and
  leaving a channel releases its lease in the background instead of holding
  up chat for up to 3 seconds.
- When a desktop notification fails, `twi chat` rings the terminal bell
  through the TUI renderer, between frames. Before, it wrote the bell to the
  terminal from a background task, where it could land inside a frame.
- Long desktop notification titles and bodies are cut at a whole character,
  measured in terminal cells (96 for the title, 320 for the body). Before,
  the cut counted code points and could split an emoji or drop the accent
  from a letter.
- A chat send that twi holds back for going too fast now says which limit
  applied and when to retry, for example "sending too fast for the
  per-channel pace; retry in 1s" or "... for the account 30-second window;
  retry in 30s". Before, every such refusal claimed Twitch's 20 messages per
  30 seconds limit, even for the one-second gap between messages to one
  channel or the 100-message allowance of a moderator, VIP or broadcaster.
- **State directories reached through a symlink work again:** chat history,
  send quotas and token refresh no longer refuse their directory when an
  ancestor such as `/home -> var/home`, macOS `/var` or a dotfile-managed
  `~/.local` is a symlink. They now refuse a path that passes through a
  directory another user could change: one owned by another user, or
  other-writable without the sticky bit (`/tmp` is fine; a group-writable
  `0775` directory is fine too). They also refuse a symlink owned by another
  user, a symlink whose target uses `..` after a directory name (a leading
  `../` as GNU Stow writes is fine), and a symlinked leaf directory. A
  relative `$XDG_STATE_HOME` is checked up from the real working directory.
  A refused path no longer gets its missing directories created first.
- **Login-less chat rows are colored by user ID:** a row with a user ID but
  no login (or a blank one) takes its username, rail and group-header color
  from the ID, not the display name, and an ID-only row is tinted like any
  other author. Twitch chat always carries a login, so real chat is unchanged.
- Chat rows print author names trimmed, and a blank (whitespace-only) display
  name or login counts as missing, so the row shows the login or "unknown"
  instead of spaces.
- **A cancelled manual reconnect keeps chat running:** a reconnect request
  whose context was already cancelled (for example while twi shuts down) used
  to stop the live session first and then report "failed: context canceled".
  It now returns the cancellation and leaves the session connected.
- A history open that refuses the store (newer schema, failed migration or
  policy check) now releases the writer lock and closes the database, so a
  retry in the same process no longer fails with "history writer already
  active".
- **Hand-edited custom theme colors:** `theme_accent = "fff"` now renders
  white instead of no color, and `"123456"` is the hex color, not ANSI 123.
  A `theme_*` value that is not `#rgb` or `#rrggbb` is left unstyled, like an
  unset one, and `twi chat`, `twi login` and `twi doctor` warn about it.
- **Composer backspace removes a whole character:** backspace (and now
  ctrl+h) deletes the last grapheme cluster, so an emoji with a skin tone, a
  flag, a ZWJ family or an accented letter no longer leaves a broken piece
  in the draft. Typed text is sanitized like a paste: a tab becomes a space
  and C1 control characters are dropped.
- **Stream Info field editing:** backspace removes a whole character,
  ctrl+h is backspace, ctrl+u clears the field, typed and pasted text is
  sanitized, and the title stops at Twitch's 140-character limit instead of
  failing on save.
- **Stream marker descriptions** edit the same way, and stop at Twitch's
  140-character limit.
- **The chat draft never exceeds Twitch's 500-character limit:** space, an
  emote from the picker, a completed mention and the text restored after a
  failed send used to bypass the cap, so the transport cut the message
  later. They now stop at the limit and the composer says so; after a failed
  send the cap note follows the failure reason.
- **Search fields** in the command palette and the emote, channel and
  category pickers: backspace removes a whole character, and typed control
  characters are dropped.
- **`twi produce --transport irc` reports a refused JOIN as a rejection:**
  when Twitch refuses the channel (banned, suspended), the receipt says
  `rejected` with the NOTICE msg-id as `drop_reason.code` and the command
  exits 5, instead of `unknown` and exit 4.

- **Twitch rate limits past the request deadline:** a Helix read or chat send
  that Twitch rate-limits beyond the caller's deadline now fails at once with
  the HTTP 429 error instead of waiting out the deadline and reporting a bare
  timeout; a failed rate-limit wait keeps the HTTP error too.
- **Moderation bursts no longer stall history capture:** while the chat view
  is busy, a full queue of deletions, bans and timeouts used to block
  recording of every later message. It now waits at most 250 ms; then it
  drops those UI updates and counts them in the dropped counter. History
  still records them.
- **History capture survives chat bursts:** `twi chat --record-history`
  stopped recording with a `recorder_overflow` gap when about 130 events
  arrived during one slow disk write, which a raid can cause. The next batch
  now fills while the last one is saved, and up to 1,224 events can wait,
  so capture stops only when the disk falls further behind than that.
  Quitting while a batch is being saved no longer ends capture with an
  `interrupted` storage failure.
- **Reconnect no longer hangs on channel rejoins:** after a reconnect, rejoining
  channels opened from the picker no longer holds up chat for up to 30 s or
  delays quitting. A rejoin that fails now marks that channel failed in the
  sidebar ("rejoin failed: ...") and logs `live_chat.rejoin_failed` under
  `--debug-log`, instead of leaving it looking connected but silent.
- **Stream Info and Stream Markers colours:** a title, tag or marker
  description containing "failed" or "saved" no longer turns red or green, a
  wrapped error is red on every line, and "saved" / "marker created!" now show
  in the success colour instead of the header accent.
- **Closed channels stay closed:** a stream-status poll, manual reconnect or
  late Twitch state, moderation or USERSTATE event that finishes after you close
  a channel no longer reopens it as a ghost tab that never receives messages.
- **Status bar telemetry:** the status bar no longer shows OFFLINE while a
  channel's live status is unknown, and shows your follower and subscriber
  counts only while your own channel is active.
- **Stable chat stripes:** a message group keeps its background when older
  messages are trimmed from scrollback or hidden by a filter, instead of every
  visible group flipping between the two stripe colors.
- **IRC send errors no longer drop the connection.** A reply to an invalid
  message id, or a send while the outbound queue is full, now fails that one
  message with an error ("too many messages waiting to send" for a full queue)
  instead of reporting it as sent and then disconnecting from every channel.
- **IRC retries are no longer refused as duplicates.** A message refused by the
  shared rate limit or a full outbound queue was still remembered as sent, so
  retrying the same text within 30 seconds failed with "identical to your last
  message". Only a queued message now counts as sent.
- **Refused sends read "rate limited":** a send refused for going too fast, as
  a repeat, or because the outbound queue is full now shows "rate limited" in
  the composer, with the reason, instead of "failed". The draft comes back.
- **Leaving a channel no longer drops the connection.** When the IRC outbound
  queue is full, leaving a channel now fails with "too many messages waiting
  to send" and keeps the channel, instead of disconnecting from every channel.
- **No false "queued" when IRC drops mid-send:** a message sent just as the
  IRC connection ends now fails with "not connected" instead of being reported
  as queued and silently lost.
- **IRC emote placement:** emotes no longer shift onto the wrong text or vanish
  when a stripped control or bidi character precedes them in a message.
- **`twi chat --allow-send` token refresh:** the acknowledged sender now
  reloads and saves rotated tokens for your saved login, and a configured
  token identical to the saved one no longer counts as overriding it.
- **Patched Go toolchain:** builds now use Go 1.27.5. It fixes reachable
  standard-library vulnerabilities GO-2026-6859 (`net/http`), GO-2026-6809
  (`crypto/x509`) and GO-2026-7038 (`encoding/json`). GO-2026-7038 matters
  because twi decodes untrusted JSON from Twitch: a crafted response could
  make decoding use memory out of proportion to its size. GO-2026-7049,
  GO-2026-7051 and GO-2026-7052 (`net/http`) are also fixed; they are low risk
  or do not apply to twi. GO-2026-7039 and GO-2026-7037 (`mime/multipart`)
  sit in imported packages whose vulnerable code twi does not call.
- `twi setup` validates default channels as Twitch logins and asks again on an
  invalid name instead of saving it; `" #beta"` now saves as `beta`. The wizard
  also redacts a credential-shaped config path.
- `twi setup --non-interactive` applies the same channel check to default
  channels read from the config file or environment: an invalid name exits 2
  and leaves the file unchanged. The wizard's invalid-channel notice redacts a
  credential-shaped entry instead of echoing it.
- **A too-open credential file can now be deleted or replaced.** Deleting saved
  credentials and `twi login` refused a `credentials.json` whose mode was not
  exactly `0600`, which left the exposed token on disk. They now remove it or
  replace it with a `0600` file; symlinks are still refused. Stricter modes
  (such as a `0400` file) are accepted, and mode errors name the `chmod` fix.
- Terminal-safe text now also drops bytes that are not valid UTF-8 (a lone
  `0x9b` is an 8-bit CSI), ARABIC LETTER MARK (U+061C), and the line and
  paragraph separators U+2028/U+2029.
- EventSub chat now strips terminal escapes and bidi controls at ingest, like
  IRC: names, message and reply text, system messages, fragments, badge info,
  moderation reasons and parameters reach history and JSON output display-safe.
- **Emoji chips:** text-presentation symbols such as ★, ✓, ©, ™ and anything
  sent with the text selector (U+FE0E) now render as plain text, not 2-cell
  emoji chips. A bare ❤ is no longer a chip; ❤️ (with U+FE0F) still is.
- The debug log now redacts access and refresh tokens minted by a mid-session
  refresh, and the token in an `Authorization: OAuth` header (SEC-005).
- Helix, app-token, EventSub and IRC producer transport errors keep their
  underlying cause (TLS, DNS, timeout) for diagnosis; messages stay redacted.
- Headless token refresh errors (request, response and private credential
  store failures) keep their underlying cause too; messages stay redacted.
  A refresh cut short by Ctrl-C or `--duration` now ends `twi consume`
  quietly, like any other cancellation, instead of exiting 4.
- `twi profile set custom` accepts the same colors the theme does (`#rgb`,
  `rgb`, `#rrggbb`, `rrggbb`) and saves them as lowercase `#rrggbb`, so
  `--accent fff` now works instead of being rejected.
- `twi login` no longer kills a browser it started through `$BROWSER` when
  login finishes, fails or times out. The browser runs in its own session, so
  Ctrl-C in the terminal does not reach it either.
- **One bad EventSub notification no longer disconnects every channel.** A
  notification that does not decode (for example after a Twitch schema
  change) is skipped and reported as an `eventsub_malformed` notice in its
  channel. Oversized moderation values and lists are cut to 2048 bytes and 64
  items, with a marker, instead of being rejected. Revocations and failed
  handovers still end the session.
- An EventSub reconnect handover no longer drops notifications still in
  flight on the old connection: twi keeps reading it until Twitch closes it.
- EventSub chat now gives emotes and badges the same asset refs as IRC. An
  emote is a `twitch_emote` with its static CDN URL, not an `emote`. A badge
  gets the asset ID `set/version` (for example `subscriber/12`), not the bare
  version that made `subscriber/1` and `bits/1` the same asset. The message
  inspector shows the same refs for both transports.
- `twi produce` over IRC now fails at once with an auth error when Twitch
  answers the login with "Login unsuccessful", instead of waiting out the
  timeout. It reads login notices with the same rule as the chat client.
- `twi produce` over IRC no longer gets stuck on a channel after a failed or
  cancelled JOIN: the next message reconnects and joins again. A JOIN Twitch
  refuses (suspended channel, ban) now fails at once with the notice id
  instead of a timeout, and a JOIN with no answer fails after 10 seconds.
- **Mention completion:** tab inserts the chatter's login when their display
  name is localized (`@tanaka`, not `@田中`), so the mention reaches them; the
  suggestion strip shows `田中 (tanaka)`.
- **Read-only `twi doctor`:** the cache check no longer creates the cache
  directory or writes a probe file; a missing directory is reported as "not
  created yet".
- **Published JSON schemas match the output:** `event-v1.schema.json` now
  declares `delivery_id`, `fragments`, `reason`, `source_channel`,
  `source_message_id`, `target_message_id` and `target_user_id`, and
  `history-status-v1.schema.json` declares `captures_truncated` and
  `gaps_truncated`. twi already emitted these fields; the output is unchanged
  and stays schema version 1.
- **Grouped chat:** an arriving message now groups with the previous author
  by the same rule while it animates in as once it settles. Before, a few
  non-ASCII login pairs (such as `ſam` and `sam`) showed or hid the author
  header during the reveal and then flipped it.
- **`twi produce --request-timeout` bounds every Twitch API call:** it used
  to bound only the chat send. The channel lookup, moderator check and app
  authorization lookup ignored it and stopped at a fixed 15 seconds; each
  attempt now stops at the configured timeout, shorter or longer.
- `twi produce --help` now says `--request-timeout` bounds each Twitch API
  call and chat send. It still said "per-send request timeout".
- The `/channels` picker stops reading the follow list when Twitch repeats a
  page cursor, instead of requesting the same page ten times.
- EventSub subscriptions now go through the shared Helix client: a token
  saved as `OAuth:…` (any case) is sent bare, and a refused subscription
  reports Twitch's status, reason and rate-limit reset like other Helix calls.
- EventSub startup creates subscriptions four at a time, so reading the
  maximum 42 channels (294 subscriptions) fits the connect timeout. A failed
  subscription still stops startup.
- History reads, tail selection and retention checks reject an invalid
  selection (channel starts without channels, a negative count, until before
  since, an unknown time field) with a plain error. Before, channel starts
  without channels failed with a SQLite syntax error and the retention check
  treated an unknown time field as event time.
- A history store opened read-only refuses every write, including capture
  start, heartbeat, end and gap records, with "history opened read-only".
  Before, capture writes failed with a raw SQLite error and a non-dry-run
  prune said "prune requires writer lock".
- `twi chat --mock` now cancels the work the shell started, such as a
  pending desktop notification, when it exits, as live chat already did.
- The mouse works while the Stream Info category picker is open: clicking a
  tab switches to it, as with every other picker. Before, the picker ignored
  every mouse event as if it covered the whole screen. Only the full-screen
  theme picker still does.
- The command palette and the emote, channel and category pickers keep the
  highlight on a row they draw. When the list shrinks under the highlight, it
  is drawn on the last row, and enter and the arrow keys act from there.
  Before, the highlight was drawn on the first row while enter ran the
  last one, the channel picker's enter cancelled instead of opening a channel,
  and the category picker's enter cleared the category.
- `twi chat` stopped by SIGINT or SIGTERM exits 130 or 143 without printing
  "mock chat: program was killed: context canceled" (or the live, history
  or EventSub equivalent) on stderr. The debug log still records it.
- Chat recognises emoji added in Unicode 16 and 17, such as 🫩 (face with
  bags under eyes), 🪉 (harp) and 🛘 (landslide), as emoji, like older ones.
  Squared ideographs that are not emoji, such as 🈀 and 🈐, are no longer
  taken for emoji because they are two cells wide. They and other
  text-default symbols such as ☰ and 〰 stay text unless the sender adds the
  emoji selector (U+FE0F).
- A `/me` action whose wire text goes past Twitch's 500-character limit is
  cut between whole characters as the chat draws them. An Indic conjunct
  such as `क्ष` at the limit is dropped whole instead of being sent as `क्`
  with a dangling virama. When the whole text is a single character too
  long to fit, such as a long chain of joined consonants or a letter under
  hundreds of combining marks, the send fails with "action text is too
  long to shorten without splitting a character" and the draft is kept,
  instead of an empty `/me` going out and being echoed as sent.
- An idle `twi consume --follow --cursor-file FILE` no longer rewrites and
  fsyncs its cursor file 10 times a second. It writes the cursor only when
  its position moves.
- A display toggle or theme picker change in `twi chat` saves only the UI
  keys to `config.toml`. Each still gets the session's value, a `TWI_*`
  override of a UI key such as `TWI_THEME_NAME` included. Before, the save
  also wrote `default_channels`, `twitch_client_id` and `twitch_username`
  with the session's values, so a one-off `--channel` or a client ID or
  login set only in the environment overwrote the file, and an edit made to
  one of those keys while chat ran was undone.
- A multi-line array in `config.toml` fails on the line that opens it with
  "multi-line arrays are not supported; write the list on one line" instead
  of "expected key = value" on the next. A dotted key such as
  `twitch.username` is still ignored, now with the warning "nested/dotted
  keys are not supported".
- A quoted config value that looks like a list, such as
  `twitch_username = "[x]"`, keeps its brackets when it is read back. Before,
  they were stripped, so twi wrote `[x]` and read `x`. A quoted
  `default_channels = "[alpha, beta]"` still reads as the channels `alpha`
  and `beta`, because a channel name cannot hold a bracket.
- A long `twi chat --allow-send` session with environment credentials, over
  IRC or `--transport eventsub`, no longer fails its second token refresh.
  The sender refreshed the single-use refresh token with a manager of its
  own, so the next refresh by the chat connection was refused. The chat's
  connections, its Twitch API features and the sender now share one token
  manager, as do the EventSub readers a manual reconnect opens.
- `twi chat` and `twi chat --record-history` recover on their own after a
  network outage longer than about 8 s. They gave up after five reconnect
  attempts and needed `ctrl+r`; they now keep reconnecting, with the backoff
  still capped at 16 s, until you quit. An authentication failure still ends
  the session at once, and `consume` and `record` still exit 4 after five
  failed reconnects. With `--debug-log`, `twi chat --transport eventsub` logs
  why each reconnect attempt failed (`chat.reader.connect.failed`).
- `twi doctor --account NAME` with no saved credentials for that account
  suggests `twi login --account NAME` instead of `twi login`.
- Idle pane frames and the idle composer frame no longer vanish on light
  themes. The frame color now keeps at least 1.2:1 against the darkened
  canvas behind it; GitHub Light was at about 1.05:1 and Catppuccin Latte at
  1.01:1. Gruvbox Light and Rosé Pine Dawn move too, every other preset
  keeps its exact frame color, and a custom theme's border moves only when
  it misses the same floor.
- A grouped message header too wide for its row breaks between its author
  details, so a row no longer ends in `follows 1y ·` or starts with
  `· seen 8m`, and `seen 8m` is no longer split across two rows.
- The chat source badge in the help bar (`mock source: no network`,
  `Twitch irc`, `local history`) shows from 100 columns instead of from
  about 140 to 150.
  It now ranks above the select, switch, emotes and filters hints, and
  never pushes out the palette, compose, reply, channels, help or quit hint.
- The chat pane no longer draws a blank gap row as its first row (most
  visible on very short terminals); the row above the gap shows in its
  place, and gaps between groups below it stay.

### Security

- `twi chat --allow-send` redacts the tokens its sender installs on a
  refresh, or adopts from another process's save, from the debug log, as it
  already did for the reader's. History and EventSub chat redact them from
  errors on stderr too. Before, a token the sender rotated could print bare.
- The tab bar drops the same control and bidi characters as chat text. A
  right-to-left override in the signed-in login or the channel name no longer
  reaches the terminal, and control bytes are removed rather than shown as a
  replacement character.
- Saved credentials are refused when the credential file or its directory
  belongs to another user, root included (unless twi runs as root): loading
  fails before reading, and the error prints the `sudo chown` fix. `twi
  login` still installs a new file you own over such a file, `twi logout`
  and `twi account remove NAME` still delete it, and `twi account list`
  reports it as a skipped entry. A container that runs as a different uid
  than the file's owner must chown the file or log in again.
- The `twi login` code exchange and the token refresh no longer follow an
  HTTP redirect from the Twitch token endpoint, which would have replayed the
  client secret and refresh token to the new host. A token response over
  4 KiB is refused (the refresh accepted up to 64 KiB).
- **Signed release provenance:** tagged releases now carry a GitHub build
  provenance attestation for every asset; verify with `gh attestation verify`.
- OAuth login errors strip terminal escape and bidi control characters from
  Twitch responses and callback text, and cap that text at 256 characters.
- `twi login` errors and `twi doctor` lines strip terminal control characters
  before redacting secrets. Redaction no longer eats the word after "code:" or
  "state:" in prose, so a failed token exchange reads "exchange Twitch OAuth
  code: Twitch returned HTTP 400". Credential values in every key form stay
  redacted.
- `twi chat`, `twi login` and `twi doctor` warn when `config.toml` holds a
  token or client secret but is readable by group/other, and print the
  `chmod 600` fix. The file still loads.
- `twi login`'s localhost callback now rejects a request whose OAuth state or
  Host does not match with `400`, so a forged request can no longer block the
  real Twitch redirect. The callback server also bounds read, write and idle
  time at 10 seconds and sends `Cache-Control: no-store` and
  `Referrer-Policy: no-referrer`.
- A failed manual chat reconnect returns an error whose text has the OAuth
  token redacted, so logging it can no longer leak the token. The status bar
  message is unchanged.
- `twi chat` redacts the OAuth token from the error it prints and logs when
  the live chat source fails to start. The rest of the message, including an
  auth failure's login hint, is unchanged.
- `twi chat` prints `[redacted]` in place of a "start Twitch IRC chat" or
  "live chat" error whose text carries a credential pair such as
  `access_token=` or URL user info. Before, those two errors printed raw.
- The project website sets a strict Content-Security-Policy (same-origin
  only, no inline script or style, Trusted Types required), and
  `scripts/check-site.py` fails on inline code that the policy would block.
- The Stream Info, Stream Markers, clip and category search errors redact
  OAuth tokens and bearer credentials instead of showing the raw Twitch
  error. A rejected login on those screens and the follow list now says "run
  `twi login`" instead of the chat connection's IRC hint.
- `twi login` errors, chat and Twitch API errors, and `twi doctor` now redact
  the token in an `Authorization: OAuth <token>` header, in any letter case
  and as a quoted JSON pair. Before, only the debug log did.
- `twi logout` and `twi account remove` send Twitch the bare access token.
  After any refresh the saved token carries the IRC `oauth:` prefix, which
  Twitch called invalid, so logout redeemed the refresh token and revoked only
  the fresh token, leaving the saved one live until it expired.
- A token refresh saves its rotation only over the token it replaced. If the
  saved credentials changed meanwhile, it keeps them and the session adopts
  them, so a `twi login` of another account during a refresh can no longer
  end up holding the first account's tokens under the new identity. `twi
  login` (when saving) and `twi logout` (read, revoke, delete) now take the
  same per-store lock as the refresh, so logout can no longer revoke an old
  token, call the grant "already invalid" and delete the record while a
  session's fresh tokens stay live. `twi logout` exits 7 when it cannot take
  that lock.
- Bubble Tea v2.4.1 fixes GHSA-qc58-pfg9-7pph: a forged terminal size report
  in the input could make the renderer allocate an unbounded screen buffer. A
  local terminal reports its real size, so this mostly concerns programs fed
  untrusted input. It also no longer panics on an escape sequence with more
  than 32 parameters.
- The saved credential file is read strictly: a repeated member, a member
  name in another letter case, or invalid UTF-8 makes it malformed. Before,
  twi loaded the last of two access tokens, or a hand-edited
  `"Access_Token"` as the token. Files twi writes are unaffected.
- A malformed line from Twitch IRC no longer crashes twi. The IRC parser
  panicked on some lines, such as a badge tag with no `/`, an emote range
  past the end of the message, or a command missing its parameters, and the
  panic ended the process. The line is now skipped and reading continues.
  With the debug log on, a chat connection logs each one as
  `twitch.irc.malformed_line` with a short display-safe prefix.
- EventSub chat strips terminal control and bidi characters from a badge's
  set and version, as IRC chat already did and as it already did for the
  badge info. A hostile badge id could otherwise reach the terminal through a
  text badge label such as `[subscriber/12]`.
- Saved credentials, the accounts directory and the send-quota, connection
  and channel-lease state are read, written, removed and locked through the
  directory twi checked, held open. Swapping a directory above them after the
  check no longer moves the file twi reads, writes or locks elsewhere. Error
  messages are unchanged, except that a symlink in place of a send-quota or
  channel-lease lock file now fails as an insecure lock, as one in place of
  a journal already did, instead of with `too many levels of symbolic links`.

## [0.19.1] — 2026-12-19

### Security

- Release binaries are built with Go 1.27.5 instead of 1.27.2. A binary-mode
  `govulncheck` of the 0.19.0 binaries reports eight reachable Go
  standard-library vulnerabilities, all fixed by Go 1.27.5: GO-2026-7052
  (`net/http/httputil`), GO-2026-7051, GO-2026-7049, GO-2026-7037 and
  GO-2026-6859 (`net/http`), GO-2026-7039 (`mime/multipart`), GO-2026-7038
  (`encoding/json`) and GO-2026-6809 (`crypto/x509`). There are no other
  changes: upgrade by replacing the binary.

## [0.19.0] — 2026-10-12

### Added

- **Scriptable chat automation:** `produce`/`consume` and `-P`/`-C` aliases,
  batch input from messages/files/stdin, explicit multi-channel routing, replies,
  acknowledged Helix send receipts, safe JSONL/text output, and documented exit codes.
- **Durable local chat history:** a foreground SQLite recorder, per-channel tails,
  time-range queries, replay-follow, capture coverage/gap reporting, retention,
  pruning, and resumable cursors.
- **Full-text message search and offline upgrades:** `history search` and
  `history upgrade`, with explicit existing-store migration that preserves
  retention settings, store identity, and sequence numbers.
- **EventSub chat reading alongside IRC:** messages, structured fragments,
  badges, replies, notices, held-message status, moderation actions, and
  shared-chat source identity, with subscription limits and reconnect handling.
- **Private named accounts and device login:** select credentials with
  `--account`, request operation-specific capabilities, and use `login --device`
  to authorize in another browser without a localhost callback.
- **App-token sending:** delegated sender/channel authorization and explicit
  `--shared-chat source|all`, with source-only delivery by default.
- **Native IRC actions:** `produce --transport irc --action`, with truthful
  unconfirmed write receipts instead of claiming API acknowledgement.
- **Terminal history integration:** explicit TUI recording, read-only attachment
  to existing recorded history, and optional acknowledged API composer sends.
- **Operational tooling:** systemd, launchd, and Compose recorder examples,
  command completion/version output, and reproducible TUI CPU/allocation/memory
  profiling with workload budgets.

### Changed

- Migrated to **Bubble Tea v2.1.0 and Lip Gloss v2.0.6**, including native view,
  keyboard/paste/mouse/focus handling, resizing, and terminal restoration.
- Shared session readiness, reconnect, cancellation, token refresh, and
  account/channel rate limits across terminal and automation paths.
- Updated to **Go 1.27.2** and refreshed dependencies and analysis tools; aligned
  Docker, Snap, and GitHub Actions builds with the pinned toolchain.
- Release binaries for Linux/macOS amd64/arm64 now include CycloneDX SBOMs,
  unsigned build provenance, per-file checksums, and an aggregate checksum manifest.

### Fixed

- Explicit release versions take precedence over Go module pseudoversions in
  `twi version`, so published binaries report their exact release tag.
- Reconnect/shutdown races, hidden terminal connection failures, and unnecessary
  readiness timeouts when no channel is selected.
- Recorder overflow, final-flush errors, and end-of-query coverage checks now
  produce explicit failures/gaps rather than incomplete success claims.
- Bounded pending sends, scrollback, and local-echo tracking preserve drafts and
  prevent long-running memory growth. Either observation/ack ordering retains
  one message with its richer upstream metadata.
- Rich notice fragments retain system notification text, and action framing is
  removed correctly even when split around emote fragments.
- HTTP/rate-limit handling preserves status and quota details, respects
  cancellation, and never automatically retries an ambiguous send outcome.

### Security

- Moderation redacts removed messages/notices, text aliases, and reply previews,
  including legacy stores, user-message clears, and delayed duplicates.
  Schema 7 repairs existing privacy state; read-only legacy queries hide removed content.
- Named accounts never fall back to another account's credentials; OAuth results
  validate identity, client, and scopes before private persistence. Concurrent
  processes coordinate credential rotation.
- Device verification URLs and IRC wire inputs are validated; private device
  codes, tokens, secrets, and credential-bearing redirects stay protected.
- GitHub Actions references are pinned to immutable commits; release and
  packaging checks cover private state, nonroot recording, signals, real disk-full
  failures, and actual Snap installation/launcher behavior.

### Upgrade notes

- Historical queries use chat that your recorder already observed; they do not
  retrieve arbitrary earlier Twitch chat.
- Use `twi history upgrade --history PATH` for an existing store after making a
  consistent private backup. Stop its recorder before maintenance.
- Reauthorize the capabilities needed for new commands. IRC actions remain
  unconfirmed writes; Helix remains the acknowledged plain-message transport.

## [0.18.0] — 2026-10-06

### Changed

- **The TUI chrome was rebuilt on a semantic design-token layer.** Every
  palette (built-in or custom) now derives a full token set — canvas, raised
  surface, track, faint, accent-soft selection, and readable on-color pairs —
  and every surface styles from those tokens instead of raw palette fields.
- **The tab bar is now a pill strip on a quiet track** instead of a full-width
  gradient: the active tab is a solid accent pill that shimmers with the
  shared frame clock, inactive tabs recede to muted text.
- **The status line is segmented and semantic** instead of a flat accent
  block: LIVE/REC are solid badges that dim on the pulse's off beat, the
  channel name carries its connection-state color, dropped-message and
  clear-chat warnings go solid, and telemetry recedes from muted to faint.
- **Pickers, the command palette, and the Stream Info/Markers tabs highlight
  the selected row** on the accent-soft selection token with an accent
  marker, raise their query/header rows, and color failure/success rows.
- **Help renders keys as keycaps, the composer's focus rail shimmers** with
  the same gradient the pane frames use, and the splash boot meter is a
  sub-cell (eighth-block) gradient progress bar over a dim track.

### Security

- **Desktop notifications on Windows could run chat text as commands.**
  Notification titles and bodies were interpolated into a PowerShell string
  that evaluates `$(...)` expressions, so a crafted chat message could execute
  arbitrary commands when the notification appeared. Payloads are now escaped
  so they can only ever be literal text.

### Fixed

- **Quitting during a reconnect could hang the process forever.** A
  reconnection that lost its race with shutdown waited on a goroutine that
  was never started, while shutdown waited on the reconnection.
- **`/clip` clipped your own channel instead of the one on screen,** failing
  with "not currently live" unless you happened to be streaming yourself.
- **Follow annotations described follows of your own channel on every
  roster,** including channels you were only watching. They now appear only
  on your own channel — the only one Twitch lets you check.
- **A `config.toml` with ordinary TOML syntax broke or mangled settings.** An
  inline `# comment` became part of the value, a `[section]` header silently
  discarded every file setting, and `["a, b", "c"]` in a list was read as
  three entries.
- **`twi profile set` wrote your shell's environment into `config.toml`,**
  snapshotting unrelated `TWI_*` values alongside the theme you asked to
  change. Only the keys being changed are written now, and malformed hex
  colors are rejected instead of being saved.
- **Sending could silently queue into a void during a reconnect,** because
  the client still reported itself as connected. Sends are now refused until
  the connection is re-established.
- Mentions written adjacently (`@a@b`) missed the second one; an empty
  stream-info edit claimed "saved"; Page Up/Down on a zero-height layout
  scrolled a row; the chatter roster could evict the newest arrival instead
  of the oldest.
- Abandoned login attempts accumulated for the process lifetime, and a token
  response without a scope field failed the login even when validation
  confirmed the scopes.
- The credential store now validates the opened file rather than only its
  path, and a restrictive umask can no longer make first-time setup fail.
- **Values written by `twi profile set` read back mangled when they contained
  quotes or backslashes,** and a `#` after an escaped quote still truncated
  the value. Written values now round-trip exactly.
- **Clicking the tab bar could activate the wrong tab on narrow terminals,**
  where the bar falls back to compact labels but clicks were still matched
  against the full-width layout.
- **A second identical system notice (e.g. two `slow_on` messages) rendered
  the first notice's text,** because the chat row cache keyed on Twitch's
  reused notice IDs. Notices no longer carry those IDs into the cache.
- **Chat-bitrate metrics leaked memory all session with animations off,**
  because samples were only trimmed by the animation frame tick, which never
  runs in that mode.
- **A pasted `^A`-style control byte could send raw CTCP commands to the
  whole channel;** it is now stripped like other control characters.
- **Closing the client during an IRC dial could leak a session nothing could
  close;** a close landing mid-dial now disconnects as soon as the session
  registers.
- Stream-status and channel-metric poll failures, desktop-notification
  errors, and browser-open failures are no longer silently swallowed — they
  go to the debug log. A theme preview abandoned via tab switch or palette
  now reverts instead of sticking unsaved, `/clip` no longer resurrects a
  channel closed while the clip was in flight or accepts durations that
  overflow, and `twi config show` still prints when the credential store is
  unreadable. `twi profile set --config <file> <theme>` now parses flags in
  either order.

## [0.17.0] — 2026-08-21

### Fixed

- **Quitting could hang forever.** Closing the chat client while a reconnect
  was in flight deadlocked: the reconnect held a lock while waiting to report
  its failure, and the close was waiting for that lock before releasing it.
  This was reachable on ordinary shutdown, because that is exactly when nothing
  is reading connection states any more.
- **A channel opened with `/channels` stopped receiving messages after a
  reconnect,** while still showing as connected. Reconnecting builds a fresh
  connection from the configured default channels, and anything opened since
  startup was not replayed onto it. Auto-reconnect made this happen with no
  user action at all.
- **Credentials could be printed in Twitch API errors.** The redaction rules
  were copied into four packages and had drifted; the copy used by every Helix
  request never matched `access_token`, `oauth_token`, `code_verifier`,
  `code_challenge` or `state`, so an error body echoing one printed the value.
  Redaction now has a single owner.
- **The inspect panel could be used to write escape sequences to the
  terminal.** It deliberately shows a message exactly as Twitch delivered it,
  raw IRC tags included, and those were filtered for credentials but not for
  control characters.
- **`twi config show` left out seven settings** — `message_layout`,
  `badge_mode`, `highlight_emotes`, `full_username`, `sidebar_width`,
  `activity_width` and `scrollback_limit`. Setting them worked, but the command
  whose job is to tell you your configuration never mentioned them, so there
  was no way to confirm a value had been picked up.
- **A failed automatic reconnect reported itself as a manual one,** saying
  "manual reconnect failed" about something you had not done.
- **A channel name with leading whitespace kept its `#`,** so it never matched
  the same channel elsewhere in the program.
- **The IRC client could leak a connection** when closed at the moment a token
  refresh was installing a replacement session.
- **`space i` (inspect) appeared in no help screen,** and `space a` (show or
  hide the activity column) had fallen out of the developer documentation. The
  space leader chord is the least discoverable input twi has, so a binding
  missing from the help is a feature nobody finds.

### Changed

- **Redacted credentials read `<redacted>` consistently.** IRC connection
  errors previously printed `oauth:<redacted>`, keeping the prefix.
- **The debug log records a reply as a send.** `twitch.irc.reply` is gone;
  replies are `twitch.irc.send` with a `reply_to_message_id` field, and every
  send now also records whether it was a `/me` action, which was previously
  not observable.
- The Go toolchain is pinned to 1.26.6.

### Removed

- **The on-disk asset cache.** It was the download-and-cache stage of the
  inline image renderer, which was removed as a product decision (see
  [ADR 0003](docs/adr/0003-use-kitty-graphics-as-first-image-protocol.md),
  superseded); avatars, badges, emotes and emoji have rendered as text ever
  since, and nothing has written to the cache since then.

  `twi doctor` no longer prunes it. It instead reports a leftover
  `<cache>/assets` directory from an older version, with its size, and leaves
  removing it to you -- `doctor` is a diagnostic command and should not delete
  your files as a side effect of being asked for a report.

### Internal

- The Twitch integration is split into a domain model (`internal/twitch`) and
  its transports (`internal/twitch/helix`, `internal/twitch/irc`), with an
  import test enforcing that the model depends on neither. `twi doctor` moved
  out of the terminal UI package into `internal/doctor`. Roughly 1,400 lines of
  duplicated and dead code were removed, and the test suite gained coverage for
  several contracts that could previously be deleted without failing anything.


## [0.16.0] — 2026-08-18

### Added

- **The startup splash now plays a small chat.** Five kaomoji mascots talk to
  each other while twi loads, each message typing in behind a caret and the
  column scrolling once it fills, using the same per-author color hashing and
  the same `name: message` layout that real chat uses — so the splash previews
  what the app does instead of just saying it is busy. The splash runs for 10
  seconds and says `press any key to skip`, which any keypress does. It is
  omitted entirely with `animation_mode = "off"`, and the chat is dropped
  first on a terminal too short or narrow to fit it.

- **Resizable side panes.** `<` and `>` move the boundary between chat and
  the Activity column two cells at a time, with chat absorbing the
  difference; with the channel sidebar focused they resize that instead. `=`
  returns both panes to sizing themselves from the terminal width. A resize
  is a standing choice, so a pane keeps the width you gave it when the
  terminal is resized rather than springing back at the next breakpoint.
  Resizing stops before chat drops below 32 columns, because chat is the pane
  the app exists to show.
- **`space` `a` shows or hides the Activity column**, mirroring `space` `e`
  for the channel sidebar. The column previously appeared on its own above
  100 columns and could not be dismissed; it can now be hidden at any width,
  or shown on a terminal narrower than the automatic threshold as long as
  chat still fits.
- **`sidebar_width` and `activity_width` config keys**
  (`TWI_SIDEBAR_WIDTH`, `TWI_ACTIVITY_WIDTH`, both default `0` = automatic).
  Values are clamped to what the terminal can afford rather than rejected.

### Security

- **Chat text can no longer drive your terminal.** A terminal does not
  distinguish text to print from commands to obey: an escape character (`ESC`,
  byte `0x1b`) inside a message starts a command sequence, so anything after
  it is acted on rather than shown. Incoming chat was drawn without removing
  those bytes, which meant any chatter could clear every viewer's screen,
  reposition the cursor, or rewrite the window title just by typing the right
  characters — no interaction needed beyond the message appearing. All text
  arriving from Twitch — messages, display names, logins, badges, notices,
  sub and raid announcements, stream titles, category names, followers — is
  now stripped of control characters and of the invisible bidirectional marks
  that let one string display as another, both where it is parsed and again
  at the single point where it is drawn. Emoji, accents and non-Latin scripts
  are untouched.

### Fixed

- **Pressing `ctrl+r` during an automatic reconnect no longer makes chat drop
  again.** When the connection ended, twi waited a couple of seconds before
  retrying. Reconnecting by hand in that window brought chat back, and then
  the pending automatic retry woke up and tore the working connection down to
  start another one. Each automatic retry is now tied to the connection it was
  started for and stands down as soon as a newer one exists.
- **Quitting right after "automatic reconnect gave up" could crash instead of
  exiting.** The message announcing the retries had been exhausted was sent
  without checking whether shutdown had already begun, and could land on a
  channel that was being closed at that moment. Shutdown now waits for any
  retry still in flight before closing anything.
- **Turning the Activity column on with `space` `a` on a narrow terminal no
  longer squeezes chat into a ribbon.** Between 48 and 59 columns the column
  was drawn at its usual width of 28, leaving chat 20 to 31 columns — under
  the 32-column floor the feature is meant to guarantee. The automatic width
  is now capped by what the terminal can spare, exactly as a manual resize
  already was, so the column shrinks toward its 16-column minimum instead of
  taking the room out of chat.
- **OAuth token refreshes and Twitch API responses are read with a size
  limit.** twi runs for hours and refreshes its token on a timer; a response
  much larger than expected — from a broken endpoint or something in the
  network path — was read into memory with no ceiling. Every response body is
  now bounded, matching what the login flow already did.

## [0.15.0] — 2026-08-08

### Added

- **24 vibrant dark themes**, taking the built-in set from 33 to 57:
  `neon-tokyo`, `vaporwave`, `hotline`, `ultraviolet`, `orchid`, `plasma`,
  `sapphire`, `cyberpunk`, `bullion`, `amber-crt`, `midnight-ember`, `magma`,
  `blood-moon`, `ruby`, `matrix`, `toxic`, `emerald-noir`, `mint-noir`,
  `abyss`, `deep-ocean`, `arctic-neon`, `spectre`, `carbon`, and `obsidian`.
  Unlike the ported editor schemes, these are authored for twi: each starts
  from a near-black or true-black canvas and commits to one accent, for
  streamers who want the terminal to read as part of the overlay rather than
  disappear into it. `spectre` and `obsidian` are deliberately low-chroma for
  anyone who wants a black terminal without a neon accent — `obsidian` keeps
  color only for the roles that carry meaning, so warnings and errors are the
  only colored things on screen. All clear the same contrast bar as the rest
  — body text at 4.5:1 on both the canvas and pane surfaces, accent at 3:1 —
  with the tightest accent at 4.45:1.
- **`scrollback_limit` config key** (`TWI_SCROLLBACK_LIMIT`, default `2000`).
  Caps retained messages per channel. Set `0` to keep everything, at the cost
  of a repaint that slows down as the buffer grows.
- **First-time chatters are marked.** A `✦` before the name on a chatter's
  very first message in the channel, from Twitch's `first-msg` tag — the only
  reliable source, since a local roster cannot know whether someone has
  visited before. Hidden in `compact` layout and below 24 columns, where the
  space belongs to the message.

### Changed

- **`ctrl+e` (emote picker) is finally discoverable.** Key handling, the
  compact footer, the expanded help and the command palette were four
  separately maintained lists, and the emote picker — used dozens of times a
  session — had fallen out of every one of them. Help is now generated from a
  single keymap table, `ctrl+e`, `ctrl+t` and the four display toggles have
  command palette entries, and a test fails when a key is handled without
  appearing in the table.
- **`ctrl+l` now asks before clearing chat.** It discards the whole retained
  backlog for the channel and cannot be undone, from one keystroke, next to
  keys used constantly, on a tool that is often running during a broadcast.
  Press it twice; any other key cancels, and the status bar says so while the
  confirmation is armed. Clearing from the command palette is unchanged —
  picking it from a list is already deliberate.
- **`twi doctor` no longer says a missing `twitch_username` breaks live
  chat.** The login has been derived from the OAuth token since v0.12.0; the
  config value is only a fallback for when token validation is unreachable.
- **`twi chat` and `twi doctor` now warn when OAuth refresh cannot run.**
  `twi login` saves a refresh token and client ID but no client secret, and
  the refresh flow needs all three — so the documented setup held a refresh
  token it could never redeem, and live chat simply stopped when the access
  token expired (about 4 hours) with nothing having warned about it. Doctor's
  **client secret** check now names the consequence instead of calling the
  flow "optional", and reports which credential is missing rather than a bare
  "unavailable".

### Fixed

- **Chat no longer slows down over a long stream.** Every repaint re-rendered
  the entire retained backlog, and the backlog was never trimmed, so frame
  time grew with session length: `View()` measured 65ms at 1,000 retained
  messages and 325ms at 5,000, against a 100ms animation tick. Rendered rows
  are now memoized per message, only the visible window is styled, and the
  backlog is capped. The same measurements are now 4.1ms and 11.5ms.
- **A busy chat can no longer stall the connection.** `emitMessage` was the
  one emitter that blocked when its buffer filled, so a UI falling behind
  during a raid back-pressured into the goroutine that answers Twitch's
  keepalives — and Twitch dropped the connection. It now discards the oldest
  queued message instead, and the status bar reports `dropped=N` so the loss
  is visible rather than silent.
- **Messages that open with a long mention or emote keep their author.** A
  wrapping branch discarded the row it was abandoning. On the content pass
  that row is the one holding the timestamp, badges and name, so a message
  starting with a mention too wide to sit beside the prefix rendered with no
  author at all — at ordinary terminal widths, not just extreme ones.
- **Chat wraps between words instead of through them.** A long message used
  to break mid-word (`one two th` / `ree four f` / `ive six`). Words wider
  than the line still wrap by character, so nothing becomes unrenderable.
- **Chat reconnects on its own.** When Twitch closed the connection — a
  server restart, a momentary blip — chat stayed dead until someone noticed
  the silence and pressed `ctrl+r`, which mid-stream can be a long time. It
  now retries automatically with exponential backoff (2s doubling to 60s,
  giving up after roughly ten minutes) and says so if it gives up.
- **Sending too fast is refused locally instead of costing the connection.**
  Twitch allows 20 chat messages per 30 seconds and closes the connection —
  not just the message — when you exceed it. `SendResult.RateLimited` and the
  composer's rate-limited state both already existed with nothing setting
  them, so hitting the ceiling looked like a successful send. Twitch's
  duplicate-message rule is enforced the same way.
- **Sending on a dead connection no longer reports success.** The IRC library
  queues a message and returns nothing, so `Send` always reported the message
  as accepted even with the socket down; it was written into a buffer and
  never reached Twitch. Sends are now refused while disconnected.
- **Chat recovers from token expiry instead of dying at it.** A refresh
  rotates both tokens, but the reconnect path had captured the old ones, so
  `ctrl+r` — the recovery key the UI names — retried with credentials Twitch
  had already invalidated. Only one refresh was possible per process, so a
  session outliving two expiries ended with no way back. All ten Helix-backed
  features (LIVE indicator, follower/subscriber counts, `/clip`, markers,
  Stream Info, emote index) also froze the startup token and began returning
  401 after a refresh while chat kept working. One shared credential holder
  now serves all of them, and the refresh POST has a 15-second timeout where
  it previously had none.
- **Ordinary Twitch notices no longer look like auth failures.** Errors were
  classified by searching for `auth`, `invalid`, `permission` or `scope` in
  the message text, so `x509: certificate signed by unknown authority` was
  reported as a bad OAuth token, and a `no_permission` notice turned the
  status bar red on a perfectly healthy connection.
- **Deleting a message no longer reprints it.** Twitch's `CLEARMSG` carries
  the deleted message's text, and twi rendered that into a new visible notice
  while leaving the original in place — so moderating a message put its text
  on screen twice. Deletions, bans, timeouts and chat clears now redact the
  messages already on screen instead.
- **Outbound chat text is sanitized.** Carriage returns and newlines in a sent
  message could end the IRC command early, letting the remainder be parsed as
  a new command. Line breaks are now collapsed, other control characters
  dropped, and messages capped at Twitch's 500-character limit.
- **`message_layout`, `badge_mode`, `highlight_emotes` and `full_username` now
  apply to live chat.** The live and mock models were constructed separately
  and the live one never read these four settings, so they worked in
  `--mock` and did nothing against real Twitch. If you set any of them, live
  chat will now look the way it was already configured to.

## [0.14.0] — 2026-08-07

### Added

- **Animated text effects for chrome labels.** `internal/animation` gained a
  text-effect engine with four treatments — `typewriter` (caret reveal),
  `gradient-wave`, `shimmer`, and `bounce` (a marker with a fading trail) —
  rendered as a pure function of elapsed time on the existing shared ~10fps
  clock. Effects return styled cells rather than escape sequences, so the
  package keeps its terminal-free boundary.
- The **splash tagline now types in behind a blinking caret** and the
  strapline below it shimmers, both centered at their final width so the
  words no longer slide sideways as they appear.
- The **no-channels-open empty state** drifts an accent gradient through its
  headline and bounces an idle marker below the hints, so a waiting pane
  still reads as a live app.
- **20 more themes**, taking the built-in set from 13 to 33. Dark:
  `catppuccin-macchiato`, `catppuccin-frappe`, `rose-pine-moon`, `everforest`,
  `kanagawa`, `ayu-dark`, `ayu-mirage`, `night-owl`, `palenight`,
  `synthwave-84`, `oceanic-next`, `nightfox`, `zenburn`, `cobalt2`,
  `horizon`. Light — twi's first: `catppuccin-latte`, `rose-pine-dawn`,
  `gruvbox-light`, `solarized-light`, `github-light`. All are selectable from
  `ctrl+t`, `theme_name`, `TWI_THEME_NAME`, and `twi profile set`.
- Preset palettes are now covered by contrast tests: every role must be valid
  hex, body text must clear 4.5:1 on both the background and the pane
  surface, and the accent must clear 3:1 on the background.

### Changed

- Every text effect preserves its label's display width on every frame, and
  `animation_mode = "off"` renders the same wording and layout statically;
  `"reduced"` roughly halves the motion rather than disabling it.

## [0.13.0] — 2026-08-02

### Added

- **Channels can be opened and closed while twi is running.** `/channels` (or
  `space` `c`) opens a searchable picker that autocompletes from the channels
  you follow, lists what is already open, and accepts any typed name;
  `/channels somechannel` skips the picker. Opening joins on the existing IRC
  connection and closing parts it, so neither needs a reconnect.
- **`--channels a,b`**, a comma-separated companion to the repeatable
  `--channel`, on both `twi chat` and `twi setup`. The two accumulate.
- **Starting with no channel.** `twi chat` without a configured channel no
  longer exits; it opens on an empty state that names the ways to open one.
  Closing the last channel returns there rather than quitting.
- **`user:read:follows`** is now requested at login, backing the picker's
  autocomplete through Twitch Helix "Get Followed Channels". Tokens issued
  before this change keep working — the picker says the follow list is
  unavailable and falls back to open and configured channels until you run
  `twi login` again.
- **Mouse navigation across the shell**: clicking a tab switches screens,
  clicking a sidebar channel switches to it, clicking its `✕` closes it, and
  clicking a row in the command palette or a picker runs that entry.

### Changed

- **Vim/AstroNvim-style keys.** `i`, `o`, and `a` focus the composer; `esc`
  leaves it for the chat view with the draft intact; `j`/`k` select messages
  and move the sidebar highlight. The inspect panel moved from `i` to `K`
  (also `space` `i`), since `i` now means insert. `space` is a leader chord
  outside the composer: `e` toggles the channel sidebar, `c` opens the channel
  picker, `x` closes the active channel.
- The channel sidebar is now focusable (`tab` when visible) with `j`/`k` to
  move, `enter`/`l` to switch, `x` to close, and `h`/`esc` to leave.

### Removed

- **The permanent emotes quick-select strip on the main screen.** The dashboard
  no longer reserves a row below the composer for browsable emotes; that space
  now goes to chat. `ctrl+e` still opens the searchable emote/emoji picker,
  which remains the way to insert an emote. `tab` now cycles between chat and
  the composer only, and `left`/`right` no longer move an emote selection.

## [0.12.1] — 2026-08-01

Documentation and website only. No behavior changes; the `v0.12.0` binaries
remain current.

### Added

- This changelog.
- A "What's new" section on the [project website](https://worxbend.github.io/twi/).

### Changed

- Documented that `twitch_username` is optional and derived from the OAuth
  token, across the README, quickstart, auth, config, and troubleshooting docs.

## [0.12.0] — 2026-08-01

### Changed

- **The IRC login is derived from the OAuth token instead of config.** Twitch
  requires the IRC login to be the account a token was issued to, and the
  validation response already reports that account, so honoring a configured
  `twitch_username` that disagreed could only ever produce a login rejection.
  `twitch_username` is now optional and acts as a fallback for when token
  validation cannot reach Twitch.
- A `twitch_username` naming a different account is now a warning that names
  both accounts, not a startup failure. `twi doctor` reports it as stale config
  rather than as a token problem.

  This removes a confusing failure mode: signing in as one account and chatting
  in another channel is normal and always was allowed — the channels you join
  have never been tied to the account you authenticate as.

### Added

- A [project website](https://worxbend.github.io/twi/) with screenshots, the
  full theme set, an install path, and a keyboard reference, deployed to GitHub
  Pages from `site/`.
- Terminal screenshots generated from twi itself: `TestWriteDocsScreenshots`
  renders the real view and converts the ANSI output to SVG, so the images
  cannot drift from what the app prints. Regenerate with
  `TWI_WRITE_SCREENSHOTS=1 go test ./internal/app -run TestWriteDocsScreenshots`.

### Fixed

- Six pre-existing static-analysis findings that had been failing the CI quality
  gate on every push since mid-July.

### Unchanged

- Missing `chat:read`/`chat:edit` scopes still stop startup. Scopes are a real
  blocker; the username was not.

## [0.11.0] — 2026-08-01

### Added

- **Chatter roster.** Twitch membership (`JOIN`/`PART`) is now normalized into a
  per-channel roster that backs mention autocomplete, author metadata, the
  active-chatter count, and join/leave activity rows. It is best-effort by
  construction: Twitch batches membership, delays it, and stops sending it
  entirely for busy channels, so presence falls back to a message-recency
  window when membership is silent.
- **`@mention` autocomplete.** Type `@` and a prefix to complete from people
  actually in chat, ranked by who spoke most recently. <kbd>tab</kbd> accepts,
  arrows move, <kbd>esc</kbd> dismisses for that word only. The strip claims
  those keys only while it is open, so <kbd>enter</kbd> still sends.
- **Three message layouts** — `grouped` (one author header per run of
  messages), `inline` (the dense classic), and `compact` (text only) — cycled
  with <kbd>ctrl+g</kbd>.
- **Glyph badges** for broadcaster, moderator, VIP, subscriber and more,
  cycled with <kbd>ctrl+b</kbd> between `glyph`, `text`, and `off`.
- **Emote and emoji highlight chips**, toggled with <kbd>ctrl+y</kbd>.
- **Full usernames** (`DisplayName (login)`), toggled with <kbd>ctrl+n</kbd>.
- **Author context** beside each message: role, subscriber tenure, follow age,
  and how long twi has seen that person. Anything twi does not actually know is
  omitted rather than guessed — an absent "follows" note means "no follower
  data", never "does not follow".
- **A live active-chatter count** in the chat pane title, marked `~` when it is
  inferred from recency rather than membership.
- **Join/leave rows in the activity column**, with per-kind glyphs. Reconnect
  bursts collapse into a single rolling summary row rather than hundreds of
  lines.
- **Mouse focus for the emotes strip**, including selecting the emote under the
  cursor.
- New settings: `message_layout`, `badge_mode`, `highlight_emotes`, and
  `full_username`, each with a `TWI_`-prefixed environment variable. Runtime
  toggles persist to the config file; a failed write keeps the change and says
  so.

### Changed

- **Per-user color now carries into the message surface and gutter rail**, not
  just the nickname, so a person's block is recognizable at a glance. Notices
  and system rows keep neutral treatment rather than being tinted by a
  fabricated identity.
- **The theme picker is a full-screen page** rather than a strip docked under
  the chat, listing every preset with a swatch strip of its own palette.
  <kbd>home</kbd>/<kbd>end</kbd> jump to the ends of the list.
- **Badges default to glyphs** instead of bracketed `[moderator]` labels. Set
  `badge_mode = "text"` or press <kbd>ctrl+b</kbd> to restore the old look.
- **`?` no longer toggles help while the composer has focus**, where it is an
  ordinary character in the message being typed.

### Fixed

- **Request the `twitch.tv/membership` IRC capability.** twi overrode the
  library default with tags and commands only, so `JOIN`/`PART` never arrived.
- **Attach the user's own badges, display name, and color to local echoes**,
  sourced from `USERSTATE`. Twitch never echoes a user's own message back, so
  the broadcaster was the one person in chat whose own badge never rendered.

## [0.10.0] — 2026-07-17

### Added

- Grouped chat messages and refined UI motion.

## [0.9.0] — 2026-07-17

### Changed

- Refreshed TUI surfaces and nickname colors.

## [0.8.0] — 2026-07-17

### Changed

- Polished animated chat visuals.

---

Releases before `0.8.0` predate this changelog; see the
[commit history](https://github.com/worxbend/twi/commits/main) and the
[releases page](https://github.com/worxbend/twi/releases).

[Unreleased]: https://github.com/worxbend/twi/compare/v0.21.0...HEAD
[0.21.0]: https://github.com/worxbend/twi/compare/v0.20.0...v0.21.0
[0.20.0]: https://github.com/worxbend/twi/compare/v0.19.0...v0.20.0
[0.19.1]: https://github.com/worxbend/twi/compare/v0.19.0...v0.19.1
[0.19.0]: https://github.com/worxbend/twi/compare/v0.18.0...v0.19.0
[0.18.0]: https://github.com/worxbend/twi/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/worxbend/twi/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/worxbend/twi/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/worxbend/twi/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/worxbend/twi/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/worxbend/twi/compare/v0.12.1...v0.13.0
[0.12.1]: https://github.com/worxbend/twi/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/worxbend/twi/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/worxbend/twi/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/worxbend/twi/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/worxbend/twi/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/worxbend/twi/releases/tag/v0.8.0
