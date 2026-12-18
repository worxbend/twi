# Release packaging and verification

The release dry-run builds the four supported binary targets with the pinned
Go toolchain, `CGO_ENABLED=0`, trimmed source paths, and an explicit version.
It generates target-specific SBOMs and provenance, verifies checksums, and tests
native and Docker behavior without Twitch credentials. Packaging tests never
load `.env` or the user's saved credentials.

| Target | Binary |
| --- | --- |
| Linux amd64 | `twi_linux_amd64` |
| Linux arm64 | `twi_linux_arm64` |
| macOS amd64 | `twi_darwin_amd64` |
| macOS arm64 | `twi_darwin_arm64` |

```sh
scripts/release-dry-run.sh --out /tmp/twi-release --image twi:local
# Binary/SBOM/provenance checks without container validation:
scripts/release-dry-run.sh --out /tmp/twi-release --skip-docker
```

The default directory is ignored `dist/release`. A `--targets` space-separated
list can narrow the matrix. `scripts/check-toolchain.sh` requires the active Go
version and Docker default to match `go.mod`, and the Snap Go track to match that
version's major/minor family. Snap builds additionally reject a mismatched patch
version. This keeps toolchain drift visible when a Snap channel changes.

## SBOMs, provenance, and checksums

Every binary has a `.sbom.cdx.json` CycloneDX 1.6 document generated from its
embedded Go build information. It includes the exact linked module identities,
Go authenticated module hashes, the Go standard library version, and target.
The application's MIT license comes from this repository's license; the generator
does not infer dependency licenses. Go `h1` hashes identify authenticated module
content and are not archive download checksums.

Each `.provenance.json` is an in-toto Statement v1 with a SLSA provenance v1
predicate. Its subjects bind the binary and SBOM by SHA-256. It records version,
target, Go version, `CGO_ENABLED=0`, source revision, dirty-source status, and a
source tree digest over explicit build inputs. Local statements are unsigned
and carry no independently attested SLSA-level guarantee. They omit environment
dumps, credentials, `.env`, local configuration, and recorded chat.

Sibling `.sha256` files and aggregate `SHA256SUMS` cover binaries, metadata,
the release installer and the `twi.1` man page, which is copied from
`docs/man/twi.1` (generated from the command help; see
[the CLI reference](cli.md)). Verify the complete set before installing:

```sh
cd /tmp/twi-release
sha256sum -c SHA256SUMS
install -m 0755 twi_linux_amd64 "$HOME/.local/bin/twi"
```

On macOS use `shasum -a 256 -c SHA256SUMS`. The tag release workflow uploads all
four binaries, their metadata/checksums, the aggregate manifest, `install.sh`,
`twi.1` and their checksums. The installer picks the Linux or macOS binary for
the host, amd64 or arm64, and verifies its sibling checksum. It then installs
`twi.1`, checksum-verified the same way, into `share/man/man1` beside the
install directory (`~/.local/share/man/man1` by default), where `man twi`
finds it once the install directory is on `PATH`. A release without the man
page, a failed man page checksum or a man directory it cannot write only
prints a warning. The Snap and the Docker image do not ship the man page.
These checks establish integrity relative to the downloaded manifest;
repository release access remains the trust boundary.

## Build provenance attestations

The tag release workflow signs a SLSA build provenance attestation before it
uploads anything. Its subjects are every uploaded asset: the four binaries with
their SBOM, provenance and `.sha256` files, `SHA256SUMS`, `install.sh`,
`twi.1` and their `.sha256` files. GitHub's `actions/attest` signs it with a short-lived
Sigstore certificate bound to `.github/workflows/release.yml` at the release
tag. If attestation fails, the release gets no assets. Only the `publish` job
holds `id-token: write` and `attestations: write`; the build job stays read-only.

Unlike `SHA256SUMS`, an attestation proves the file came from this repository's
release workflow, not just that it matches a manifest from the same release.
Verify a downloaded asset with a current GitHub CLI:

```sh
gh attestation verify twi_linux_amd64 \
  --repo worxbend/twi \
  --signer-workflow worxbend/twi/.github/workflows/release.yml \
  --source-ref refs/tags/vX.Y.Z \
  --deny-self-hosted-runners
```

Replace `vX.Y.Z` with the release tag. A zero exit status means GitHub holds a
valid provenance attestation for that exact file digest, signed by the release
workflow at that tag on a GitHub-hosted runner. The same command works for any
other release asset, for example `SHA256SUMS`. Releases published before
attestations were added have none, and verification fails for them.

The local `.provenance.json` files described above are still unsigned. The
signed attestation is the one to trust.

The installer checks the attestation too when asked to. With
`TWI_INSTALL_VERIFY=attestation` it runs `gh attestation verify` on the
downloaded binary, with `--repo worxbend/twi` and the release workflow as
signer, after the checksum and before installing anything. It needs an
authenticated GitHub CLI (`gh auth login`) and stops when `gh` is missing or
the check fails, which it does for releases without attestations. The check,
macOS installs and the man page need the `install.sh` of the first release
after v0.19.0: v0.19.0's script, which `releases/latest` serves until then,
installs on Linux only and ignores `TWI_INSTALL_VERIFY`, so it installs
without any provenance check.

```sh
curl --proto '=https' --tlsv1.2 -sSf \
  https://github.com/worxbend/twi/releases/latest/download/install.sh |
  TWI_INSTALL_VERIFY=attestation sh
```

Specification references: [CycloneDX 1.6 JSON schema](https://github.com/CycloneDX/specification/blob/master/schema/bom-1.6.schema.json),
[SLSA provenance v1](https://slsa.dev/spec/v1.0/provenance), and
[Go build information](https://pkg.go.dev/runtime/debug#BuildInfo).

## Immutable workflow actions

Every external workflow action is pinned to a full commit SHA followed by the
release tag it came from, as in
`actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1`. The
workflow files are the only record; there is no separate manifest. The `lint`
check rejects a floating ref such as `@v7`, a pin without its `# vX.Y.Z`
comment, and an action pinned to different tags or commits in different
workflows, so an update has to change every workflow that uses the action.
`--online` also resolves each tag upstream (an annotated tag to the commit it
points at) and fails when it is not the pinned commit. It runs on pull
requests that change `.github/workflows` and in the weekly dependency review.

```sh
python3 scripts/verify-action-pins.py
# Verify each upstream tag still points to the pinned commit:
python3 scripts/verify-action-pins.py --online
```

To update an action, take the new release's tag and commit from upstream
(`git ls-remote https://github.com/OWNER/REPO.git refs/tags/vX.Y.Z 'refs/tags/vX.Y.Z^{}'`;
the `^{}` line, when there is one, is the commit an annotated tag points at),
read its release notes, replace both in every workflow, and run both commands. The pins
were last checked against each upstream repository on 2026-12-18. Pinning
follows [GitHub's secure action-use guidance](https://docs.github.com/en/actions/reference/security/secure-use#using-third-party-actions).
GitHub's workflow dependency lockfile (`.github/workflows/actions.lock`, written
by the `gh actions-lock` extension) is not used yet; revisit it when its
lockfile schema reaches v1.

## Container recording

The image runs as UID/GID 10001 and exposes separate config, cache, and state
locations. The explicit Compose recorder service persists all three, uses an
init process, a read-only root filesystem, and a 15-second signal grace period.
Only that explicit live service reads the optional local credential environment
file; offline packaging scripts use isolated fixtures.

```sh
docker build -t twi:local .
docker run --rm --network none twi:local --help
docker compose run --rm recorder
```

Set `TWITCH_CHANNEL` and the documented Twitch credentials when starting a live
recorder. It remains a foreground process. State belongs in the mounted `/state`
volume. Never put credentials into image layers or bake configuration into the
build context.

The release dry-run includes:

- Native and network-disabled image help, doctor, and mock chat checks. The
  image must set no `TWI_` or `TWITCH_` environment variable, so those
  containers run without Twitch credentials.
- `scripts/container-recorder-smoke.sh`: the real `runRecord` command with an
  injected per-invocation scripted reader, nonroot SIGTERM/SIGINT cancellation,
  committed observed history, clean shutdown, private 0600/0700 state, and
  rejection of an unwritable history location. It makes no Twitch requests.
- `scripts/history-disk-full-smoke.sh`: real `ENOSPC` in a fresh 8 MiB container
  tmpfs, preserving committed history while stopping recording. The host disk
  is never filled.

## Snap build and smoke

The core24 classic snap uses the Go plugin, pinned-toolchain validation, version
injection, and static compilation. The build takes Go from the 1.27/stable
snap channel, which must carry the exact toolchain pinned in `go.mod`;
`override-build` fails when the two differ. If stable lags a newly pinned
toolchain, use 1.27/candidate until stable carries it. If stable moves past the
pin, bump the `go.mod` toolchain (and the Dockerfile `GO_VERSION`) to match.

```sh
# Standard Snapcraft/LXD build, using a sanitized source copy:
scripts/snap-build-smoke.sh --out /tmp/twi-snap
# Isolated Ubuntu 24.04 Docker fallback without installing LXD/snapd on the host:
scripts/snap-build-smoke.sh --docker --out /tmp/twi-snap
# Repeat package payload smoke without rebuilding:
scripts/snap-smoke.sh /tmp/twi-snap/twi_amd64.snap
```

The Docker fallback uses a pinned Canonical Snapcraft image and mounts the
project's exact Go toolchain read-only instead of installing Go as a build snap.
It modifies only that toolchain-provisioning detail in a temporary recipe copy.
The build inputs are copied from an allowlist; `.env`, credentials, recordings,
and local run reports are excluded. This fallback requires Docker, Python/PyYAML,
Go, and `unsquashfs`. It builds the native amd64 Snap package.

Payload checks validate metadata, version, static build information, help,
doctor, dry-run production, and mock TUI operation with isolated config/state.

`.github/workflows/snap.yml` runs on the 3rd of every month and by hand. On an
`ubuntu-24.04` runner, which matches the core24 base, it installs the snapcraft
snap and runs `snapcraft pack --destructive-mode --platform amd64`, then runs
the payload checks, installs the package with snapd, checks the installed
launcher, removes it and uploads the snap as a workflow artifact. A monthly
run only builds. A manual run asks for a `publish` channel: `none` (the
default) only builds; `edge` or `stable` also runs
`snapcraft upload --release=<channel>`. `stable` is refused unless the run
uses a release tag. Store name registration, the `SNAPCRAFT_STORE_CREDENTIALS`
secret described in the workflow, and classic-confinement review remain
separate release-administration requirements; until they are done, publishing
fails and `none` is the only useful choice.

To check the installed launcher in a throwaway Ubuntu 24.04 KVM guest instead
of on the host, run `scripts/operations/snap-launcher-vm-smoke.sh PATH.snap`
with the built package. The 2026-10-12 Snap evidence is recorded in
[hosted validation](hosted-validation.md#local-release-and-snap-evidence-2026-10-12).

## Supported versions and security patches

The latest release and `main` are supported ([SECURITY.md](../SECURITY.md)).
Fixes land on `main` first. When a vulnerability is reachable in the latest
release, whether in twi's code, a module it links or the Go standard library
it was built with, that release gets a patch release instead of waiting for
the next minor one: branch from its tag, apply only the fix (for a standard
library issue, the toolchain bump that `scripts/check-toolchain.sh` checks),
add its `CHANGELOG.md` section, run CI on that branch and tag the next patch
version (`vX.Y.Z` becomes `vX.Y.(Z+1)`) as
[below](#publishing-a-tagged-release). The weekly
`published-binary` job of `.github/workflows/dependency-review.yml` runs
`govulncheck -mode=binary` on the latest release's `twi_linux_amd64` and fails
while such a vulnerability is unpatched.

## Tagged release notes

The tag release workflow publishes the matching version section from `CHANGELOG.md`
as the GitHub release body, using `scripts/release-notes.py`. Prepare a dated
changelog section and its comparison link before creating the annotated `vX.Y.Z`
tag. The tagged build explicitly embeds that version, independently of shallow
checkout history. A missing or empty changelog section fails publication rather
than creating generic notes; a prerelease tag without a section of its own
(`v0.20.0-rc.1`) uses the `[Unreleased]` section instead. Manual workflow
dispatch still builds validation artifacts without creating a GitHub release.

## Publishing a tagged release

Pushing a `v*` tag runs `.github/workflows/release.yml`. Runs for the same tag
never overlap, and a started run is never cancelled. After the build job, the
`publish` job:

1. Requires a successful `ci.yml` run for the tagged commit. Pushing a tag does
   not run CI, so tag a commit whose push to `main` passed; for a commit that is
   not on `main`, run CI on its branch by hand first. A run that is still
   queued or in progress, as when `main` and the tag are pushed together, is
   waited for, up to 30 minutes. Without a passing run, or when CI is still
   running after that, the job stops before it creates anything; re-run it once
   CI has passed.
2. Signs the build provenance attestation.
3. Refuses to continue if a release or draft for the tag already exists.
4. Creates a draft release with `--verify-tag`, so the tag must already exist
   on GitHub, and marks it a prerelease when the tag contains a hyphen.
5. Uploads every asset, then publishes the draft.

Until the last step, installers and `releases/latest` do not see the release.
A prerelease is never marked Latest, so `install.sh` without `--version` keeps
installing the newest full release. If a run fails after creating the draft,
delete that draft (`gh release delete vX.Y.Z`, without `--cleanup-tag`) and
re-run the workflow. Do not create the release in the web UI; push the tag.

### Rehearse with a release candidate

Before a release, and before turning on immutable releases (a repository
setting that stops a published release's assets and tag from changing),
rehearse the whole path with a release candidate tag:

```sh
git tag -a v0.20.0-rc.1 -m "twi v0.20.0-rc.1"
git push origin v0.20.0-rc.1
# After the workflow has finished:
gh release view v0.20.0-rc.1 --json isDraft,isPrerelease   # false, true
gh release view --json tagName   # Latest is still the previous full release
gh release download v0.20.0-rc.1 --pattern twi_linux_amd64 --pattern install.sh --dir /tmp/twi-rc
gh attestation verify /tmp/twi-rc/twi_linux_amd64 --repo worxbend/twi \
  --signer-workflow worxbend/twi/.github/workflows/release.yml \
  --source-ref refs/tags/v0.20.0-rc.1
# SHELL=sh: print the PATH hint instead of editing a shell startup file.
SHELL=sh TWI_INSTALL_VERIFY=attestation \
  sh /tmp/twi-rc/install.sh --version v0.20.0-rc.1 --dir /tmp/twi-rc/bin
```

The candidate should be a published prerelease, not a draft and not Latest,
with every asset attested. Keep it, or delete it with
`gh release delete v0.20.0-rc.1 --cleanup-tag` while immutable releases are
still off.

## Reproduce a release

Release binaries are reproducible: the same tag, toolchain and flags give the
same bytes. To check a published binary, build it from a clean checkout of its
tag with the toolchain that tag's `go.mod` pins, and compare the SHA-256:

```sh
git clone --depth 1 --branch vX.Y.Z https://github.com/worxbend/twi.git twi-src
cd twi-src
export GOTOOLCHAIN="$(awk '$1 == "toolchain" { print $2 }' go.mod)"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags '-s -w -X github.com/worxbend/twi/internal/cli.buildVersion=vX.Y.Z' \
  -o ../twi_linux_amd64 ./cmd/twi
cd ..
gh release download vX.Y.Z --repo worxbend/twi --pattern twi_linux_amd64 --dir published
sha256sum twi_linux_amd64 published/twi_linux_amd64
```

Write the binary outside the checkout and leave the checkout untouched: the
build records the commit and whether the tree had changes, untracked files
included. Leave `GOFLAGS`, `GOAMD64` and `GOEXPERIMENT` unset. Use another
`GOOS`/`GOARCH` pair for the other binaries. On 2026-12-18 these steps rebuilt
v0.19.0's `twi_linux_amd64` with go1.27.2 to its published SHA-256,
`5383ef9cf3b8f1b71fb93943c79a832ac5e28b7521f6abf468a7bcae06dcaf63`. The
`reproducible-release` job of `.github/workflows/dependency-review.yml` repeats
this for the latest release's `twi_linux_amd64` on the 1st of every month.
