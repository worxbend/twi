//go:build !unix

package privatefs

import "io/fs"

// Owned reports false on non-unix builds: ownership cannot be checked there,
// so a policy that requires an owner fails closed (ADR 0013).
func Owned(fs.FileInfo) bool { return false }

// ownedByUserOrRoot reports false on non-unix builds, so CheckAncestry
// rejects every symlink there (ADR 0013).
func ownedByUserOrRoot(fs.FileInfo) bool { return false }

// withChownHint returns err unchanged on non-unix builds: there is no uid to
// chown a file to.
func withChownHint(err error, _ string) error { return err }
