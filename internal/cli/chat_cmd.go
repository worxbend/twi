package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
)

// chatOptions is the parsed command line of `twi chat`.
type chatOptions struct {
	allowSend     bool
	account       string
	recordHistory string
	historyPath   string
	transport     automation.Transport
	channels      channelFlags
	configPath    string
	mock          bool
	debugFlags    debugFlagOptions
}

// parseChatFlags parses the `twi chat` command line. ok is false when the
// caller should return code immediately.
func parseChatFlags(args []string, stderr io.Writer) (opts chatOptions, code exitCode, ok bool) {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Var(&opts.channels, "channel", "Twitch channel to join; repeat for multiple channels")
	fs.Var(&opts.channels, "channels", "comma-separated Twitch channels to join (adds to --channel)")
	addConfigFlag(fs, &opts.configPath)
	fs.StringVar(&opts.account, "account", "", "explicit named credential account")
	fs.BoolVar(&opts.allowSend, "allow-send", false, "enable separately authenticated acknowledged Helix sends")
	fs.StringVar((*string)(&opts.transport), "transport", string(automation.TransportIRC), "live reader transport: irc or eventsub")
	fs.StringVar(&opts.historyPath, "history", "", "attach read-only to recorded history; does not start a recorder")
	fs.StringVar(&opts.recordHistory, "record-history", "", "record observed TUI chat to a private history database")
	fs.BoolVar(&opts.mock, "mock", false, "run against the built-in mock chat source")
	addDebugFlags(fs, &opts.debugFlags)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, exitOK, false
		}
		return opts, exitUsage, false
	}
	if opts.transport != automation.TransportIRC && opts.transport != automation.TransportEventSub {
		fmt.Fprintln(stderr, "transport must be irc or eventsub")
		return opts, exitUsage, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "unexpected chat positional arguments")
		return opts, exitUsage, false
	}
	return opts, exitOK, true
}

// chatConfig loads the effective configuration for `twi chat`; config.Load
// applies any channels named on the command line over the configured defaults.
func chatConfig(environ []string, opts chatOptions, stderr io.Writer) (config.Config, bool) {
	overrides := config.Overrides{
		ConfigPath: opts.configPath,
		Channels:   []string(opts.channels),
	}
	applyDebugFlagOverrides(&overrides, opts.debugFlags)
	return loadSessionConfigOrReport(environ, overrides, stderr)
}

func (r *runner) runChatContext(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	opts, code, ok := parseChatFlags(args, stderr)
	if !ok {
		return code
	}
	if err := r.selectAccount(opts.account); err != nil {
		fmt.Fprintln(stderr, err)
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
		return r.runHistoryChat(ctx, cfg, opts.historyPath, stdout, stderr, opts.allowSend)
	}
	if opts.mock {
		return runMockChatContext(ctx, cfg, r.environ, stdout, stderr)
	}
	if opts.transport == automation.TransportEventSub {
		return r.runServiceChat(ctx, cfg, opts, stdout, stderr)
	}
	return r.runLiveChatSessionContext(ctx, cfg, stdout, stderr, opts)
}

// runMockChatContext drives the shell against the built-in mock chat source,
// which needs no credentials and no network. It is how the UI is exercised
// without a Twitch account.
func runMockChatContext(ctx context.Context, cfg config.Config, environ []string, stdout, stderr io.Writer) exitCode {
	logger, closeLog, ok := openDebugLoggerOrReport(cfg, environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(ctx, "cli.chat.start",
		slog.Bool("mock", true),
		slog.Int("channel_count", len(cfg.DefaultChannels)),
	)
	if err := app.RunMockWithOptions(stdout, cfg, withDesktopNotifier(app.ClientOptions{DebugLogger: logger, Context: ctx})); err != nil {
		logger.Log(ctx, "cli.chat.failed", slog.String("error", err.Error()))
		fmt.Fprintf(stderr, "mock chat: %v\n", err)
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", true))
	return exitOK
}
