package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history/sqlite"
)

func TestProcessHelper(t *testing.T) {
	if os.Getenv("TWI_TEST_MAIN") != "1" {
		return
	}
	os.Args = []string{"twi", "produce", "-t", "alpha", "--dry-run"}
	if os.Getenv("TWI_TEST_MODE") == "consume" {
		os.Args = []string{"twi", "consume", "-t", "alpha", "--last", "1", "--history", os.Getenv("TWI_TEST_HISTORY")}
	}
	main()
}

// helperEnv is the environment of a TestProcessHelper run: this one without
// the TWI_*, TWITCH_* and XDG_* variables, and fresh XDG directories, so the
// helper reads no local config or credentials.
func helperEnv(t *testing.T) []string {
	t.Helper()
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "TWI_") && !strings.HasPrefix(v, "TWITCH_") && !strings.HasPrefix(v, "XDG_") {
			env = append(env, v)
		}
	}
	dir := t.TempDir()
	return append(env, "TWI_TEST_MAIN=1", "XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_CACHE_HOME="+filepath.Join(dir, "cache"), "XDG_STATE_HOME="+filepath.Join(dir, "state"))
}

// TestProcessHelperLeavesNoTempDir pins that TestMain runs a helper before
// testscript.Main sets up its command directory: the helper ends in main's
// os.Exit, so testscript could never remove that copy of the test binary.
func TestProcessHelperLeavesNoTempDir(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("TMPDIR names the temporary directory on Unix")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	command := exec.Command(exe, "-test.run=^TestProcessHelper$")
	command.Env = append(helperEnv(t), "TMPDIR="+tmp)
	command.Stdin = strings.NewReader("hello\n")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("helper: %v: %s", err, out)
	}
	leaked, err := filepath.Glob(filepath.Join(tmp, "testscript-main*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leaked) != 0 {
		t.Fatalf("helper left %v behind", leaked)
	}
}

// signalHelper is a TestProcessHelper dry-run producer: each record written
// to input comes back as a receipt line, and stderr holds what the helper
// wrote there.
type signalHelper struct {
	command  *exec.Cmd
	input    io.WriteCloser
	receipts *bufio.Scanner
	stderr   *bytes.Buffer
}

// startSignalHelperProcess starts the helper; with ignoreHangup it starts
// with SIGHUP ignored, as nohup starts a command.
func startSignalHelperProcess(t *testing.T, ignoreHangup bool) signalHelper {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(exe, "-test.run=^TestProcessHelper$")
	if ignoreHangup {
		// exec keeps the ignored disposition the shell's trap sets.
		command = exec.Command("sh", "-c", `trap '' HUP; exec "$0" "$@"`, exe, "-test.run=^TestProcessHelper$")
	}
	command.Env = helperEnv(t)
	helper := signalHelper{command: command, stderr: &bytes.Buffer{}}
	command.Stderr = helper.stderr
	if helper.input, err = command.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = helper.input.Close() })
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	helper.receipts = bufio.NewScanner(output)
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	return helper
}

// send writes one record and waits for its receipt. Once one has come back,
// main has its signal handlers in place.
func (h signalHelper) send(t *testing.T, record string) {
	t.Helper()
	if _, err := io.WriteString(h.input, record+"\n"); err != nil {
		t.Fatal(err)
	}
	received := make(chan bool, 1)
	go func() { received <- h.receipts.Scan() }()
	select {
	case ok := <-received:
		if !ok {
			t.Fatalf("producer emitted no receipt for %q", record)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("receipt timeout for %q", record)
	}
}

// stop sends sig and returns the helper's exit status: -1 when a signal
// killed it rather than main exiting.
func (h signalHelper) stop(t *testing.T, sig os.Signal) int {
	t.Helper()
	if err := h.command.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- h.command.Wait() }()
	select {
	case err := <-exited:
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return exit.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("signal shutdown timed out")
	}
	return 0
}

// SIGHUP, SIGINT and SIGTERM stop a command blocked on input with 128 plus
// the signal number and nothing on stderr.
func TestSignalExitWithBlockedInput(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Unix process signals")
	}
	for _, test := range []struct {
		name   string
		signal os.Signal
		code   int
	}{{"hangup", syscall.SIGHUP, 129}, {"interrupt", os.Interrupt, 130}, {"terminate", syscall.SIGTERM, 143}} {
		t.Run(test.name, func(t *testing.T) {
			if test.signal == syscall.SIGHUP && signal.Ignored(syscall.SIGHUP) {
				t.Skip("go test runs with SIGHUP ignored, as under nohup, so the helper would ignore it too")
			}
			helper := startSignalHelperProcess(t, false)
			helper.send(t, "first record")
			if code := helper.stop(t, test.signal); code != test.code {
				t.Fatalf("signal exit %d, want %d", code, test.code)
			}
			if helper.stderr.Len() != 0 {
				t.Fatalf("stderr %q, want empty", helper.stderr)
			}
		})
	}
}

// A twi started with SIGHUP ignored, as under nohup, keeps ignoring it: a
// hangup neither stops it nor becomes its exit status.
func TestIgnoredHangupStaysIgnored(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Unix process signals")
	}
	helper := startSignalHelperProcess(t, true)
	helper.send(t, "first record")
	if err := helper.command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	helper.send(t, "second record")
	if code := helper.stop(t, syscall.SIGTERM); code != 143 {
		t.Fatalf("exit %d after an ignored SIGHUP and a SIGTERM, want 143", code)
	}
}

func TestBrokenPipeExitContracts(t *testing.T) {
	if os.PathSeparator != '/' {
		t.Skip("Unix pipes")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "history.db")
	store, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Now()
	ctx := t.Context()
	if err = store.BeginCapture(ctx, "alpha", "test", "irc", at.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.Append(ctx, automation.Record{Type: "message", ID: "1", Channel: automation.Channel{Login: "alpha"}, Text: "hello", EventAt: at, ReceivedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err = store.Heartbeat(ctx, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		mode string
		code int
	}{{"produce", 7}, {"consume", 0}} {
		t.Run(test.mode, func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(exe, "-test.run=^TestProcessHelper$")
			cmd.Env = append(os.Environ(), "TWI_TEST_MAIN=1", "TWI_TEST_MODE="+test.mode, "TWI_TEST_HISTORY="+path)
			cmd.Stdin = strings.NewReader("hello\n")
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			reader.Close()
			defer writer.Close()
			cmd.Stdout = writer
			err = cmd.Run()
			if test.code == 0 {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				e, ok := err.(*exec.ExitError)
				if !ok || e.ExitCode() != test.code {
					t.Fatalf("got %v want %d", err, test.code)
				}
			}
		})
	}
}
