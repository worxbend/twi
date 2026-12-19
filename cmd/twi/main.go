package main

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/worxbend/twi/internal/bootstrap"
	"github.com/worxbend/twi/internal/cli"
)

// signalExits is the exit status of each signal main handles: 128 plus the
// signal number, which a shell also reports for a process a signal killed.
var signalExits = map[os.Signal]int32{syscall.SIGHUP: 129, os.Interrupt: 130, syscall.SIGTERM: 143}

func main() {
	// Handle broken data pipes through command exit contracts instead of signal termination.
	signal.Ignore(syscall.SIGPIPE)
	ctx, cancel := context.WithCancel(context.Background())
	var received atomic.Int32
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, append([]os.Signal{os.Interrupt, syscall.SIGTERM}, hangupSignals()...)...)
	done := make(chan struct{})
	signalDone := make(chan struct{})
	go func() {
		defer close(signalDone)
		var sig os.Signal
		select {
		case sig = <-signals:
		case <-done:
			select {
			case sig = <-signals:
			default:
				return
			}
		}
		received.Store(signalExits[sig])
		cancel()
	}()
	environ := os.Environ()
	code := cli.New(bootstrap.Dependencies(environ)).RunContext(ctx, cli.Process{Args: os.Args[1:], Environ: environ, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
	signal.Stop(signals)
	close(done)
	<-signalDone
	cancel()
	if value := received.Load(); value != 0 {
		code = int(value)
	}
	os.Exit(code)
}
