//go:build !unix

package main

import "os"

// hangupSignals is empty where no terminal hangup arrives as SIGHUP.
func hangupSignals() []os.Signal { return nil }
