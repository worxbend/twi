# 0006: Pin Latest Stable Go Toolchain And Module Tools

## Status

Accepted for MVP.

## Context

`PLAN.md` requires current official Go tooling, Go modules, and pinned module tools. The current stable Go release was verified from `https://go.dev/dl/` as `go1.26.4` on 2026-07-01. The local toolchain reported by the task context is `go1.26.0`.

The project should use stable Go language and module semantics while allowing developers with older local patch releases to use the suggested toolchain automatically.

## Decision

Use Go modules only and set the project baseline to Go 1.26 language semantics with the latest verified stable patch toolchain.

When `go.mod` is created or updated, use:

```go
go 1.26

toolchain go1.26.4
```

Keep `GOTOOLCHAIN=auto` compatible so a developer on `go1.26.0` can automatically use the suggested `go1.26.4` toolchain.

Manage project tools through Go module `tool` directives instead of unmanaged global binaries. Add tools with `go get -tool`, starting with:

- `golang.org/x/vuln/cmd/govulncheck`
- `honnef.co/go/tools/cmd/staticcheck` if it works cleanly with the selected Go release

Use `go tool <name>` for pinned tools declared in `go.mod`.

Before adding dependencies, check whether the standard library or existing dependency set already solves the problem. When a dependency is needed, add it with `go get <module>@latest`, review the selected version and transitive impact, then keep `go.mod` and `go.sum` machine-managed through Go commands.

If implementation starts after a newer stable Go release is verified, update the toolchain decision deliberately and record the verification date.

## Consequences

- The module has a clear, reproducible toolchain baseline.
- Developers with older local patch releases can still work when automatic toolchain download is allowed.
- Tools such as `govulncheck` and `staticcheck` are reproducible project inputs rather than implicit machine state.
- CI and local development should use the same module and tool directives.
- Toolchain updates require an explicit verification step instead of ad hoc edits.

## Verification

### 2026-10-11 update

The official [Go release feed](https://go.dev/dl/?mode=json) was checked again.
The baseline is now `go 1.27.0` with `toolchain go1.27.2`. Docker and the Snap
Go channel are aligned with this release. Module tools were refreshed to
`golang.org/x/vuln v1.9.0` and `honnef.co/go/tools v0.8.1`; both run successfully
with the new toolchain. The original dated decision above is retained as history.

### 2026-11-28 update

`go tool govulncheck ./...` reported two reachable standard-library
vulnerabilities in `go1.27.2`: GO-2026-6859 (`net/http`, fixed in go1.27.4)
and GO-2026-6809 (`crypto/x509`, fixed in go1.27.3). The
[Go release feed](https://go.dev/dl/?mode=json) lists `go1.27.4` as the latest
stable release. The baseline is now `go 1.27.0` with `toolchain go1.27.4`.
The `golang:1.27.4-bookworm` image exists on Docker Hub, and the Snap Store's
`go` 1.27/stable channel carries 1.27.4 on amd64 and arm64, so the snap moved
back from 1.27/candidate to 1.27/stable. Module tools are unchanged. The
2026-10-11 update above is retained as history.

### 2026-12-18 update

`go tool govulncheck ./...` reported four reachable standard-library
vulnerabilities in `go1.27.4`: GO-2026-7052 (HTTP/2 trailer forwarding in
`net/http/httputil.ReverseProxy`), GO-2026-7051 (IDNA processing in
`net/http`), GO-2026-7049 (HTTP/2 pooling through an HTTPS proxy in
`net/http`) and GO-2026-7038 (decoding in `encoding/json`). It also listed
GO-2026-7039 (`mime/multipart`) and GO-2026-7037 (media-type parsing in
`net/http` and `mime/multipart`) in imported packages whose vulnerable symbols
twi does not call. `go1.27.5` fixes all six, and the
[Go release feed](https://go.dev/dl/?mode=json) lists it as the latest stable
release. The baseline is now `go 1.27.0` with `toolchain go1.27.5`.

The Docker build and runtime bases moved from Debian 12 bookworm to Debian 13
trixie, the current Debian stable release: `golang:1.27.5-trixie` builds and
`debian:trixie-slim` runs. Both images exist on Docker Hub. The runtime stays a
slim Debian image rather than a distroless one, because the Dockerfile creates
the non-root `twi` user with `groupadd` and `useradd`, and
`scripts/container-recorder-smoke.sh` reads its UID with `id`.

The Snap Store's `go` 1.27/stable channel has carried 1.27.5 on amd64 and arm64
since 2026-12-14. The snap build takes Go from that channel, and
`override-build` requires it to match the `go.mod` toolchain exactly, so the
stable channel can move past the pin and break the snap build. When it does,
bump the pin to the channel's release rather than relaxing the check.

Module tools were refreshed to `golang.org/x/vuln v1.11.0`,
`honnef.co/go/tools v0.8.2` (staticcheck 2026.2.2) and
`golang.org/x/tools v0.54.0` (deadcode). Through the shared module graph this
also raised `golang.org/x/sys` to v0.51.0 and `golang.org/x/sync` to v0.25.0.
The decision itself is unchanged; the 2026-11-28 update above is retained as
history.

### 2026-12-19 update: exact-pinned non-Go CI tools

Go module `tool` directives in `go.mod` cover Go tools (`govulncheck`,
`staticcheck`, `deadcode`), but CI checks that are not Go modules — starting
with `zizmor` for GitHub Actions workflow auditing — cannot be declared in
`go.mod`. Such non-Go CI tools are pinned in `.github/workflows/` by pinning
both:

- the invoking GitHub Action to a full 40-character commit SHA with its
  `# vX.Y.Z` release tag comment (verified by `scripts/verify-action-pins.py`,
  for example
  `zizmorcore/zizmor-action@1b4550e929643b8b26a62303c6bd64814271a4f1 # v0.9.2`),
  and
- the tool version itself to an exact release (`version: 1.33.1`, backed by
  the action's hash-verified wheel lockfile) rather than a floating alias such
  as `latest`.

Local runs use the same exact version (for example,
`uvx zizmor==1.33.1 --persona auditor --strict-collection .`). Updates follow
the same deliberate review as action and toolchain bumps.

### 2026-12-19 update: Renovate pull requests as the verification step

Automated dependency and toolchain updates are configured in
`.github/renovate.json5` for the Mend-hosted Renovate app (installed separately
by the maintainer). A Renovate pull request that passes the full CI gate
(`lint`, including `scripts/check-toolchain.sh`, `scripts/check-sqlite-libc.sh`,
`scripts/verify-action-pins.py --online`, and `zizmor`, plus `test`, `race`,
`vuln`, and `package`) counts as the explicit verification step required by this
ADR for dependency, module-tool, GitHub Action, and Go toolchain bumps; a
separate manual verification entry in this ADR is not required for routine
bumps that land through Renovate.

To keep automated pull requests aligned with the repository invariants:

- The Go `toolchain` directive in `go.mod`, `ARG GO_VERSION` in `Dockerfile`,
  the enforced toolchain mentions in `docs/development.md` and `docs/docker.md`,
  and the Snap Go minor track in `snap/snapcraft.yaml` are grouped into one
  `Go toolchain` PR so `scripts/check-toolchain.sh` stays green. The
  language-level `go` directive in `go.mod` and Debian base distro transitions
  (`golang:*-trixie` / `debian:trixie-slim`) stay manual deliberate updates.
- `osvVulnerabilityAlerts` is enabled so OSV advisories — including Go standard
  library advisories matched against `toolchain` — open immediately without
  waiting for the 3-day `minimumReleaseAge` cooldown.
- `modernc.org/libc` and `modernc.org/memory` are disabled so they move only
  through `modernc.org/sqlite` updates (tidied via `gomodTidy` and verified by
  `scripts/check-sqlite-libc.sh`).
- Go `tool` directive backing modules (`golang.org/x/tools`, `golang.org/x/vuln`,
  `honnef.co/go/tools`) stay enabled and updatable.
- The Charm TUI stack (`charm.land/*`, `github.com/charmbracelet/*`) is grouped
  into one PR.
- GitHub Actions stay pinned to full 40-character commit SHAs with `# vX.Y.Z`
  release comments across all workflows (`scripts/verify-action-pins.py`).

### Manual verification checklist

- Run `go version` before implementation work that depends on the toolchain.
- Run `go mod tidy` after dependency or tool changes.
- Run `scripts/check.sh all`. Its stages are the CI jobs: `lint` (formatting,
  `go mod tidy` and `go fix` diffs, vet, staticcheck and deadcode), `test`,
  `race`, `vuln` (govulncheck) and `package`.
- Run `go list -m -u all` during dependency review.
- Update `modernc.org/sqlite` only with `go get modernc.org/sqlite@vX.Y.Z`.
  It supports only the `modernc.org/libc` version its own `go.mod` requires
  (cznic/sqlite#177); twi also keeps `modernc.org/memory` at sqlite's pin,
  because libc requires that same version. Those two move only through sqlite:
  never `go get` them directly and never run `go get -u ./...`.
  `scripts/check-sqlite-libc.sh` must pass.
