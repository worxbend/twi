package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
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

// commands is the command table, in usage and completion order.
func commands() []command {
	return []command{
		{names: []string{"chat"}, synopsis: "chat [--channel name] [--channels a,b] [--mock] [--debug-log]", run: (*runner).runChatContext},
		{names: []string{"produce", "-P"}, synopsis: "produce (-P) --channel name [--message TEXT] [--dry-run]",
			run: func(r *runner, ctx context.Context, in invocation) exitCode {
				return r.runProduce(ctx, in.args, in.stdin, in.stdout, in.stderr)
			}},
		{names: []string{"consume", "-C"}, synopsis: "consume (-C) --channel name [--last N | --since TIME] [--follow]", run: (*runner).runConsume},
		{names: []string{"record"}, synopsis: "record --channel name [--history PATH]",
			run: func(r *runner, ctx context.Context, in invocation) exitCode {
				return r.runRecord(ctx, in.args, in.stdout, in.stderr)
			}},
		{names: []string{"history"}, synopsis: "history status|prune|search|upgrade [--history PATH]",
			run: func(_ *runner, ctx context.Context, in invocation) exitCode {
				return runHistory(ctx, in.args, in.stdout, in.stderr)
			}},
		{names: []string{"version"}, synopsis: "version", trackedStreams: true, run: runVersion},
		{names: []string{"completion"}, synopsis: "completion bash|zsh|fish", trackedStreams: true, run: runCompletion},
		{names: []string{"account"}, synopsis: "account list|show NAME|remove NAME", trackedStreams: true, run: (*runner).runAccount},
		{names: []string{"config"}, synopsis: "config show|path", trackedStreams: true, run: (*runner).runConfig},
		{names: []string{"doctor"}, synopsis: "doctor", trackedStreams: true, run: (*runner).runDoctorContext},
		{names: []string{"login"}, synopsis: "login [--dry-run]", trackedStreams: true,
			run: func(r *runner, ctx context.Context, in invocation) exitCode {
				return r.runLoginContext(ctx, in.args, in.stdout, in.stderr)
			}},
		{names: []string{"logout"}, synopsis: "logout [--account NAME] [--local-only]", trackedStreams: true, run: (*runner).runLogout},
		{names: []string{"profile"}, synopsis: "profile list|show|set <name>", trackedStreams: true, run: (*runner).runProfile},
		{names: []string{"setup"}, synopsis: "setup", trackedStreams: true, run: (*runner).runSetupContext},
	}
}

// usageEnvironment follows the command lines in the usage text.
const usageEnvironment = `
Environment:
  TWI_TWITCH_USERNAME
  TWI_TWITCH_OAUTH_TOKEN
  TWI_TWITCH_REFRESH_TOKEN
  TWI_TWITCH_CLIENT_ID
  TWI_TWITCH_CLIENT_SECRET
  TWI_TWITCH_REDIRECT_URL
  TWITCH_USERNAME
  TWITCH_ACCESS_TOKEN
  TWITCH_REFRESH_TOKEN
  TWITCH_CLIENT_ID
  TWITCH_CLIENT_SECRET
  TWITCH_REDIRECT_URL
  TWI_DEFAULT_CHANNELS
  TWI_ENABLE_MOUSE
  TWI_AVATAR_MODE
  TWI_ANIMATION_MODE
  TWI_THEME_NAME
  TWI_THEME_BACKGROUND
  TWI_THEME_FOREGROUND
  TWI_THEME_ACCENT
  TWI_THEME_MUTED
  TWI_THEME_BORDER
  TWI_THEME_SURFACE
  TWI_THEME_WARNING
  TWI_THEME_ERROR
  TWI_THEME_SUCCESS
  TWI_STREAM_STATUS_MODE
  TWI_EMOTE_AUTOCOMPLETE_MODE
  TWI_DEBUG_LOG
  TWI_DEBUG_LOG_PATH
`

// Run executes the command line entrypoint. It returns a process exit code.
func (r *runner) Run(args []string, stdout, stderr io.Writer) int {
	input := io.Reader(os.Stdin)
	if len(args) > 0 && args[0] == "setup" {
		input = r.setupInput
	}
	return r.RunContext(context.Background(), args, input, stdout, stderr)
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
	stdout, stderr := dataStreams(ctx, in.stdout, in.stderr)
	out, diagnostics := &trackedWriter{writer: stdout}, &trackedWriter{writer: stderr}
	in.stdout, in.stderr = out, diagnostics
	code := cmd.run(r, ctx, in)
	if out.err != nil || diagnostics.err != nil {
		return exitLocalIO
	}
	return code
}

// usage is the top-level help, with one line per command table row.
func usage() string {
	var text strings.Builder
	text.WriteString("twi is a terminal Twitch chat client.\n\nUsage:\n")
	for _, cmd := range commands() {
		text.WriteString("  twi " + cmd.synopsis + "\n")
	}
	text.WriteString(usageEnvironment)
	return text.String()
}
