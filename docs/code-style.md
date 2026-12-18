# Code Style

This guide describes the local engineering style for `twi`. It is intentionally specific to this repository: Go first, small packages, explicit errors, strong redaction, deterministic tests, and terminal UI code that never blocks rendering.

## Go Baseline

- Use the Go version and `toolchain` directive already pinned in [../go.mod](../go.mod).
- Use Go modules only.
- Prefer the standard library and existing dependencies before adding anything new.
- Keep `go.mod` and `go.sum` machine-managed through `go get`, `go mod tidy`, and `go mod edit`.
- Run govulncheck, staticcheck and deadcode with `go tool`, from the module `tool` directives; `scripts/check.sh` runs them as CI does.

## Package Boundaries

Package ownership, layers, and allowed import edges are decided in
[ADR 0011](adr/0011-bounded-contexts-and-layering.md) and listed per package in
[architecture.md](architecture.md#packages). The import and size rules are
enforced by tests in `internal/archtest` (T-002, T-003), run by `go test ./...`. A change that
needs an edge ADR 0011 denies amends the ADR in the same change.

`internal/app` is presentation only: Bubble Tea model, update loop, view
composition, per-channel UI state. Chat sources live in `internal/livechat`
(the `Source` and `Sender` ports, the live and history sources, and the
`Recorder` hand-off); `app` consumes them through `livechat.Source` and its
own narrow capability interfaces. Do not add transport, storage or recording
code to `app`.

Test fakes do not ship in production files. Put them in `_test.go` files or a
`*test` support package (`internal/auth/authtest`,
`internal/storage/storagetest`, `internal/twitch/twitchtest`,
`internal/livechat/livechattest`). `internal/archtest`
fails when production code imports a `*test` package. The `--mock` chat source
(`internal/app/mock_source.go`) is a product feature, not a test double, and
stays in production.

## Error Handling

Return explicit errors with enough context for operators to act, but never include token values, refresh tokens, client secrets, callback codes, OAuth state, authorization URLs, bearer headers, credential file contents, or raw private config values.

Use `errors.Is`/`errors.As` for sentinel behavior such as unsupported credential persistence. Wrap errors at package boundaries when the caller needs action-oriented context. Keep transient network failures distinct from definitive invalid-token states.

## Context And Cancellation

Every network, cache, asset, login, and transport operation should accept `context.Context` or be called from a function that already owns cancellation. Reconnect must close/cancel the old transport before replacing it. Asset downloads and image preparation should stop promptly when the UI no longer needs the work.

## Terminal UI Rules

Bubble Tea `Update` can schedule commands, mutate model state, and consume typed messages. Bubble Tea `View` must stay pure: no network calls, no filesystem writes, no blocking reads, and no sleeps. If a view needs data, schedule work through a command and render a stable fallback until the result arrives.

Keep narrow layouts usable. Sidebar, help, status, composer, inspect panel, and chat rows must degrade predictably when terminal width or height is small.

## Rendering Rules

Normalize Twitch events before rendering. Render fragments, not raw IRC strings. Use width-aware APIs for terminal layout. Do not slice user-visible strings by byte or rune when grapheme clusters, emoji, combining marks, ANSI styles, or image placeholders can be involved.

Text avatars, badge labels, emote tokens, and Unicode glyphs must preserve measured cell width.

## Secret And Debug Rules

Debug logging is opt-in. Debug records must use curated fields and redaction helpers. Do not log raw `ConnectionState`, `ChatMessage`, transport events, raw tag maps, source URLs, HTTP headers, OAuth callback queries, or unfiltered errors from auth/storage/network code.

Tests should use fake secret markers that are obvious and easy to scan for. Do not place real credentials in fixtures.

## Comment Style

Write comments where they preserve design intent, security constraints, package boundaries, or non-obvious invariants. Avoid comments that narrate simple assignments or repeat function names.

Package comments should explain the package responsibility and its boundary. Exported identifiers need comments when the name alone does not explain safe use, redaction behavior, concurrency expectations, or platform limitations.

## Test Style

Prefer focused table tests and deterministic fakes. Do not use wall-clock sleeps when a fake clock or explicit message can drive the behavior. For high-throughput chat and animation, assert queue bounds, overflow behavior, stable layout, and input responsiveness.

Every goroutine has one owner whose Close waits for it. When the owner is a context, cancel is that Close and the caller waits until the goroutine returns. Prove it in `testing/synctest`: a goroutine still blocked after Close deadlocks the bubble.

Use real files only when filesystem permissions, symlink rejection, cache paths, or atomic replacement behavior are under test. Keep test temp directories isolated and credential-free.

## Documentation Style

Docs should distinguish ready, partial, planned, manual, credentialed, and out-of-scope behavior. Link related docs with relative `.md` paths. Avoid support claims that require evidence unless [manual-validation.md](manual-validation.md) records that evidence.
