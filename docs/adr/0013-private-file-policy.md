# ADR 0013: one private-file policy

Status: accepted 2026-11-29. Ancestor rule decided 2026-11-29 (T-075).
Credential owner check added 2026-11-29 (T-207).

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
  `SyncDir`, and the locks: `Lock` (waits until its context is done) and
  `TryLock` (fails with `ErrLocked`) return a `FileLock` that `Unlock`
  releases, and `LockHeld` probes another holder. A callback wrapper over
  `Lock` had no production caller and was removed.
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
  directory only, owned by the effective user (T-207; no owner check before).
- `StatePolicy()`: no group or other bit (`MaxFileMode` and `MaxDirMode`
  0700), owner required, every ancestor checked, special bits not checked.

sendquota's rules match `StatePolicy()`, and its lock checks are those of
`Lock` and `LockHeld`.

Until 2026-12-18 `StatePolicy()` was named for the history store alone.
History, sendquota and the `runtimeauth` refresh lock all keep their files
under twi's state directory, so the policy is now named for that directory.
The rules and the default `history` label did not change.

### Target rule for a leaf

The leaf (the file, and the directory that holds it) must not be a symlink,
must be owned by the effective user, and must carry no permission beyond
0600 for a file or 0700 for a directory. Both policies apply it; T-207 turned
on `RequireOwner` in `CredentialPolicy`.

Root is not an exception for the leaf: a root-owned credential file or
directory is refused unless twi runs as root. Root is trusted only as the
owner of a directory or symlink above the leaf (the ancestor rule), where it
cannot be avoided; a leaf twi writes is always its own, so a root-owned one
was put there by someone else. An owner error names the fix:
`run: sudo chown UID PATH`. The hint comes from the shared owner check, so
the `runtimeauth` refresh lock's owner errors carry it too.

The owner is judged where the mode is: the directory on every load, save,
delete and listing, the file only when it is read or listed. `SaveCredentials`
still replaces a file another user owns, and `DeleteCredentials` still
removes it (SEC-006): the rename installs a new 0600 file the user owns, and
removing the file is the safe outcome. Both need the user-owned directory.
`ListNamedAccounts` reports such a record as a skipped entry. A container
that runs under a different uid than the file owner stops loading saved
credentials until the file is chowned or the user logs in again.

### Ancestor rule (decided in T-075)

Rejecting every symlinked ancestor broke history, send quotas and token
refresh when `$HOME` or `~/.local` is reached through a symlink (Fedora
Atomic `/home -> var/home`, macOS `/var -> private/var`, dotfile managers,
NAS homes). Checking only the leaf lets an ancestor be swapped: callers
reopen the path after the check, so any directory entry above the leaf that
another user can change could redirect it between the check and the use.

Decision: `CheckAncestry` (used when `CheckAncestors` is set) walks the whole
path, so no other user can change an entry above the leaf:

- every component is a directory or a symlink;
- every directory that holds a component is owned by the effective user or
  root, and is not other-writable unless it is sticky (as `/tmp` is); a
  sticky directory protects only entries the user or root owns, and the walk
  judges the entry itself next;
- a symlink is owned by the user or root, and its target is walked by the
  same rules, so a chain cannot pass through an untrusted link. The walk
  stops after 40 symlinks;
- a symlink target with `..` after a directory name is rejected: cleaning
  `name/..` lexically would skip a name the kernel resolves, perhaps through
  an untrusted link. Only a leading run of `..` in a relative target is
  followed (GNU Stow's `../dotfiles/...`), resolved from the link's real
  directory;
- a relative path is joined onto the real (symlink-resolved) working
  directory, so the working directory's ancestors are walked too, and a
  `..` after a name in the caller's path is rejected for the same reason.

The leaf is judged by `CheckDirInfo`, not as a holder: it must not be a
symlink, and it carries the policy's owner and mode rules. Non-unix builds
trust no symlink and no owner. Before creating a missing directory,
`EnsureDir`, history and sendquota run `CheckCreatable` (the walk on its
deepest existing ancestor, judged as a holder), so a refused path leaves no
new directory behind. `/home`, `/var/home`, `/private/var` and `/tmp/...`
pass (`TestCheckAncestryAcceptsSystemLayouts`).

The rule covers `StatePolicy` users: history, sendquota and the
`runtimeauth` refresh lock. `CredentialPolicy` checks only the leaf.
`TestOpenWriterThroughSymlinkedAncestor` and
`TestOpenWriterRejectsSymlinkInWritableDirectory` (history),
`TestStateThroughSymlinkedAncestor` (sendquota) and the contract table pin
the rule.

Remaining risk: group write is allowed. With the user private group umask
0002 that Ubuntu applies, `~/.local` and `~/.local/state` are 0775, and so
are the directories `t.TempDir` makes; rejecting group write would break
those layouts. A member of a group that can write an ancestor can still swap
an entry under it between the check and the use. Accepting group write only
when the group has no member but the user would close that, but Go's
standard library cannot list a group's members (`os/user.Group` has none,
and supplementary memberships live in `/etc/group`, NSS or LDAP), so it
cannot be verified and was not adopted.

### Non-unix builds fail closed

Non-unix builds have no no-follow open, no uid and no flock. `OpenNoFollow`,
`Lock`, `TryLock` and `LockHeld` return `errors.ErrUnsupported`, and `Owned`
returns false, so any policy with `RequireOwner` rejects every file. This
keeps history's behaviour and drops sendquota's `owned() == true`, which only
let a quota directory pass before its lock failed anyway. Saved credentials
stay disabled on non-unix builds (`storage` checks that before any file
access).
Since T-207 that includes `CredentialPolicy`, so `config`'s writer, which
checks its temp file with `CredentialPolicy().WriteAtomic`, fails there too;
Windows already failed that check on the mode, since Go reports a writable
file as 0666. Owner errors carry no chown hint on non-unix builds.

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
  `Lock` and reports privatefs's messages.

## Open changes

None. The credential owner check, the last one, landed in T-207 (see Target
rule for a leaf).
