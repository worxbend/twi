# ADR 0013: one private-file policy

Status: accepted 2026-11-29. The ancestor rule stays open until T-075.

Task ids (`T-nnn`) and finding ids (`SEC-nnn`, `ARCH-nnn`, `DATA-nnn`) refer
to the restructuring plan from the 2026-11-28 architecture review
(`docs/review/00-master-plan.md`). This ADR records the decision that T-074
implements (SEC-007, ARCH-022, part of DATA-023). T-075 finishes it.

## Context

twi keeps three kinds of private files: saved credentials (`storage`), the
local chat history (`history`), and lock and permit files (`sendquota`,
used by `runtimeauth` for token refresh). The rule is the same for all of
them: the data belongs to the current user, nobody else may read it, and a
symlink must never redirect a read or a write. That rule was written four
times, and the copies drifted:

| Rule | storage | history | sendquota |
| --- | --- | --- | --- |
| File mode | 0600 or stricter | no group or other bit | no group or other bit |
| Directory mode | 0700 or stricter | no group or other bit | no group or other bit |
| Setuid, setgid, sticky | rejected | not checked | not checked |
| Owner | not checked | effective user | effective user |
| Symlinked leaf | rejected | rejected | rejected |
| Symlinked ancestor | allowed | rejected | rejected |
| `owned` on non-unix | n/a | false | true |

`owned` existed twice. Three atomic writers existed (storage, history
checkpoints, config). A hardening fix landed in one copy and missed the
others.

## Decision

### One package

`internal/privatefs` (kernel layer, ADR 0011: stdlib plus `golang.org/x/sys`,
no internal imports) owns every private-file check:

- `Policy` with `MaxFileMode`, `MaxDirMode`, `RejectSpecialBits`,
  `RequireOwner`, `CheckAncestors`, a `Label` for messages and an `Err`
  sentinel. Its methods are `CheckFile`, `CheckFileInfo`, `CheckFileType`,
  `CheckFileMode`, `CheckDir`, `CheckDirInfo`, `CheckDirMode`,
  `CheckAncestry`, `EnsureDir`, `CheckReplaceTarget`, `WriteAtomic`,
  `ReadFileNoFollow` and `ReadOpenFile`. A caller that keeps its own
  messages composes the single-rule methods (T-075: history, sendquota).
- Free functions: `OpenNoFollow`, `Owned`, `GroupOrOtherReadable`,
  `SyncDir`, and the locks: `WithLock(ctx, dir, name, fn)` for a short
  critical section, `Lock` (waits) and `TryLock` (fails with `ErrLocked`)
  for a lock held across calls, and `LockHeld` to probe another holder.
- Only `privatefs` calls `Flock`. `internal/archtest` enforces it, and its
  allowlist has been empty since T-075.

A mode passes when it has no bit outside the maximum, so stricter modes pass
(T-020). The plan's sketch called the fields `ExactFileMode` and
`ExactDirMode`; T-020 had already replaced exact modes with "this or
stricter", so the fields are named for what they do.

### Two predeclared policies keep today's rules

Each migration must be behaviour-identical, so the differences in the table
above are encoded, not resolved:

- `CredentialPolicy()`: 0600/0700 or stricter, special bits rejected, leaf
  directory only, no owner check.
- `HistoryPolicy()`: no group or other bit (`MaxFileMode` and `MaxDirMode`
  0700), owner required, every ancestor checked, special bits not checked.

sendquota's rules match `HistoryPolicy()` and its lock checks match
`WithLock`.

### Target rule for a leaf

The leaf (the file, and the directory that holds it) must not be a symlink,
must be owned by the effective user, and must carry no permission beyond
0600 for a file or 0700 for a directory. `CredentialPolicy` does not check
the owner yet. Adding the check changes behaviour (a container that runs
under a different uid than the file owner would stop loading credentials),
so it needs its own `fix` task with a CHANGELOG line.

### Ancestor rule: decided in T-075

Rejecting every symlinked ancestor breaks history and token refresh when
`$HOME` or `~/.local` is reached through a symlink (Fedora Atomic
`/home -> var/home`, dotfile managers, NAS homes). Checking only the leaf
lets a writable ancestor be swapped. T-075 picks the rule (proposed:
reject a symlinked ancestor only inside a group- or other-writable or
foreign-owned directory, otherwise resolve it and check the leaf), pins and
then flips a history test for it, and records the result here. Until
then the contract test pins the split: `CredentialPolicy` accepts a
symlinked ancestor and `HistoryPolicy` rejects it.

### Non-unix builds fail closed

Non-unix builds have no no-follow open, no uid and no flock. `OpenNoFollow`
and `WithLock` return `errors.ErrUnsupported`, and `Owned` returns false, so
any policy with `RequireOwner` rejects every file. This keeps history's
behaviour and drops sendquota's `owned() == true`, which only let a quota
directory pass before its lock failed anyway. Saved credentials stay
disabled on non-unix builds (`storage` checks that before any file access).

## Consequences

- A hardening change is made once, in `privatefs`, and the contract table in
  `internal/privatefs/privatefs_test.go` shows which policy it affects.
- Error messages name the protected data through `Label` and wrap the
  caller's sentinel, so `storage` keeps
  `ErrInsecureCredentialPermissions` and its exact messages.
- `storage` migrated in T-074. T-075 migrated `sendquota` (journals,
  directories, locks), the `runtimeauth` refresh lock, `history` (directory
  and file checks, writer lock, checkpoint I/O) and `config` (the
  group/other check on a credential-holding config file, and the config
  writer, which gained a directory fsync). History's checkpoint read and sendquota's journal reads go
  through `ReadFileNoFollow`, which closes their check-then-open window.
- `history` and `sendquota` keep their exact user-facing messages, pinned by
  tests, by composing the single-rule checks instead of calling `CheckFile`
  or `CheckDir`. The `runtimeauth` refresh lock uses `EnsureDir` and
  `WithLock` and reports privatefs's messages.
