//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// hangupSignals is SIGHUP, which main handles like SIGTERM, unless twi
// started with SIGHUP ignored, as nohup starts it: notifying for an ignored
// SIGHUP would stop ignoring it.
func hangupSignals() []os.Signal {
	if signal.Ignored(syscall.SIGHUP) {
		return nil
	}
	return []os.Signal{syscall.SIGHUP}
}
