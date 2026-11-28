//go:build !unix

package privatefs

import "io/fs"

// Owned reports false on non-unix builds: ownership cannot be checked there,
// so a policy that requires an owner fails closed (ADR 0013).
func Owned(fs.FileInfo) bool { return false }
