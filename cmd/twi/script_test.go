package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/schematest"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// TestMain lets the scripts run this test binary as the twi command. A
// TestProcessHelper run (main_test.go) skips testscript.Main: it ends in
// main's os.Exit, so the copy of this binary that testscript.Main puts in a
// temporary directory would never be removed.
func TestMain(m *testing.M) {
	if os.Getenv("TWI_TEST_MAIN") == "1" {
		os.Exit(m.Run())
	}
	testscript.Main(m, map[string]func(){"twi": main})
}

// TestScripts runs testdata/script/*.txtar: offline CLI contracts (exit
// statuses, receipts, help, config paths, history reads) written as the
// commands a user or a supervisor types. Each script gets a fresh HOME and
// XDG directories under $WORK and none of the TWI_* or TWITCH_* variables,
// so no script reads local config or credentials, and none reaches the
// network; doctor, which probes Twitch, has no script. $CONFIG_DIR is the
// directory twi reads twi/config.toml from: like os.UserConfigDir it is
// $XDG_CONFIG_HOME, except on macOS, where it is ~/Library/Application
// Support.
func TestScripts(t *testing.T) {
	t.Parallel()
	testscript.Run(t, testscript.Params{
		Dir: filepath.Join("testdata", "script"),
		Setup: func(env *testscript.Env) error {
			home := filepath.Join(env.WorkDir, "home")
			env.Setenv("HOME", home)
			for _, dir := range []string{"CONFIG", "CACHE", "STATE"} {
				env.Setenv("XDG_"+dir+"_HOME", filepath.Join(env.WorkDir, "xdg", dir))
			}
			configDir := filepath.Join(env.WorkDir, "xdg", "CONFIG")
			if runtime.GOOS == "darwin" {
				configDir = filepath.Join(home, "Library", "Application Support")
			}
			env.Setenv("CONFIG_DIR", configDir)
			// A -race build waits a second at exit for late race reports;
			// a race it found still fails the command with status 66.
			// Prepend so caller-supplied GORACE options still win.
			env.Setenv("GORACE", strings.TrimSpace("atexit_sleep_ms=0 "+env.Getenv("GORACE")))
			return nil
		},
		Cmds: map[string]func(*testscript.TestScript, bool, []string){
			"exits":        cmdExits,
			"seed-history": cmdSeedHistory,
			"valid-jsonl":  cmdValidJSONL,
		},
		RequireExplicitExec: true,
	})
}

// cmdExits runs a command and requires its exit status, as in
// "exits 3 twi chat". stdout and stderr hold its output afterwards.
func cmdExits(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("usage: exits STATUS COMMAND [ARGS...]")
	}
	want, err := strconv.Atoi(args[0])
	ts.Check(err)
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			ts.Fatalf("%s: %v", args[1], err)
		}
		got = exit.ExitCode()
	}
	if got != want {
		ts.Fatalf("%s exited %d, want %d", args[1], got, want)
	}
}

// cmdSeedHistory creates the history store at its argument with one live
// IRC capture of channel alpha holding one message, "hello" from viewer.
func cmdSeedHistory(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: seed-history PATH")
	}
	ts.Check(seedHistory(context.Background(), ts.MkAbs(args[0]), time.Now()))
}

// cmdValidJSONL checks every line of a file, or of stdout or stderr, against
// the published schema its record type names (docs/schemas).
func cmdValidJSONL(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) != 1 {
		ts.Fatalf("usage: valid-jsonl FILE|stdout|stderr")
	}
	out := []byte(ts.ReadFile(args[0]))
	if len(out) == 0 {
		ts.Fatalf("%s holds no record", args[0])
	}
	for line := range bytes.Lines(out) {
		ts.Check(schematest.Validate(line))
	}
}

// seedHistory writes a store at path whose capture of alpha started a
// minute before at and is still alive at the time it returns.
func seedHistory(ctx context.Context, path string, at time.Time) error {
	store, err := sqlite.OpenWriterContext(ctx, path)
	if err != nil {
		return err
	}
	record := automation.Record{
		SchemaVersion: 1, Type: automation.RecordTypeMessage, ID: "1",
		Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "2", Login: "viewer", DisplayName: "Viewer"},
		Text: "hello", EventAt: at, ReceivedAt: at, TimeSource: automation.TimeSourceIRCServer,
		Transport: automation.TransportIRC, Source: automation.SourceLive,
	}
	err = store.BeginCapture(ctx, "alpha", "test", "irc", at.Add(-time.Minute))
	if err == nil {
		_, _, err = store.Append(ctx, record)
	}
	if err == nil {
		err = store.Heartbeat(ctx, "test", time.Now())
	}
	return errors.Join(err, store.Close())
}
