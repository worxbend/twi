//go:build !unix

package account

import "os/exec"

// detachBrowserProcess does nothing where there are no POSIX sessions.
func detachBrowserProcess(*exec.Cmd) {}
