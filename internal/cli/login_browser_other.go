//go:build !unix

package cli

import "os/exec"

// detachBrowserProcess does nothing where there are no POSIX sessions.
func detachBrowserProcess(*exec.Cmd) {}
