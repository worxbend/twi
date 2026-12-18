# Hosted validation snapshot

The source checkout stays on its existing branch with its uncommitted changes.
Hosted testing uses a separate clone, a task-only snapshot commit, and an isolated
`codex/plan-validation-*` branch. This includes the already requested dependency
refresh and the completed automation/UI/history changes. It creates no tag,
release, pull request, comment, or Snap publication.

Prepare only after all implementors confirm that source is stable:

```sh
python3 scripts/operations/snapshot-hosted-validation.py --directory /tmp/twi-hosted-snapshot/repo
# Add --push only when explicitly running the hosted validation task.
python3 scripts/operations/snapshot-hosted-validation.py --directory /tmp/twi-hosted-snapshot-final/repo --push
```

The snapshot helper starts from the current repository revision and overlays an
explicit source/docs/scripts/examples/workflow allowlist. It includes tracked
changes and approved untracked implementation files, preserves deletions, rejects
symlinks, and excludes `.env`, credentials, recorded SQLite state, screenshots,
logs, binaries, and local agent state. It checks that the source branch, revision,
and worktree status were not changed by the snapshot operation. When private known-secret inputs are present, preflight scans approved source
files against access/refresh tokens and client secrets; it prints no values or
file contents. Public client IDs are excluded. The clone's
origin must match this project's GitHub repository before a branch push.

Pushing the branch starts no CI run: CI runs on pull requests, on pushes to
`main` and on manual dispatch. Dispatch it on the validation branch:

```sh
gh workflow run ci.yml --repo worxbend/twi --ref codex/plan-validation-YYYYMMDD-HHMMSS
```

That run has the same `lint`, `test`, `race`, `vuln` and `package` jobs as
normal CI: hosted tests, race/static/vulnerability gates, four-target builds,
SBOM/provenance/checksum generation, Docker recorder/disk-full checks,
supervisor parsers, and the PTY matrix. Record the exact snapshot SHA and run
URLs in the evidence so results refer to a concrete source tree.

The existing manual Snap workflow can separately build, install, exercise and
remove its package on a hosted runner:

```sh
gh workflow run snap.yml --repo worxbend/twi --ref codex/plan-validation-YYYYMMDD-HHMMSS
gh run list --repo worxbend/twi --branch codex/plan-validation-YYYYMMDD-HHMMSS
gh run watch RUN_ID --repo worxbend/twi --exit-status
```

It publishes only when dispatched with `-f publish=edge` or `-f publish=stable`;
the default, `publish=none`, only builds. Do not dispatch a tag or create a
release for testing.
Credentials used to authenticate the GitHub operation stay in the host's existing
credential manager; they are never added to the snapshot.

## Final hosted evidence, 2026-10-12

Validation branch `codex/plan-validation-20261012-114056`, exact source commit
`490c9a3d9ce03a76cc83c4fe9c0562ea2bd3b5f1`:

- [CI](https://github.com/worxbend/twi/actions/runs/38244841851): passed formatting/tidy, vet, tests/race, vulnerability/static analysis, CLI/PTY, four-target artifact metadata, Docker recorder signals/permissions, real ENOSPC, and supervisor parsers.
- [Release preparation](https://github.com/worxbend/twi/actions/runs/38244874857): passed four-target build, SBOM/provenance/checksums and artifact upload. The GitHub publication step was skipped.
- [Snap](https://github.com/worxbend/twi/actions/runs/38244871454): passed real package build, payload validation, installed launcher smoke and artifact upload. Edge/stable publishing steps were skipped.

The downloaded release artifacts' provenance records this exact revision;
subject hashes match the downloaded binaries and SBOMs. The first validation snapshot failed only because the new
profiling import required marking `colorprofile` direct in `go.mod`. The declaration
was corrected without a version change; final hosted tidy and all subsequent gates
passed. Earlier-SHA manual runs were cancelled and do not establish final evidence.

The source checkout remains on `main` at `b924905`, with the requested changes
kept in its existing working tree. Snapshot commits and the validation push were
made in an isolated clone. No tag, release, Snap publication, PR or comment was
created. The initial source snapshot and follow-up update passed known-secret
scans and preserved source HEAD/branch/worktree state.

## Local release and Snap evidence, 2026-10-12

Moved from [release packaging](release.md); the local output directories it
named are gone.

On 2026-10-12 an actual Docker Snapcraft build and packaged payload smoke passed.
The host sudo/LXD route required interactive authentication. Installed-launcher
validation then passed in an isolated Ubuntu 24.04 KVM guest: the actual package
was installed with snapd, its launcher passed help/version/doctor/dry-run produce/
record help/mock checks, and the package was removed. The official Ubuntu cloud
image SHA-256 was verified. Only the Snap artifact entered the guest; no host
credentials, `.env`, or source checkout was copied. The guest check was
`scripts/operations/snap-launcher-vm-smoke.sh` on the built package; no host
Snap was installed.

Final review builds wrote a local release directory, with its aggregate
`SHA256SUMS`, and the image `twi:final-reviewed`. The final Snap build used the
same reviewed source, including notification-body moderation redaction and
terminal state/readiness fixes.

Final post-tidy local artifacts were rebuilt from the implemented schema7,
app-token/IRC-action, device-login and offline-upgrade source. All local gates
and the isolated installed launcher passed again. Hosted CI, release preparation,
and Snap build/install smoke also passed at `490c9a3d9ce03a76cc83c4fe9c0562ea2bd3b5f1`;
[the final hosted evidence](#final-hosted-evidence-2026-10-12) has the run links
and skipped publication steps.
