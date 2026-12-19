# Development

This document summarizes the development workflow and architecture for `twi`. It describes the current MVP implementation plus planned extension points. Start with [../CONTRIBUTING.md](../CONTRIBUTING.md) for the contribution flow, [code-style.md](code-style.md) for local code rules, and [architecture.md](architecture.md) for the runtime data-flow map.

## Current State

- [index.md](index.md) states the source of truth: the docs in this directory and the code. `PLAN.md` is the original implementation plan, kept as history.
- The current stable Go version was verified as `go1.27.5` on 2026-12-18.
- The Go module uses `go 1.27.0` and `toolchain go1.27.5`.
- `govulncheck`, `staticcheck` and `deadcode` are pinned as Go module tools.
- Use Go modules only. Do not use GOPATH workflows.
- Ready behavior: a deterministic non-network Bubble Tea mock shell, config path/show commands, and text/initials/Unicode/badge/emote-token fallback rendering.
- Partially shipped behavior: multi-channel live Twitch IRC read/send with startup token validation when Twitch OAuth validation is reachable, active-channel composer sends, selected-message replies and inspect diagnostics, `/me` action sends, keyboard-first channel sidebar, command palette, per-channel local message filters, focus-aware Twitch event notifications, optional mouse support, and Twitch emote autocomplete backed by Helix global/channel emote metadata. Avatars, badges, Twitch emotes, and standard emoji always render as text (initials chips, badge labels, emote tokens, Unicode glyphs); there is no image decode, download, or terminal-graphics rendering path. Ready diagnostics include opt-in redacted JSON debug logging plus `twi doctor` checks for credential presence, Twitch OAuth identity/expiry/scope validation, refresh availability, username mismatch, Twitch reachability, terminal hints, cache writability, and feature modes.
- Partially shipped auth/setup behavior: `twi setup` writes non-secret config values and can hand off to login; on supported Unix builds, `twi login` runs a browser/local-callback OAuth flow with a `--dry-run` explanation path and saves returned tokens without printing them through the restrictive credential-file fallback. Non-Unix builds keep saved credentials disabled and env/config credentials remain the supported path.
- Current environment-specific manual evidence is recorded in
  [manual-validation.md](manual-validation.md), including checked PTY sizes and
  credential-free smoke paths.
- Twitch username/token credentials currently come from environment variables, the flat config file, or saved credentials on supported Unix platforms; environment and flat config values take precedence over saved credentials, refreshed live IRC tokens are saved through the supported credential store when possible, and CLI flags currently override channels and config path only.
- The shell handles resize, terminal focus reporting, vim-style focus (`i`/`o`/`a` to the composer, `esc` back to chat) plus `tab` cycling through chat/composer/sidebar, a `space` leader chord (`e` sidebar, `c` channel picker, `x` close channel, `i` inspect, `a` activity column), side-pane resizing with `<`/`>` and `=` to return both panes to automatic sizing, runtime channel open/close through the `/channels` picker and sidebar, channel switching via `[`/`]`, active-channel filter toggles via `1` through `4` plus `0` reset, a normal/wide channel sidebar with unread counts, connection indicators, and filter markers, collapsed narrow-width channel status, command palette via `ctrl+p`, expanded help via `?`, page-key viewport scrolling, selected-message reply mode with `up`/`down` or `j`/`k` and `r`, selected-message inspect with `K`, `esc` inspect/reply cancellation, optional mouse wheel/tab-bar/sidebar/overlay/composer/message interactions, composer text entry, Enter-to-send for live clients, local rows for successful sends before any transport echo, reduced narrow-width status/help text, send status feedback, focus-aware system-event notification summaries, and tick-driven reveal animation for scheduled incoming mock messages.

## Architecture Lanes

Each package's context, layer and responsibility is listed under
[Packages](architecture.md#packages) in the architecture doc, and
[ADR 0011](adr/0011-bounded-contexts-and-layering.md) is the source of truth
for the allowed import edges. Keep boundaries strict:

- UI should depend on internal interfaces, not Twitch library types.
- Twitch/network code should not depend on Bubble Tea components.
- Rendering should consume normalized messages and assets, not raw IRC strings.
- Debug logging should use `internal/debuglog` and curated fields only; do not
  log raw `ConnectionState`, `ChatMessage`, raw IRC events, transport events,
  send results, raw tag maps, source URLs, or transport errors.
- Chat-row reveal (`internal/reveal`) should consume render rows/fragments, not raw strings; queue overflow completes the oldest active reveal immediately so callers can render it statically. App views also render new messages statically while the chat viewport is scrolled away from the bottom so off-screen traffic cannot grow a reveal backlog or shift the user's current page.
- Network work must not block Bubble Tea `Update` or `View`; asset fallback rendering (avatars, badges, emotes, emoji) is pure, synchronous row construction with no image decode/download/cache step in the render path. Emote autocomplete metadata lookups flow through debounced Bubble Tea commands instead of blocking `Update`/`View`.

## Core Interfaces

The plan calls for interfaces around:

- `ChatClient`
- `MessageStream`
- `Sender`
- `IdentityLookup`
- `MetadataLookup`
- `AssetCache`
- `SystemNotifier`
- `AnimationClock`

`internal/livechat.Source` is the app-facing message and connection-state stream, and `livechat.Sender` the optional send contract. Send results can carry accepted, failed, or rate-limit-like feedback so the composer can clear accepted sends and restore unsent text on failure. Live messages, notices, drafts, replies, send state, unread counts, local filters, and scroll offsets route through per-channel state keyed by normalized channel name; outbound sends use the currently active channel. Local filters are view predicates only: they can narrow the active channel to mentions, broadcaster/mod/VIP rows, notices/system rows, and error-like rows, but they do not delete stored history, unread counts, drafts, selected-message reply context, or send state. Normalized system-event IDs on notice/system messages drive focus-aware notifications: the model emits a `SystemNotifier` command when an event such as a raid arrives for an inactive channel, while the terminal is blurred, or while another in-app panel has focus; the interactive default notifier attempts a dependency-free desktop notification through the host platform (`notify-send`, `osascript`, or PowerShell toast APIs), falls back to a terminal bell, and keeps the latest notification summary visible in the status line. The command palette is model-local modal state: `ctrl+p` opens it, typed input filters deterministic commands, `enter` executes the selected command, and `esc` closes it without mutating composer drafts, reply context, or selected-message state. Palette actions are backed by the same keyboard-accessible handlers as normal input where practical, including help/inspect toggles, focus, reply, scroll, local filter toggles/reset, channel switching, active-channel local clear, and reconnect restart through the optional `livechat.Reconnector` source capability. When a client does not implement that optional capability, the model reports reconnect as unavailable instead of leaving the channel in a reconnecting state; repeated requests while a restart is running report in-progress feedback. The live IRC client used by CLI startup owns a transport factory, closes the active transport and stream before constructing the replacement, and keeps the same app-facing message/state channels so per-channel history, drafts, reply selection, unread counts, filters, and scroll state survive restart attempts. The inspect panel reads the existing selected-message ID, displays normalized message, author, badge, and raw tag diagnostics, and redacts credential-shaped values before fitting lines. Twitch IRC connect/reconnect/disconnect events are connection-level callbacks, so the app copies those states onto configured channels instead of treating them as independent per-channel transport events. `render.FallbackAssetOptions` carries the `ShowAvatars` flag (set from `avatar_mode != "off"`) that gates whether the avatar chip fragment is included in a rendered row. No path resolves, downloads, or caches image bytes; `twi doctor` only reports a leftover image cache from the removed feature. Use `livechattest.Fake` (`internal/livechat/livechattest`) for deterministic tests.

## Tooling

`scripts/check.sh` runs the credential-free gate the way CI does. Each stage is
one job of `.github/workflows/ci.yml`. Run the stage a failing job names, or
every stage before opening or updating a pull request:

```sh
scripts/check.sh all
```

| Stage | What it runs |
| --- | --- |
| `lint` | Repository checks: the toolchain pin (`scripts/check-toolchain.sh`), the SQLite driver pins (`scripts/check-sqlite-libc.sh`, see [Updating dependencies](#updating-dependencies)), the action pins (`scripts/verify-action-pins.py`), the site references, Markdown links and anchors, and the docs index, which must link every `docs/*.md` page (`scripts/check-site.py`) and the walkthrough controls (`scripts/walkthrough_pressed_test.js`, which needs Node.js). Go checks: `go mod tidy`, `gofmt -s` (over the Go files git tracks or would add, so ignored caches such as `.gomodcache/` stay out) and `go fix` change nothing; `go vet` for the host and for `GOOS=windows`; staticcheck, then a `U1000`-only run without tests; deadcode reports nothing. Uncommitted changes pass `git diff --check`. |
| `test` | `go test -count=1 -shuffle=on ./...` |
| `race` | `go test -count=1 -race ./...` |
| `vuln` | govulncheck over `./...` |
| `package` | Builds `cmd/twi` and runs the credential-free smoke commands (`version`, `completion bash`, `produce --dry-run`, the `--help` pages, `chat --mock` with one and with two channels, `doctor`, `config show`), the release dry-run with its Docker image (below), the supervisor example validation (`scripts/operations/validate-supervisors.py`) and the PTY keyboard, mouse, paste, focus and resize test (`scripts/test-tui-pty.py`). Needs Docker. |
| `hooks` | Points git at `.githooks` (`git config core.hooksPath .githooks`). Not part of `all`. |
| `all` | `lint`, `test`, `race`, `vuln` and `package`, in that order. |

Every run uses fresh `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_STATE_HOME`
directories, sets `TERM=xterm-256color` and empties the `TWI_TWITCH_*` and
`TWITCH_*` credential variables, so no stage reads your own config, secrets or
Twitch account. Go's build cache and env file and the staticcheck cache stay
where they were, so runs stay warm, and `-count=1` keeps a restored build cache
from replaying earlier test results.

`staticcheck.conf` turns on every staticcheck check, doc-comment and naming
style included. The `U1000` run without tests reports production code that
only tests use. The Windows vet type-checks the `!unix` files, such as the
fail-closed credential store, that a Linux build skips. `-shuffle=on` runs
tests in a random order and prints the seed; rerun a failure with
`go test -shuffle=<seed>`.

`scripts/check.sh hooks` turns on `.githooks/pre-commit`. It rejects a commit
whose staged Go files `gofmt -s` would change, whose staged changes fail
`git diff --cached --check`, or, when a Go file, `go.mod` or `go.sum` is
staged, whose module files `go mod tidy` would change. `git commit --no-verify`
skips it once. `.editorconfig` sets tabs for Go, LF line endings and a final
newline, and leaves the bytes of `testdata` files alone.

### CI jobs

`.github/workflows/ci.yml` runs on pull requests, on pushes to `main` and on
manual dispatch. A new push to a pull request cancels the run it replaces;
runs on `main` and manual dispatches never wait for or cancel one another, so
every pushed commit gets its own results. The gate is five parallel jobs, one
per stage: `lint`, `test`, `race`, `vuln` and `package`, so a failing
vulnerability scan does not hide the test results.
Their job ids are the check names; keep them stable. `lint` also audits
`.github/workflows` with `zizmor` (`zizmorcore/zizmor-action`, SHA-pinned and
locked to exact `version: 1.33.1`, using `--persona auditor`,
`--strict-collection`, and `advanced-security: false` for plain console output
so `lint` stays read-only without `security-events: write`). `.github/zizmor.yml`
enforces the hash-pinning policy (`"*": hash-pin`) and records each accepted
suppression with its rationale. Run the same check locally with
`uvx zizmor==1.33.1 --persona auditor --strict-collection .` (or pass
`--offline` without a GitHub token). `lint` also runs
`git diff --check` over the pull request against its base, or over the pushed
commits; `git diff --check origin/main...HEAD` does the same for a local
branch. On a pull request that changes `.github/workflows`, `lint` also checks
each action pin against its upstream tag
(`scripts/verify-action-pins.py --online`). After the unit tests, `test` runs
the root-only private-file ownership tests in `internal/privatefs` and
`internal/storage`, whose test binaries run under `sudo` (ADR 0013).

Three more jobs never block a merge:

- `macos` runs `go vet ./...` and `go test -count=1 ./...` on `macos-latest`.
  Make it required, by removing its `continue-on-error` and adding it to the
  required checks, once it has passed on every `main` run for two weeks.
- `go-next` builds, vets, runs the tests and checks `go fix -diff` with the
  next Go release candidate (`GOTOOLCHAIN=go1.28rc1`). The candidate's
  `go fix` may propose rewrites that the pinned toolchain's does not. Apply
  one in a change of its own as soon as the pinned toolchain has the API it
  uses, so the job stays green; only a rewrite that needs the new release
  waits for the toolchain bump. Delete the job once Go 1.28.0 is stable and
  the ADR 0006 toolchain bump to it has landed.
- `perf-evidence` compares benchmarks with the base commit
  ([TUI performance](tui-performance.md#ci-performance-evidence)).

The weekly `.github/workflows/dependency-review.yml`, which can also be
dispatched by hand, checks the toolchain and SQLite driver pins, lists
available module updates (`go list -m -u all`), runs govulncheck over the
source, verifies the action pins against their upstream tags
(`scripts/verify-action-pins.py --online`), and scans the latest release's
`twi_linux_amd64` with govulncheck's binary mode. On the 1st of every month,
and on manual dispatch, its `reproducible-release` job rebuilds the latest
release's `twi_linux_amd64` from its tag and requires the published bytes
([Reproduce a release](release.md#reproduce-a-release)). When a scheduled run
fails, its `report-failure` job, the only job with `issues: write`, comments
the run URL on the open "Scheduled dependency review failed" issue or opens
one.

Only the snap build, monthly and on manual dispatch, and the tag release
workflow run separately ([Release packaging](release.md)). Credentialed Twitch
chat stays a manual check.

To run the release dry-run locally (CI tags its image `twi:ci` instead):

```sh
scripts/release-dry-run.sh --out /tmp/twi-release --image twi:local
```

That dry-run builds the supported trimmed binary matrix, emits and verifies
SHA-256 checksums, builds the Docker image, and smokes help, doctor, and mock
chat with temporary config/cache directories and Twitch credential environment
variables cleared. The tag release workflow (`release.yml`, on manual dispatch
or a `v*` tag) runs the same script with `--skip-docker` to build the artifacts
it publishes. See [release.md](release.md) for the automated versus manual
release check split.

Two more credential-free checks cover setup and the live chat path:

```sh
go run ./cmd/twi setup --non-interactive --config "$(mktemp -d)/config.toml" --username example --channel example --login-dry-run
go run ./cmd/twi chat --channel example
```

The live chat smoke command is expected to fail safely in environments without
Twitch credentials. It should print redacted guidance for
`TWI_TWITCH_USERNAME`, `TWI_TWITCH_OAUTH_TOKEN`, `--mock`, `chat:read`, and
`chat:edit`, and it should not attempt networking when credentials are absent.

High-throughput chat stress coverage is deterministic and credential-free:

```sh
go test ./internal/reveal ./internal/app ./internal/render
go test ./internal/app -run TestLiveShellHighThroughputChatStressHarness
```

The named app stress test feeds a burst of normalized chat, reply, action,
notice, deleted, system, emote, emoji, badge, mention, and Unicode rows through
the live shell model without Twitch credentials, network clients, or wall-clock
sleeps. It asserts fallback rendering at narrow and
normal widths, the bounded reveal queue and overflow count, resize and scroll
behavior, composer input, and send completion state during the burst.

`internal/archtest` enforces the import boundaries.

In restricted environments where the default module cache is read-only, use writable caches under `/tmp` and `GOTOOLCHAIN=local` for local verification. `staticcheck` also needs a writable cache, for example `STATICCHECK_CACHE=/tmp/twi-staticcheck-cache`. Normal developer environments should keep `GOTOOLCHAIN=auto`.

## Dependency Rules

- Prefer the standard library or existing dependency set before adding a new dependency.
- Add dependencies with `go get <module>@latest`.
- Review selected versions and transitive impact.
- Keep `go.mod` and `go.sum` machine-managed through `go get`, `go mod tidy`, and `go mod edit`.
- Use Go 1.24+ `tool` directives for Go project tools instead of unmanaged global binaries; non-Go CI tools such as `zizmor` are exact-pinned by action commit SHA and tool version in `.github/workflows/` ([ADR 0006](adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md)).

Planned primary dependencies:

- Bubble Tea for the application loop.
- Bubbles for viewport, textarea, spinner, help, list, table, and related components.
- Lip Gloss for layout and styling.
- go-twitch-irc for the MVP Twitch IRC transport.
- Helix-compatible adapters for user identity metadata and Twitch emote/badge metadata (emote autocomplete only; avatars, badges, emotes, and emoji always render as text).

### Updating dependencies

Automated update PRs are configured in `.github/renovate.json5` for the
Mend-hosted Renovate app (once installed by the maintainer; the weekly
`go list -m -u all` step in `.github/workflows/dependency-review.yml` remains
in place alongside it):

- **Cooldown and security alerts:** routine updates wait
  `minimumReleaseAge: "3 days"` before opening a PR. `osvVulnerabilityAlerts`
  is enabled so security fixes — including Go standard-library advisories
  matched against the `go.mod` `toolchain` directive — bypass the cooldown and
  open immediately.
- **Go toolchain group (`Go toolchain`):** updates the `go.mod` `toolchain`
  directive, `ARG GO_VERSION` in `Dockerfile`, the enforced toolchain mentions
  in this document and [docker.md](docker.md), and the Snap Go minor track in
  `snap/snapcraft.yaml` (on minor releases) together in one PR so
  `scripts/check-toolchain.sh` stays green. The language-level `go` directive in
  `go.mod` and Debian base distro changes (`golang:*-trixie` /
  `debian:trixie-slim`) stay manual, and Docker `FROM` lines are never digest-pinned.
- **Charm stack group (`Charm stack`):** groups `charm.land/*` and
  `github.com/charmbracelet/*` (`bubbletea/v2`, `lipgloss/v2`, `x/ansi`,
  `colorprofile`, `ultraviolet`) into one PR.
- **Module tools and SQLite pins:** `postUpdateOptions: ["gomodTidy"]` tidies
  `go.mod` and `go.sum` after Go updates. The backing modules for `go.mod`
  `tool` directives (`golang.org/x/tools`, `golang.org/x/vuln`,
  `honnef.co/go/tools`) stay updatable, while `modernc.org/libc` and
  `modernc.org/memory` are disabled so they move only through
  `modernc.org/sqlite`.
- **GitHub Actions:** pinned to full 40-character commit SHAs with `# vX.Y.Z`
  release comments across all workflows, matching
  `scripts/verify-action-pins.py`. `.github/workflows/snap.yml` stays on
  `ubuntu-24.04` to match `snap/snapcraft.yaml`'s `base: core24`.
- **Reviewing Renovate PRs:** per
  [ADR 0006](adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md), a
  Renovate PR that passes the full CI gate (`lint`, `test`, `race`, `vuln`, and
  `package`) counts as the verification step. Check upstream release notes
  before merging, verify `perf-evidence` and golden/PTY behavior on
  `Charm stack` PRs ([UI v2 validation](ui-v2-validation.md)), and confirm the
  Snap Store Go channel carries the new release on `Go toolchain` PRs. Validate
  changes to `.github/renovate.json5` locally with a pinned Renovate image:
  `docker run --rm --entrypoint renovate-config-validator -v "$PWD:/repo:ro" -w /repo ghcr.io/renovatebot/renovate:45.43.9 --strict`.

#### Manual fallback

When updating a dependency by hand, bump each module by name, review its
release notes, and let Go rewrite `go.mod` and `go.sum`:

```sh
go list -m -u all
go get example.com/module@vX.Y.Z
go mod tidy
scripts/check-sqlite-libc.sh
go mod verify
go test ./...
go test -race ./internal/history/... ./internal/capture/...
go tool govulncheck ./...
```

- Never run `go get -u ./...`. It upgrades every dependency of the named
  packages to its latest release, including the two below that must not move
  on their own.
- `modernc.org/sqlite` supports only the `modernc.org/libc` version its own
  `go.mod` requires
  ([cznic/sqlite#177](https://gitlab.com/cznic/sqlite/-/issues/177)); twi also
  keeps `modernc.org/memory` at sqlite's pin, because libc requires that same
  version. A newer libc still compiles, so nothing else catches the mismatch.
  Update the driver only with `go get modernc.org/sqlite@vX.Y.Z`; libc and
  memory move only through it, so never `go get` them directly, and ignore the
  newer libc and memory versions `go list -m -u all` lists.
- `scripts/check-sqlite-libc.sh` compares the selected libc and memory with the
  selected sqlite's requirements in `go mod graph`. CI and the weekly
  dependency review run it, and it exits 1 naming each module that differs.
- Bump the Charm modules (`charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`,
  `github.com/charmbracelet/x/ansi`) together. Then run the golden and
  screenshot tests and `python3 scripts/test-tui-pty.py`, and compare
  `BenchmarkTUIWorkload` with `benchstat`. Regenerate goldens only when the
  output really changed, and review every diff
  ([UI v2 validation](ui-v2-validation.md)).
- Toolchain and module-tool bumps follow the checklist in
  [ADR 0006](adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md).
  `scripts/check-toolchain.sh` checks that the Dockerfile, these docs,
  [docker.md](docker.md) and the Snap Go track match the `go.mod` toolchain.

## Testing Strategy

Unit coverage should include:

- Config precedence.
- Secret redaction.
- Token validation outcomes through `internal/twitch/twitchtest.FakeTokenValidator` and fake HTTP tests for `internal/twitch/helix.OAuthTokenValidator`.
- Twitch message normalization.
- IRC emote position parsing.
- Emoji grapheme detection.
- Avatar, badge, emote, and cache behavior.
- Width-aware wrapping.
- Grapheme-safe message reveal.
- Animation degradation under high throughput.
- Key bindings.
- Resize and focus layout behavior.
- Send queue and rate-limit behavior.

Integration coverage should include:

- Fake Twitch chat client feeding messages into Bubble Tea.
- Fake send path with success, failure, context cancellation, replies, actions, and rate-limit-like responses.
- Reconnect state transitions.

Golden or snapshot coverage should include:

- Narrow and wide layouts.
- Normal messages, mentions, replies, `/me`, notices, deleted messages, badges, emote tokens, emoji glyphs, and partial reveal frames.

Golden tests compare through `internal/goldentest.Assert`, which reports the
first differing lines. `go test ./internal/<pkg> -update` rewrites one
package's goldens, and `TWI_UPDATE_GOLDENS=1 go test ./...` rewrites those of
every package that uses it (`internal/app`, `internal/render`, `internal/cli`,
`internal/doctor` and `internal/history/sqlite`). In `internal/app` either one
also rewrites the docs screenshots, as `TWI_WRITE_SCREENSHOTS=1` does.
Regenerate only for a deliberate change and review the diff. A diff in
`internal/history/sqlite/testdata/redaction_sql.golden` is never routine: the
frozen migrations and stored search triggers execute that SQL, so it must stay
byte-identical.

The CLI reference [cli.md](cli.md) and the man page `docs/man/twi.1` are
generated from every command's `--help`, so a flag or usage change also needs
`go test ./internal/cli -run 'TestHelpGolden|TestCLIReference' -update`.
`TestCLIReference` fails while either file is stale, and
`TestCLIReferenceCoversEveryCommand` fails for a top-level command, or a
subcommand its synopsis lists with its own `--help` (such as
`history status`), without a help pin in `internal/cli/commands_test.go`.
The man page's EXIT STATUS comes from the exit code table in
[automation.md](automation.md), and its ENVIRONMENT from the config settings.
Check it with `groff -man -ww -z docs/man/twi.1` and `man -l docs/man/twi.1`.
The release ships it beside the binaries.

Contract and boundary coverage:

- Automation JSON Lines are checked against `docs/schemas` through
  `internal/automation/schematest` (see
  [automation-validation.md](automation-validation.md#schema-validation)).
- `cmd/twi/testdata/script/*.txtar` are
  [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript)
  scripts that run the real `twi` binary offline under a private `$WORK`
  (exit codes, stdout and stderr, and receipts validated against the
  schemas); `go test ./cmd/twi` runs them.
- Fuzz targets cover the trust boundaries: IRC wire lines and EventSub
  payloads must normalize to display-safe events (`FuzzWireLineIsDisplaySafe`,
  `FuzzNormalizeIsDisplaySafe`), plus EventSub reconnect URLs,
  `textsafe.Display`, `secret.RedactDisplay`, credential-file parse errors,
  history cursors and config value quoting. `go test ./...` runs their seeds;
  fuzz one with `go test ./internal/twitch/irc -run '^$' -fuzz
  FuzzWireLineIsDisplaySafe -fuzztime 30s`, and commit a crasher it writes
  under `testdata/fuzz` together with its fix.
- `internal/archtest` holds size budgets and the `internal/app`
  test-coupling counts (direct `shellModel` and `channelState` access past
  `shellHarness`) to `internal/archtest/testdata/budgets.json`; entries only
  go down, through `go test ./internal/archtest -run TestBudgets -args
  -ratchet`.

Manual verification should include:

- `twi chat --mock`.
- `twi doctor`.
- A low-traffic Twitch channel.
- Sending a test message.
- Terminal resize while connected.
- Reduced/off animation modes.

Record manual evidence in [manual-validation.md](manual-validation.md). If
credentials, a real Twitch channel, or pointer input are unavailable, mark the
check skipped with the environment reason instead of implying it passed.

## Quality Gates

Before handoff, run the narrowest relevant checks and inspect the diff. For
feature work, prefer ending with `scripts/check.sh lint test` (see
[Tooling](#tooling)); add `race` for concurrency, networking, cache or
scheduler changes and `vuln` after dependency changes.

Also check:

- No secret leakage.
- No blocking I/O in `View`.
- No raw byte/rune slicing of user-visible Unicode content.
- Bounded animation queues.
- Async emote-autocomplete metadata lookups.
- Avatars, badges, emotes, and emoji stay text-only (no image rendering path reintroduced).
- Docs match actual CLI behavior.

## Agent Task Shape

Use one focused task at a time:

```text
Task:
Owner lane:
Goal:
Context:
Files likely touched:
Implementation notes:
Acceptance criteria:
Verification:
Risks:
Follow-ups:
```

Prefer vertical slices that end in runnable behavior. Keep docs updated when behavior changes, especially around auth, config, text-fallback rendering, and command availability.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.

## Measured rendering baseline (2026-10-12)

On Linux amd64, AMD Ryzen 7 5700X, `go test ./internal/app -run '^$'
-bench 'BenchmarkView|BenchmarkMaxScrollOffset' -benchtime=100x -benchmem`:
View at 100/1000/5000 messages measured 1.78/2.51/8.39 ms and
0.42/0.90/3.00 MB per operation. MaxScrollOffset measured
0.37/4.68/10.78 ms at the same sizes. These are one local workload baseline,
not universal performance promises. Existing rendering caches stay unchanged.
The [history workload baseline](history-benchmark.md) measures capture/replay.
