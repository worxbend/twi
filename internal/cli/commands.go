package cli

import (
	"context"
	"fmt"
	"io"
	"os"
)

const usage = `twi is a terminal Twitch chat client.

Usage:
  twi chat [--channel name] [--channels a,b] [--mock] [--debug-log]
  twi produce (-P) --channel name [--message TEXT] [--dry-run]
  twi consume (-C) --channel name [--last N | --since TIME] [--follow]
  twi record --channel name [--history PATH]
  twi history status|prune|search|upgrade [--history PATH]
  twi version
  twi completion bash|zsh|fish
  twi config show
  twi config path
  twi doctor
  twi login [--dry-run]
  twi profile list|show|set <name>
  twi setup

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
func (r *runner) RunContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}

	switch args[0] {
	case "account", "config", "doctor", "login", "profile", "setup", "version", "completion":
		stdout, stderr = dataStreams(ctx, stdout, stderr)
		out, diagnostics := &trackedWriter{writer: stdout}, &trackedWriter{writer: stderr}
		stdout, stderr = out, diagnostics
		defer func() {
			if out.err != nil || diagnostics.err != nil {
				code = 7
			}
		}()
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "account":
		return r.runAccount(ctx, args[1:], stdout, stderr)
	case "produce", "-P":
		return r.runProduce(ctx, args[1:], stdin, stdout, stderr)
	case "consume", "-C":
		return r.runConsume(ctx, args[1:], stdout, stderr)
	case "record":
		return r.runRecord(ctx, args[1:], stdout, stderr)
	case "history":
		return runHistory(ctx, args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "completion":
		return runCompletion(args[1:], stdout, stderr)
	case "chat":
		return r.runChatContext(ctx, args[1:], stdout, stderr)
	case "config":
		return r.runConfig(args[1:], stdout, stderr)
	case "doctor":
		return r.runDoctorContext(ctx, args[1:], stdout, stderr)
	case "login":
		return r.runLoginContext(ctx, args[1:], stdout, stderr)
	case "profile":
		return runProfile(args[1:], stdout, stderr)
	case "setup":
		return r.runSetupContext(ctx, args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}
