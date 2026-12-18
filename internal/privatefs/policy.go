// Package privatefs is twi's one private-file policy: the checks that keep
// credentials, history and lock files private to the current user.
//
// A Policy judges a path by its type (never a symlink), its permission bits
// (no bit beyond MaxFileMode or MaxDirMode), and optionally its special bits,
// its owner and its ancestors. Opens never follow a symlink, writes replace a
// file atomically, and locks are private flock files. Only this package calls
// Flock (enforced by internal/archtest). ADR 0013 records the rules and the
// per-policy differences that remain.
package privatefs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ErrInsecure is wrapped by every policy violation when Policy.Err is nil.
// It reports LocalFailure so callers classify private-file violations as local
// storage failures rather than network or authorization errors.
var ErrInsecure error = insecureFileError{}

type insecureFileError struct{}

func (insecureFileError) Error() string      { return "insecure private file permissions" }
func (insecureFileError) LocalFailure() bool { return true }

// Policy is one set of private-file rules. The zero value is not useful; start
// from CredentialPolicy or StatePolicy.
type Policy struct {
	// MaxFileMode and MaxDirMode are the permission bits a file or directory
	// may carry. Stricter modes pass: a mode passes when it has no bit
	// outside the maximum.
	MaxFileMode fs.FileMode
	MaxDirMode  fs.FileMode
	// RejectSpecialBits rejects setuid, setgid and sticky bits.
	RejectSpecialBits bool
	// RequireOwner rejects a file or directory the effective user does not own.
	RequireOwner bool
	// CheckAncestors rejects a symlink or non-directory anywhere above a
	// checked directory, up to the root.
	CheckAncestors bool
	// Label names the protected data in error messages, as in
	// "credential file is a symlink".
	Label string
	// Err is the sentinel every violation wraps; nil means ErrInsecure.
	Err error
}

// CredentialPolicy returns the credential store's rules (SEC-006, T-020,
// T-207): a file 0600 or stricter, a directory 0700 or stricter, no special
// bits, both owned by the effective user (root only when twi runs as root).
// Only the leaf directory is checked, not its ancestors.
func CredentialPolicy() Policy {
	return Policy{MaxFileMode: 0o600, MaxDirMode: 0o700, RejectSpecialBits: true, RequireOwner: true, Label: "credential"}
}

// StatePolicy returns the rules for private files under twi's state
// directory: owned by the effective user, no group or other bit on files or
// directories, and no symlink in any ancestor of a directory. Special bits are
// not checked. The history store uses it as is, so Label is "history"; the
// send quota state and the OAuth refresh lock set their own Label.
func StatePolicy() Policy {
	return Policy{MaxFileMode: 0o700, MaxDirMode: 0o700, RequireOwner: true, CheckAncestors: true, Label: "history"}
}

// GroupOrOtherReadable reports whether mode grants group or other any
// permission bit. twi treats a write or execute bit as exposing the file too.
func GroupOrOtherReadable(mode fs.FileMode) bool {
	return mode.Perm()&0o077 != 0
}

// CheckFileMode rejects permission bits beyond MaxFileMode and, when the
// policy says so, special bits.
func (p Policy) CheckFileMode(mode fs.FileMode) error {
	return p.checkMode("file", mode, p.MaxFileMode)
}

// CheckDirMode rejects permission bits beyond MaxDirMode and, when the policy
// says so, special bits.
func (p Policy) CheckDirMode(mode fs.FileMode) error {
	return p.checkMode("directory", mode, p.MaxDirMode)
}

// CheckFileType rejects a symlink or non-regular file without judging its
// mode, so a caller can still delete or replace a too-open file: removing it
// or installing a private file over it is the safe outcome.
func (p Policy) CheckFileType(info fs.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return p.violation("%s file is a symlink", p.Label)
	}
	if !info.Mode().IsRegular() {
		return p.violation("%s file is not a regular file", p.Label)
	}
	return nil
}

// CheckFileInfo applies every file rule to info, which describes path. An
// owner or mode error names the chown or chmod that fixes it.
func (p Policy) CheckFileInfo(path string, info fs.FileInfo) error {
	if err := p.CheckFileType(info); err != nil {
		return err
	}
	if err := p.checkOwner(path, "file", info); err != nil {
		return err
	}
	return withChmodHint(p.CheckFileMode(info.Mode()), path, p.MaxFileMode)
}

// CheckFile applies every file rule to path without following a symlink. A
// missing file passes unless required.
func (p Policy) CheckFile(path string, required bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) && !required {
		return nil
	}
	if err != nil {
		return err
	}
	return p.CheckFileInfo(path, info)
}

// CheckReplaceTarget accepts a missing path or a regular file of any mode as
// the target of WriteAtomic, which installs a file with a private mode.
func (p Policy) CheckReplaceTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.CheckFileType(info)
}

// CheckDir applies every directory rule to path without following a symlink.
func (p Policy) CheckDir(path string) error {
	if p.CheckAncestors {
		if err := p.CheckAncestry(path); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	return p.CheckDirInfo(path, info)
}

// EnsureDir creates a missing directory (and its parents) with MaxDirMode,
// after CheckCreatable when CheckAncestors is set, then checks it. An
// existing directory is checked, never chmodded.
func (p Policy) EnsureDir(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := p.checkCreatable(path); err != nil {
			return err
		}
		if err := os.MkdirAll(path, p.MaxDirMode); err != nil {
			return err
		}
		// MkdirAll applies the umask; set the leaf mode through a no-follow
		// descriptor so a swap cannot chmod a symlink target or non-directory.
		if err := p.chmodDirNoFollow(path, p.MaxDirMode); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return p.CheckDir(path)
}

func (p Policy) chmodDirNoFollow(path string, mode fs.FileMode) error {
	file, err := OpenReadNoFollow(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return p.violation("%s directory is not a directory", p.Label)
	}
	return file.Chmod(mode)
}

// CheckDirInfo applies the directory rules for the leaf to info, which
// describes path: never a symlink, a directory, the owner and the mode. It
// does not walk the ancestors (CheckAncestry).
func (p Policy) CheckDirInfo(path string, info fs.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return p.violation("%s directory is a symlink", p.Label)
	}
	if !info.IsDir() {
		return p.violation("%s directory is not a directory", p.Label)
	}
	if err := p.checkOwner(path, "directory", info); err != nil {
		return err
	}
	return withChmodHint(p.CheckDirMode(info.Mode()), path, p.MaxDirMode)
}

// checkOwner rejects info, which describes path, when the policy requires an
// owner and the effective user does not own it. The error names the chown
// that fixes it.
func (p Policy) checkOwner(path, kind string, info fs.FileInfo) error {
	if p.RequireOwner && !Owned(info) {
		return withChownHint(p.violation("%s %s must belong to the current user", p.Label, kind), path)
	}
	return nil
}

func (p Policy) checkMode(kind string, mode, limit fs.FileMode) error {
	if mode.Perm()&^limit != 0 {
		return p.violation("%s mode %s", kind, mode.Perm())
	}
	if !p.RejectSpecialBits {
		return nil
	}
	if special := mode & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky); special != 0 {
		return p.violation("%s special mode bits %s", kind, special)
	}
	return nil
}

// violation formats a policy error that wraps the policy's sentinel.
func (p Policy) violation(format string, args ...any) error {
	sentinel := p.Err
	if sentinel == nil {
		sentinel = ErrInsecure
	}
	return fmt.Errorf("%w: %s", sentinel, fmt.Sprintf(format, args...))
}

// withChmodHint appends the chmod that fixes a mode error at path. It returns
// nil for a nil err. The path is not redacted; callers that print errors for
// a user redact the whole message.
func withChmodHint(err error, path string, want fs.FileMode) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w; run: chmod %o %q", err, want, path)
}
