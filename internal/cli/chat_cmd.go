package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"syscall"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
)

// chatOptions is the parsed command line of `twi chat`.
type chatOptions struct {
	allowSend     bool
	account       string
	recordHistory string
	historyPath   string
	transport     automation.Transport
	channels      []string
	configPath    string
	mock          bool
	debugFlags    parse.DebugFlags
}

// parseChatFlags parses the `twi chat` command line. A non-nil error has
// already been reported: parse.ErrHelp after help, any other after a usage error.
func parseChatFlags(args []string, stdout, stderr io.Writer) (opts chatOptions, err error) {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	parse.SetUsage(fs, chatSynopsis)
	fs.Var(parse.ChannelList(&opts.channels), "channel", "Twitch channel `login` to join; repeat for multiple channels")
	fs.Var(parse.ChannelList(&opts.channels), "channels", "comma-separated Twitch channel `logins` to join (adds to --channel)")
	parse.AddConfig(fs, &opts.configPath)
	fs.StringVar(&opts.account, "account", "", "credential account `name`; never falls back to the default account")
	fs.BoolVar(&opts.allowSend, "allow-send", false, "enable separately authenticated acknowledged Helix sends")
	fs.StringVar((*string)(&opts.transport), "transport", string(automation.TransportIRC), "live reader transport: irc or eventsub")
	fs.StringVar(&opts.historyPath, "history", "", "attach read-only to the history database at `path`; does not start a recorder")
	fs.StringVar(&opts.recordHistory, "record-history", "", "record observed TUI chat to the private history database at `path`")
	fs.BoolVar(&opts.mock, "mock", false, "run against the built-in mock chat source")
	parse.AddDebug(fs, &opts.debugFlags)

	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return opts, err
	}
	if !opts.transport.IsReader() {
		fmt.Fprintln(stderr, "transport must be irc or eventsub")
		return opts, parse.ErrUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected chat positional arguments")
		return opts, parse.ErrUsage
	}
	return opts, nil
}

// chatConfig loads the effective configuration for `twi chat`; config.Load
// applies any channels named on the command line over the configured defaults.
func chatConfig(environ []string, opts chatOptions, stderr io.Writer) (config.Config, bool) {
	overrides := config.Overrides{
		ConfigPath: opts.configPath,
		Channels:   opts.channels,
	}
	parse.ApplyDebug(&overrides, opts.debugFlags)
	return parse.LoadSession(environ, overrides, stderr)
}

func (r *runner) runChatContext(ctx context.Context, in invocation) exitCode {
	stdout, stderr := in.stdout, in.stderr
	opts, err := parseChatFlags(in.args, stdout, stderr)
	if err != nil {
		return parse.Exit(err)
	}
	if err := parse.ValidateAccount(opts.account); err != nil {
		fmt.Fprintln(stderr, parse.RedactErrorText(err.Error()))
		return exitUsage
	}
	if opts.mock && opts.allowSend {
		fmt.Fprintln(stderr, "--mock conflicts with --allow-send")
		return exitUsage
	}
	if opts.mock && opts.recordHistory != "" {
		fmt.Fprintln(stderr, "--mock conflicts with --record-history")
		return exitUsage
	}
	if opts.historyPath != "" && (opts.mock || opts.recordHistory != "") {
		fmt.Fprintln(stderr, "--history conflicts with --mock and --record-history")
		return exitUsage
	}
	cfg, ok := chatConfig(r.environ, opts, stderr)
	if !ok {
		return exitInternal
	}
	if opts.historyPath != "" {
		return r.runHistoryChat(ctx, cfg, opts, stdout, stderr)
	}
	if opts.mock {
		return r.runMockChatContext(ctx, cfg, stdout, stderr)
	}
	if opts.transport == automation.TransportEventSub {
		return r.runServiceChat(ctx, cfg, opts, stdout, stderr)
	}
	return r.runLiveChatSessionContext(ctx, cfg, opts, stdout, stderr)
}

// runMockChatContext drives the shell against the built-in mock chat source,
// which needs no credentials and no network. It is how the UI is exercised
// without a Twitch account.
func (r *runner) runMockChatContext(ctx context.Context, cfg config.Config, stdout, stderr io.Writer) exitCode {
	logger, closeLog, ok := parse.OpenDebug(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(ctx, "cli.chat.start",
		slog.Bool("mock", true),
		slog.Int("channel_count", len(cfg.Chat.DefaultChannels)),
	)
	if err := shellExit(app.RunMockWithOptions(stdout, cfg.Shell(), r.withNotifier(app.ClientOptions{DebugLogger: logger, Context: ctx, Preferences: cfg.PreferencesFile()}))); err != nil {
		newChatSessionLog(cfg, logger, stderr).shellFailed(ctx, "mock chat", err)
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", true))
	return exitOK
}

// shellExit drops a frame write the terminal refused (EAGAIN on a tty left
// non-blocking, EIO or EPIPE after a hangup). Bubble Tea v2.1.3 and later
// return it from Program.Run after a normal quit; earlier releases dropped it,
// and docs/automation.md keeps exit 1 for a terminal UI that fails.
func shellExit(err error) error {
	if pathErr, ok := errors.AsType[*os.PathError](err); ok && pathErr.Op == "write" &&
		(errors.Is(pathErr.Err, syscall.EAGAIN) || errors.Is(pathErr.Err, syscall.EIO) || errors.Is(pathErr.Err, syscall.EPIPE)) {
		return nil
	}
	return err
}
