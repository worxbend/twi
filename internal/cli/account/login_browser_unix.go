//go:build unix

package account

import (
	"os/exec"
	"syscall"
)

// detachBrowserProcess starts the browser in its own session, so the
// signals a terminal sends to twi (Ctrl-C, hangup on close) do not reach it.
func detachBrowserProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
