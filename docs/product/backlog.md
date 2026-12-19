# Initial Agent Backlog

Status: Historical backlog plus current post-MVP planning notes. It does not
track current task status.

Progress as of the initial swarm pass:

- Done: Phase 0 requirements matrix, risk register, backlog, and six ADRs.
- Done: Go module bootstrap, CLI shell, config precedence/redaction tests, normalized message model skeleton, Bubble Tea mock chat shell, module tool directives for `govulncheck`/`staticcheck`, Twitch IRC read adapter, the active-channel composer send queue, selected-message replies, `/me` action sends, and per-channel live routing.
- Current status labels: mock chat and diagnostics are ready; multi-channel live IRC read/send,
  multi-channel UX, redacted debug logging,
  OAuth login, setup, release binary/container packaging, and Unix restrictive
  credential-file persistence are partial or current for their documented
  paths, including refreshed-token persistence through the supported credential
  store. Credentialed Twitch release validation remains environment-dependent.
  Active live IRC reconnect restart and per-channel local filters are
  implemented.
- Credential rule: Twitch username/token values currently come from
  environment variables, the flat config file, or saved credentials on
  supported Unix platforms; environment and flat config values take precedence over
  saved credentials, and CLI overrides cover channel and config path.
- Remaining validation limits are environment-dependent: credentialed Twitch
  release checks and exact Docker CLI smokes on a Docker-enabled host.
- Terminal-image rendering (Kitty graphics, for avatars/badges/emotes/emoji)
  was designed, implemented, and later removed as a deliberate product
  decision; avatars, badges, emotes, and emoji now always render as text with
  no image mode to configure. See
  [adr/0003-use-kitty-graphics-as-first-image-protocol.md](../adr/0003-use-kitty-graphics-as-first-image-protocol.md)
  (superseded). The historical Phase 2/Phase 3 task entries below describe
  that now-reverted work and are kept only for background.

Each task is intended to fit one implementation loop. Agents should keep write scope to
the listed files where possible and use fakes before network-dependent code.

## Task 1

Task: Create ADR skeletons for Phase 0 architecture decisions.
Owner lane: Product architect.
Goal: Record the decisions that implementation agents should not re-litigate.
Context: `PLAN.md` requires ADRs for Twitch IRC MVP transport, Helix wrapper, Kitty graphics, normalized messages, animation scheduler, and Go toolchain management.
Files likely touched: `docs/adr/*`.
Implementation notes: Keep each ADR short: status, context, decision, consequences, verification. Use `PLAN.md` and `docs/product/requirements.md` as source.
Acceptance criteria: ADR skeletons exist for all six decisions and link back to the relevant product requirement IDs.
Verification: Read ADRs for consistency; `rg "Status:|Decision:" docs/adr`.
Risks: ADR path is outside the current Phase 0 write scope and needs explicit ownership.
Follow-ups: Fill in ADR consequences after Phase 1 interface design.

## Task 2

Task: Initialize Go module and CLI shell.
Owner lane: QA/release engineer.
Goal: Create a buildable project with a `twi` entrypoint.
Context: The repo currently needs Go module setup before implementation work can compile.
Files likely touched: `go.mod`, `go.sum`, `cmd/twi/main.go`.
Implementation notes: Use official Go tooling; set module name intentionally; avoid hand-editing dependency versions.
Acceptance criteria: `go test ./...` passes and `go run ./cmd/twi --help` prints basic help.
Verification: `go version`; `go mod tidy`; `go test ./...`; `go run ./cmd/twi --help`.
Risks: Local Go is `go1.26.0`, while verified stable is `go1.26.4`; rely on `GOTOOLCHAIN=auto`.
Follow-ups: Add pinned module tools.

## Task 3

Task: Pin Go toolchain and module tools.
Owner lane: QA/release engineer.
Goal: Make builds reproducible across agents.
Context: Phase 0 records `go1.26.4` as current stable on 2026-07-01.
Files likely touched: `go.mod`, `go.sum`.
Implementation notes: Set `go 1.26`, `toolchain go1.26.4`, and add Go `tool` directives for `govulncheck` and possibly `staticcheck`.
Acceptance criteria: Module records the stable toolchain and tools without unexpected dependency drift.
Verification: `go env GOTOOLCHAIN`; `go mod tidy`; `go test ./...`; `go tool govulncheck ./...` once added.
Risks: Tool support may lag the latest Go patch.
Follow-ups: Add CI gate for tooling commands.

## Task 4

Task: Implement config precedence and secret redaction.
Owner lane: Core TUI engineer.
Goal: Load credentials and options safely from flags, env, and config.
Context: MVP requires credentials and modes from env/config plus CLI channel/config-path overrides with no secret leakage.
Files likely touched: `internal/config`, `cmd/twi`.
Implementation notes: Implement precedence flags > env > file > defaults. Add redaction before any config output or error formatting.
Acceptance criteria: Username, token, channels, avatar mode, and animation mode resolve predictably; token is never printed.
Verification: Unit tests for precedence and redaction; `go test ./internal/config`.
Risks: Early CLI shape may change; keep config package independent.
Follow-ups: Add `twi config show` and `twi config path`.

## Task 5

Task: Build mock Bubble Tea shell.
Owner lane: Core TUI engineer.
Goal: Provide a runnable non-network TUI with the core layout.
Context: Phase 2 requires a status bar, viewport, composer textarea, compact help, resize handling, and theme.
Files likely touched: `internal/app`, `internal/theme`, `cmd/twi`.
Implementation notes: Use a single root model; keep update/view non-blocking; support narrow layout by hiding nonessential regions.
Acceptance criteria: `twi chat --mock` opens a TUI with status, chat viewport, composer, help, and coherent resize behavior.
Verification: `go test ./internal/app`; manual `go run ./cmd/twi chat --mock`.
Risks: Visual scope creep; keep this to shell and mock data.
Follow-ups: Add layout golden snapshots.

## Task 6

Task: Add deterministic typed-in animation for mock messages. Status: implemented in the current mock shell.
Owner lane: Motion engineer.
Goal: Prove incoming rows can reveal without blocking the TUI.
Context: Animation is core product behavior and must be tick-driven.
Files likely touched: `internal/animation`, `internal/app`, `internal/render`.
Implementation notes: Use an injectable clock/ticker. Reveal render fragments or grapheme units, not raw bytes.
Acceptance criteria: Mock messages reveal in `off`, `reduced`, and `fast` modes; input and scrolling remain responsive.
Verification: Fake clock tests; `go test ./internal/animation ./internal/app`.
Risks: Early renderer may be simple; preserve an interface for richer fragments.
Follow-ups: Add high-throughput degradation.

## Task 7

Task: Define `ChatClient` and normalized message model.
Owner lane: Twitch integration engineer.
Goal: Decouple UI/rendering from Twitch IRC library types.
Context: Architecture requires a Twitch transport boundary and normalized messages before real IRC work.
Files likely touched: `internal/twitch`, `internal/render`, `internal/app`.
Implementation notes: Include IDs, channel, timestamp, author fields, badges, fragments, emotes, reply metadata, type, moderation state, and raw tags for debug only.
Acceptance criteria: App can consume fake normalized messages through an interface; no Twitch library imports in `internal/app`.
Verification: Compile-time interface check; fake stream integration test; `rg "go-twitch-irc|helix" internal/app` returns no app coupling.
Risks: Over-modeling; include required fields but allow optional metadata.
Follow-ups: Add IRC adapter conversion.

## Task 8

Task: Implement Twitch IRC read path behind `ChatClient`.
Owner lane: Twitch integration engineer.
Goal: Receive real Twitch chat messages for one channel.
Context: MVP transport is Twitch IRC using `go-twitch-irc/v4`.
Files likely touched: `internal/twitch`, `internal/app`, `cmd/twi`.
Implementation notes: Connect over TLS through the library, request tags/commands, join one channel, bridge callbacks into typed Bubble Tea messages.
Acceptance criteria: Real channel messages appear live; connection and reconnect states are visible; invalid credentials produce actionable errors.
Verification: Unit tests with fake callbacks; manual low-traffic channel check; `go test ./internal/twitch ./internal/app`.
Risks: Requires Twitch credentials for manual verification.
Follow-ups: Add room state, notice, moderation, and reconnect edge cases.

## Task 9

Task: Implement composer send path and send queue. Status: implemented for active-channel normal sends, selected-message replies, and `/me` action sends.
Owner lane: Twitch integration engineer.
Goal: Send messages from the TUI without losing user text on failure.
Context: MVP needs IRC `Say` for the active channel and visible send status.
Files likely touched: `internal/app`, `internal/twitch`.
Implementation notes: Queue sends through commands; clear composer only after chosen queued/accepted state; expose rate-limit feedback.
Acceptance criteria: User can send a message to the active channel; failures show a reason and preserve text.
Verification: Fake sender success/failure tests; manual send to test channel; `go test ./internal/app ./internal/twitch`.
Risks: Twitch send restrictions may vary by account/channel.
Follow-ups: Validate live reply/action behavior with user-owned Twitch credentials.

## Task 10

Task: Implement render fragments, wrapping, and fallback styling.
Owner lane: Rendering engineer.
Goal: Render readable chat rows with stable fallback behavior.
Context: Rich rendering depends on fragments for text, mentions, badges, emoji, emotes, avatars, replies, and moderation state.
Files likely touched: `internal/render`, `internal/theme`, `internal/app`.
Implementation notes: Use width-aware layout, contrast-correct username colors, stable text-fallback placeholders, and golden snapshots.
Acceptance criteria: Normal, mention, reply, badge, emoji, emote-token, notice, deleted, and partially revealed rows render cleanly at multiple widths.
Verification: Golden tests for narrow/normal/wide rows; `go test ./internal/render`.
Risks: Unicode width mismatches across terminals.
Follow-ups: Image-backed asset rendering was later built and then removed;
avatars, badges, emotes, and emoji stay text-only going forward.

## Task 11

Task: Add asset pipeline interfaces and text fallback tests.
Owner lane: Asset/image engineer.
Goal: Prepare avatars, emotes, emoji, and badges without blocking MVP.
Context: Image rendering was core later scope at the time; MVP needed fallback contracts early, and those text fallbacks remain the permanent behavior after the image pipeline was later removed.
Files likely touched: `internal/assets`, `internal/storage`, `internal/render`.
Implementation notes: Completed initially in T015 with renderer placeholder
widths, context-aware storage cache contracts, and no-image fallback snapshots.
Later slices added public image downloading, disk cache write-through, bounded
PNG/JPEG/GIF preparation, a Kitty-compatible renderer, and visible-row asset
event wiring; that entire image pipeline was subsequently removed as a
deliberate product decision, and avatars, badges, emotes, and emoji now always
render as text. Do not download assets in `View`.
Acceptance criteria: Renderer can request asset placeholders and render fallbacks when assets are missing, disabled, or unsupported.
Verification: Fake cache/renderer tests; fallback golden snapshots; code search for I/O in render/view paths.
Risks: Designing too much before real assets; keep interfaces minimal.
Follow-ups: None; the image pipeline these follow-ups targeted was removed.

## Task 12

Task: Add first `twi doctor` diagnostics skeleton. Status: implemented in T016.
Owner lane: QA/release engineer.
Goal: Give users and agents a single command for setup visibility.
Context: OAuth token validation is now wired into `twi doctor`; diagnostics reduce support ambiguity without requiring login/setup.
Files likely touched: `internal/app`, `internal/config`, `internal/cli`.
Implementation notes: Completed in T016 with config path state, credential presence without values, token identity/expiry/scope validation, Twitch IRC reachability, terminal env hints, cache writability, feature modes, and redacted output.
Acceptance criteria: `twi doctor` runs without Twitch credentials and never prints secrets.
Verification: Unit tests for diagnostic redaction; manual `go run ./cmd/twi doctor`.
Risks: Terminal feature detection may be incomplete initially.
Follow-ups: Add interactive auth recovery for failed live-chat credentials.

## Expanded Implementation Plan

Status: Updated after the initial MVP slices. The current app already has a
Bubble Tea chat shell, deterministic mock mode, multi-channel Twitch IRC
read/send routing, replies, `/me` actions, typed reveal animation, config
precedence/redaction, diagnostics, normalized Twitch events, and always-on
text-only avatar/badge/emote/emoji rendering (the image metadata/cache/event
pipeline that once backed an optional image mode was removed). The
remaining plan below focuses on turning planned extension points into runnable
vertical slices.

### Phase 1: MVP Hardening And Reality Checks

Task: Reconcile documentation and runtime behavior.
Owner lane: QA/release engineer.
Goal: Make README, quickstart, config, auth, Docker, and
the product requirements describe the same shipped behavior.
Context: Several docs mention planned work that is now partially implemented,
while credentialed Twitch evidence remains environment-dependent. Non-Unix
saved credentials are out of scope. Terminal-image rendering was later removed
entirely, so `docs/terminal-images.md` was deleted; avatars, badges, emotes,
and emoji always render as text now.
Files likely touched: `README.md`, `docs/quickstart.md`, `docs/auth.md`,
`docs/config.md`, `docs/development.md`,
`docs/product/requirements.md`.
Implementation notes: Prefer explicit status labels: ready, partial, planned.
Do not document secrets or credential examples that look real.
Acceptance criteria: Users can identify the supported commands, required
credentials, config precedence, and Docker modes without
reading source.
Verification: `go run ./cmd/twi --help`; `go run ./cmd/twi config show`;
`go run ./cmd/twi doctor`; docs link/read-through check.
Risks: Documentation can drift again unless each feature slice updates docs.
Follow-ups: Add release checklist entries for docs parity.

Task: Validate live IRC behavior against Twitch with manual evidence.
Owner lane: Twitch integration engineer.
Goal: Confirm read, send, reply, `/me`, reconnect status, and credential
failure paths against a real low-traffic channel.
Context: Unit tests cover fakes and callback normalization, but Twitch
behavior still needs a guarded manual check.
Files likely touched: `docs/auth.md`, `docs/development.md`,
`docs/product/risk-register.md`, tests only if issues are found.
Implementation notes: Use a test account/channel. Never record or commit
OAuth tokens, client secrets, logs, terminal captures, or screenshots
containing credentials.
Acceptance criteria: Manual notes identify verified flows and any Twitch-side
limitations; failures produce actionable redacted errors.
Verification: `go test ./internal/twitch ./internal/app`; manual
`twi chat --channel <test-channel>` with read/send/reply/action checks.
Risks: Requires valid credentials and network access; send scopes or channel
permissions may vary by account.
Follow-ups: Convert any reproducible edge case into a fake-client or transport
unit test.

Task: Improve credential and token diagnostics before interactive login.
Owner lane: Auth/platform engineer.
Goal: Validate token identity, expiry, and scopes through Twitch OAuth/Helix
without exposing secrets.
Context: `twi doctor` reports credential presence and validates token identity,
expiry, scopes, username ownership, and refresh availability; IRC auth refresh
is in-memory only.
Files likely touched: `internal/twitch`, `internal/app/doctor.go`,
`internal/config`, `docs/auth.md`, `docs/config.md`.
Implementation notes: Added a small Twitch identity/validation client behind an
interface and wired it into `twi doctor`. Check `chat:read` and `chat:edit`;
report missing scope, expired token, username mismatch, and refresh
availability. Keep all error messages credential-safe.
Acceptance criteria: `twi doctor` distinguishes missing, malformed, expired,
wrong-user, and missing-scope credentials; tests prove redaction.
Verification: HTTP fake tests; targeted tests for `internal/twitch`,
`internal/app`, and `internal/config`; manual invalid-token doctor check.
Risks: Twitch API response shapes and rate limits can change; keep the adapter
thin and test with captured shape fixtures that contain no secrets.
Follow-ups: Reuse the validation client for `twi login`.

Task: Add high-throughput animation and rendering degradation tests.
Owner lane: Motion/rendering engineer.
Goal: Keep the chat responsive when busy channels produce more messages than
can be animated.
Context: The reveal queue is bounded, but stress behavior should be explicit.
Files likely touched: `internal/animation`, `internal/app`,
`internal/render`, `docs/development.md`.
Implementation notes: Prefer deterministic fake clocks and fake chat bursts.
Complete or skip older off-screen reveals when the queue is full.
Acceptance criteria: Input, scrolling, resize, and send state remain responsive
under burst loads; queue bounds are asserted.
Verification: `go test ./internal/animation ./internal/app ./internal/render`;
targeted race test if timing code changes.
Risks: Snapshot tests can become brittle if they assert decorative styling.
Follow-ups: Add a local stress/smoke command only if unit tests are not enough.

### Phase 2/3: Asset Metadata, Cache Pipeline, And Terminal Image Rendering (historical, reverted)

Status: This phase was fully implemented across several iterations — an
`internal/assets` resolver boundary, a persistent bounded disk asset cache,
Helix-backed avatar/emote/badge metadata resolution, emoji grapheme asset
mapping, terminal graphics capability detection, a Kitty-compatible image
renderer, and visible-row asset event integration into the chat model — and
was then removed in full as a deliberate product decision. Avatars, badges,
Twitch emotes, and standard emoji now always render as text (`[XY]` initials
chips, compact badge labels, matched emote tokens, native Unicode glyphs) with
no image mode, image cache/download path, or terminal-graphics dependency.
`avatar_mode` (`off` or `initials`) is the only surviving config knob from this
work. See
[adr/0003-use-kitty-graphics-as-first-image-protocol.md](../adr/0003-use-kitty-graphics-as-first-image-protocol.md)
(superseded) for the original decision record. No further tasks remain open
from this phase.

### Phase 4: Multi-Channel And Interaction UX

Task: Introduce channel state model before joining multiple channels.
Owner lane: Core TUI engineer.
Goal: Preserve per-channel history, composer draft, reply target, connection
state, selected message, unread count, and send queue.
Context: CLI allows repeated `--channel`, and live chat now accepts multiple
configured channels.
Files likely touched: `internal/app`, `internal/cli`, `internal/twitch`,
`docs/product/requirements.md`, `README.md`.
Implementation notes: First refactor the model around a single active channel
using the new per-channel structure, then enable multiple channels.
Acceptance criteria: Existing one-channel behavior is unchanged and tests cover
two isolated fake channels.
Verification: `go test ./internal/app ./internal/cli ./internal/twitch`;
manual mock one-channel and multi-channel smokes.
Risks: A broad model refactor can regress send/reply state; keep the first
slice behavior-preserving.
Follow-ups: Add sidebar UI.

Task: Enable live multi-channel join and switching.
Owner lane: Twitch integration engineer.
Goal: Join multiple Twitch channels and switch active chat from the TUI.
Context: The IRC library can join multiple channels, and the app now routes
messages, unread counts, scroll, drafts, replies, and sends per channel.
Files likely touched: `internal/twitch`, `internal/app`, `internal/cli`,
`docs/quickstart.md`, `docs/auth.md`.
Implementation notes: Route incoming messages by normalized channel, keep
sends tied to active channel, and expose channel-level connection states where
available.
Acceptance criteria: Messages from two fake and live channels remain separate;
unread counts update when inactive.
Verification: Fake multi-channel tests; manual two-channel Twitch check.
Risks: Twitch connection events are connection-level, not per-channel; the app
copies them onto configured channel states.
Follow-ups: Add reconnect isolation if transport supports it.

Task: Add channel sidebar and keyboard navigation. Status: implemented for keyboard switching, normal/wide sidebar rendering, and narrow status collapse.
Owner lane: UX/TUI engineer.
Goal: Make multi-channel state visible and keyboard-first.
Context: Current layout focuses on status, viewport, composer, and help.
Files likely touched: `internal/app`, `internal/theme`, `docs/development.md`.
Implementation notes: Keep narrow layout usable by collapsing or hiding the
sidebar. Avoid making mouse required.
Acceptance criteria: Users can switch channels, see unread counts and
connection state, and keep drafts per channel.

Current implementation: `[` and `]` switch the active channel from chat focus.
Normal and wide layouts render a channel sidebar with active-channel,
connection, and unread indicators. Narrow layouts hide the sidebar and keep
channel count plus unread total in the status line.
Verification: Layout snapshot tests at narrow/normal/wide widths; key-binding
tests; manual resize check.
Risks: Terminal width pressure can make the UI noisy.
Follow-ups: Add richer channel switcher polish only after manual terminal UX
evidence shows a gap.

Task: Add optional mouse support. Status: implemented for wheel scroll, channel click, composer focus, and message selection.
Owner lane: UX/TUI engineer.
Goal: Support mouse scroll, channel click, composer focus, and message select
without weakening keyboard workflows.
Context: Mouse is optional and can be disabled through config or environment.
Files likely touched: `internal/app`, `internal/config`,
`docs/product/requirements.md`, `docs/config.md`.
Implementation notes: Gate mouse support behind config or terminal capability.
Keep behavior deterministic in tests.
Current implementation: `enable_mouse` and `TWI_ENABLE_MOUSE` control Bubble
Tea cell-motion startup and direct mouse-event handling. Mouse wheel scrolls
the chat viewport, sidebar clicks switch channels, composer clicks focus the
composer, and message clicks select reply context.
Acceptance criteria: Mouse interactions work when enabled and all workflows
remain accessible by keyboard.
Verification: Bubble Tea mouse event tests; manual terminal mouse check.
Risks: Terminal mouse reporting varies; make it easy to disable.
Follow-ups: Add clickable URLs only after security/UX review.

Task: Add command palette and inspect panel.
Owner lane: UX/TUI engineer.
Goal: Provide discoverable actions and a focused way to inspect message,
author, badge, and raw diagnostic metadata.
Context: Raw IRC tags are retained only for diagnostics/debug views.
Files likely touched: `internal/app`, `internal/render`, `internal/twitch`,
`docs/development.md`.
Implementation notes: Redact any credential-like values before showing raw
metadata. Keep the main chat uncluttered.
Current implementation: T027 adds the selected-message inspect panel. Press
`i` from chat focus to open or close it, and `esc` closes it before clearing
the reply selection. The panel shows normalized message, author, badge, and
raw tag diagnostics with credential-shaped values redacted before display.
Composer text, selected reply context, and scroll offset are preserved while
the panel opens and closes. T028 adds `ctrl+p` command palette modal state for
common chat actions, help/inspect toggles, focus, reply mode, scrolling,
local message filters, channel switching, active-channel local clear,
reconnect requests, and quit.
Palette filtering owns typed input while open, closes deterministically on
`enter` or `esc`, and preserves drafts, reply context, and selected messages
unless the executed command intentionally changes that workflow.
Acceptance criteria: Palette can trigger common actions; inspect panel shows
safe metadata for selected messages.
Verification: Redaction tests; key-binding tests; snapshot tests.
Risks: Debug views can accidentally expose sensitive data if not filtered.
Follow-ups: Write-only OSC 52 clipboard copy (selected message text `y`,
author login `Y`, and first URL `u`, from chat/inspect and the command
palette) passed the [ADR 0012](../adr/0012-terminal-text-sanitisation.md)
security review and is implemented with `textsafe.Display` sanitisation,
secret redaction, and no clipboard reads; bulk/file export remains outside
that sign-off. Live reconnect restart
is now implemented for the CLI's IRC source through the optional app-side
capability, while clients without that capability still report reconnect as
unavailable.

### Phase 5: Login, Setup, And Secure Storage

Task: Implement `twi login` OAuth device flow or local callback flow.
Owner lane: Auth/platform engineer.
Goal: Let users validate Twitch OAuth credentials without manually pasting
tokens into terminal output.
Context: On supported Unix builds, the CLI wires `twi login` to a
browser/local-callback flow and saves successful login results through the
private credential store. Setup can hand off to this same login/storage path.
Files likely touched: `internal/cli`, `internal/config`, `internal/twitch`,
`docs/auth.md`, `docs/quickstart.md`.
Implementation notes: The implemented flow requests only required scopes first:
`chat:read` and `chat:edit`, opens a browser, waits on a localhost callback, and
does not print token values.
Acceptance criteria: On supported Unix platforms, login validates the resulting
token, saves it through the credential store, and prints safe next steps.
Unsupported non-Unix builds report a redacted actionable storage error before
opening the browser.
Verification: HTTP fake flow tests; CLI fake callback tests; secret redaction
search.
Risks: OAuth UX and Twitch app registration requirements can be confusing.
Follow-ups: Add account switch/logout.

Task: Add secure credential storage.
Owner lane: Auth/platform engineer.
Goal: Store tokens through the defined credential boundary without relying on
plain config for new saves.
Context: Config files and env vars work, and `internal/storage` now defines
`CredentialStore`, test fakes, a redacted record DTO, explicit file marshal
helpers, and a restrictive fallback JSON plan.
Files likely touched: `internal/storage`, `internal/config`, `internal/cli`,
`docs/auth.md`, `docs/config.md`.
Implementation notes: Implement the fallback file on Unix builds with exact
`0700` directory and `0600` file permissions before advertising saved login
credentials. Keep env/config compatibility. Disable non-Unix fallback behavior
by product scope. Do not claim any credential backend beyond the Unix
credential-file store.
Acceptance criteria: On supported Unix platforms, `twi login` can save credentials
through the boundary; fallback files are never group/world-accessible; config
output, doctor, and errors stay redacted. Unsupported non-Unix builds do not
imply Unix mode semantics.
Verification: Interface fake tests; fallback permission tests; unsupported
non-Unix platform-gated tests; redaction tests.
Risks: Non-Unix builds must keep failing closed for saved credentials rather
than implying Unix permission semantics.
Follow-ups: Config migration helper.

Task: Add first-run setup wizard.
Owner lane: UX/platform engineer.
Goal: Guide new users through channel, auth, avatar mode, animation mode, and
login/storage handoff.
Context: Manual config is workable but not friendly. The implemented setup
command writes non-secret flat config values and can hand off to `twi login` or
`twi login --dry-run`.
Files likely touched: `internal/cli`, `internal/config`, `docs/quickstart.md`.
Implementation notes: Keep noninteractive flags/env viable for automation and
Docker. Never prompt for OAuth tokens, refresh tokens, callback codes, OAuth
state, authorization URLs, or client secrets.
Acceptance criteria: A new user can create or update username, client ID,
channels, avatar mode, mouse mode, and animation mode from prompts or
noninteractive flags, then explicitly hand off to login/storage.
Verification: CLI prompt tests with fake stdin/stdout; noninteractive setup
smoke; manual first-run smoke.
Risks: Prompt flows can block automation; `--non-interactive` and
`--login-dry-run` provide bounded alternatives.
Follow-ups: Add config migration when schema changes.

### Phase 6: Release, Operations, And Quality Gates

Task: Add CI for formatting, tests, vet, race, static analysis, and vulnerability checks. Status: implemented.
Owner lane: QA/release engineer.
Goal: Make the documented quality gate automatic.
Context: `.github/workflows/ci.yml` implements the credential-free quality gate.
Files likely touched: `.github/workflows/*`, `docs/development.md`,
`README.md`.
Implementation notes: Keep network-heavy or credentialed checks separate from
default pull request gates.
Acceptance criteria: Pull requests run `go fmt`/diff check, `go vet ./...`,
`go test ./...`, targeted race tests, `go tool staticcheck ./...`, and
`go tool govulncheck ./...` where feasible.
Verification: GitHub Actions run; local equivalent commands.
Risks: Latest Go/toolchain availability can lag in hosted runners.
Follow-ups: Hosted execution remains a separate validation record. Release and Snap workflows already exist.

Task: Add release packaging. Status: implemented for the dry-run artifact path;
final release-candidate validation remains tracked separately.
Owner lane: QA/release engineer.
Goal: Build reproducible binaries and container images for supported
platforms.
Context: The release dry-run now builds the supported binary target matrix,
checksum files, and the Docker image. It smokes help, doctor, and mock chat
with isolated config/cache directories and empty credential environment
variables. Exact Docker CLI validation still depends on a Docker-enabled host.
Files likely touched: `Dockerfile`, `compose.yaml`, `.github/workflows/*`,
`docs/docker.md`, `README.md`.
Implementation notes: Publish checksums and keep private-image guidance before
public distribution decisions. Release binaries now carry SBOMs and
Sigstore-signed build provenance attestations; package-manager manifests,
code signing, notarization, and registry publishing remain future work.
Acceptance criteria: Tagged builds produce binaries and a container image that
can run `twi --help`, `twi doctor`, and mock chat without reading local
credentials.
Verification: Release dry run; exact Docker container smoke on a host with
Docker access; checksum validation.
Risks: Terminal TUI behavior inside containers needs clear documentation.
Follow-ups: Package manager manifests only after CLI stabilizes.

Task: Add observability and debug logging controls. Status: implemented for
opt-in redacted JSON debug logs; richer support bundles remain future work.
Owner lane: Platform engineer.
Goal: Help users debug connection, asset, and render issues without leaking
secrets or cluttering chat.
Context: Runtime debug logs now cover chat/login/doctor command phases, live
transport events, sends, asset resolution/downloads, avatar lookup, and render
batch outcomes with curated fields.
Files likely touched: `internal/app`, `internal/config`, `internal/twitch`,
`docs/development.md`, `docs/auth.md`.
Implementation notes: Default to quiet. Redact credentials and raw OAuth-like
strings. Keep logs out of the main TUI unless explicitly requested.
Acceptance criteria: Users can enable debug logs for auth/connect/assets with
redacted output and no secrets in tests.
Verification: Redaction tests; secret-pattern search; manual debug run.
Risks: Logs can capture non-secret chat metadata such as channel names,
usernames, message IDs, hostnames, counts, and timing; document privacy
implications before support sharing.
Follow-ups: Add structured bug-report bundle only after privacy review.

## Cross-Phase Rules

- Each feature slice must update the relevant docs in the same change.
- Each behavior change must include focused tests near the affected package.
- Keep `internal/app` free of concrete Twitch IRC or Helix client types.
- Keep network and filesystem work out of Bubble Tea `Update` and `View`
  paths unless it is explicitly asynchronous and cancellable.
- Keep avatars, badges, emotes, and emoji text-only; do not reintroduce an image rendering path.
- Redact OAuth tokens, refresh tokens, client secrets, and credential-looking
  values in errors, config output, doctor output, logs, tests, and snapshots.
- Prefer `go fmt ./...`, `go vet ./...`, and `go test ./...` as the default
  handoff gate; add race/static/vulnerability checks for wider changes.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](../automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.
