package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/config"
)

// invocation is a command's arguments after its name, and its streams.
type invocation struct {
	args           []string
	stdin          io.Reader
	stdout, stderr io.Writer
}

// command is a command table row: every name dispatches to run, completion
// offers the first, and trackedStreams makes a failed write exit exitLocalIO.
type command struct {
	names          []string
	synopsis       string
	trackedStreams bool
	run            func(r *runner, ctx context.Context, in invocation) exitCode
}

// Synopses a command's own help repeats after "Usage: twi ", so it reads the
// same as its line in the top-level usage.
const (
	chatSynopsis       = "chat [--channel name] [--channels a,b] [--mock] [--debug-log]"
	consumeSynopsis    = "consume (-C) --channel name [--last N | --since TIME] [--follow]"
	recordSynopsis     = "record --channel name [--history PATH]"
	historySynopsis    = "history status|prune|search|upgrade [--history PATH]"
	completionSynopsis = "completion bash|zsh|fish"
	configSynopsis     = "config show|path"
	doctorSynopsis     = "doctor"
	profileSynopsis    = "profile list|show|set <name>"
)

// commands is the command table, in usage and completion order.
func commands() []command {
	return []command{
		{names: []string{"chat"}, synopsis: chatSynopsis, run: (*runner).runChatContext},
		{names: []string{"produce", "-P"}, synopsis: "produce (-P) --channel name [--message TEXT] [--dry-run]", run: (*runner).runProduce},
		{names: []string{"consume", "-C"}, synopsis: consumeSynopsis, run: (*runner).runConsume},
		{names: []string{"record"}, synopsis: recordSynopsis, run: (*runner).runRecord},
		{names: []string{"history"}, synopsis: historySynopsis,
			run: func(r *runner, ctx context.Context, in invocation) exitCode {
				return runHistory(ctx, r.historyDeps, in)
			}},
		{names: []string{"version"}, synopsis: "version", trackedStreams: true, run: runVersion},
		{names: []string{"completion"}, synopsis: completionSynopsis, trackedStreams: true, run: runCompletion},
		{names: []string{"account"}, synopsis: "account list|show NAME|remove NAME", trackedStreams: true, run: (*runner).runAccount},
		{names: []string{"config"}, synopsis: configSynopsis, trackedStreams: true, run: (*runner).runConfig},
		{names: []string{"doctor"}, synopsis: doctorSynopsis, trackedStreams: true, run: (*runner).runDoctorContext},
		{names: []string{"login"}, synopsis: "login [--dry-run]", trackedStreams: true, run: (*runner).runLoginContext},
		{names: []string{"logout"}, synopsis: "logout [--account NAME] [--local-only]", trackedStreams: true, run: (*runner).runLogout},
		{names: []string{"profile"}, synopsis: profileSynopsis, trackedStreams: true, run: (*runner).runProfile},
		{names: []string{"setup"}, synopsis: "setup", trackedStreams: true, run: (*runner).runSetupContext},
	}
}

// RunContext executes commands with caller-owned cancellation and streams.
// Commands return exitCode; it becomes an int only at this boundary.
func (r *runner) RunContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || slices.Contains([]string{"-h", "--help", "help"}, args[0]) {
		fmt.Fprint(stdout, usage())
		return int(exitOK)
	}
	cmd, found := findCommand(args[0])
	if !found {
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage())
		return int(exitUsage)
	}
	in := invocation{args: args[1:], stdin: stdin, stdout: stdout, stderr: stderr}
	if cmd.trackedStreams {
		return int(r.runTracked(ctx, cmd, in))
	}
	return int(cmd.run(r, ctx, in))
}

func findCommand(name string) (command, bool) {
	for _, cmd := range commands() {
		if slices.Contains(cmd.names, name) {
			return cmd, true
		}
	}
	return command{}, false
}

// runTracked runs cmd on ctx-bound streams; a failed write exits exitLocalIO.
func (r *runner) runTracked(ctx context.Context, cmd command, in invocation) exitCode {
	stdout, stderr := dataflags.Streams(ctx, in.stdout, in.stderr)
	out, diagnostics := &trackedWriter{writer: stdout}, &trackedWriter{writer: stderr}
	in.stdout, in.stderr = out, diagnostics
	code := cmd.run(r, ctx, in)
	if out.err != nil || diagnostics.err != nil {
		return exitLocalIO
	}
	return code
}

// usage is the top-level help: one line per command table row, then every
// environment variable config reads.
func usage() string {
	var text strings.Builder
	text.WriteString("twi is a terminal Twitch chat client.\n\nUsage:\n")
	for _, cmd := range commands() {
		text.WriteString("  twi " + cmd.synopsis + "\n")
	}
	text.WriteString("\nEnvironment:\n")
	for _, name := range config.EnvironmentNames() {
		text.WriteString("  " + name + "\n")
	}
	return text.String()
}
