package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
	"golang.org/x/term"
)

const maxProduceRecord = 64 * 1024

var errRecordTooLarge = errors.New("input record exceeds 64 KiB")

type producerAuth struct {
	transport   automation.Transport
	authMode    automation.Authorization
	senderLogin string
	sharedChat  SharedChat
}

type producerInput struct {
	messages    parse.StringList
	files       parse.StringList
	inputFormat InputFormat
	delimiter   Delimiter
	reply       string
	action      bool
	skipEmpty   bool
	broadcast   bool
}

type producerOptions struct {
	dataOptions
	producerAuth
	producerInput
	onError  OnError
	rate     RateMode
	dryRun   bool
	interval time.Duration
	timeout  time.Duration
	duration time.Duration
}

func addProducerFlags(fs *flag.FlagSet, o *producerOptions) {
	dataflags.AddFlags(fs, &o.dataOptions, false)
	fs.StringVar((*string)(&o.transport), "transport", string(automation.TransportHelix), "send transport: helix (acknowledged) or irc (explicit, unconfirmed)")
	fs.StringVar((*string)(&o.authMode), "auth", string(automation.AuthorizationUser), "authorization: user token, or app token with --sender over Helix")
	fs.StringVar(&o.senderLogin, "sender", "", "app-token sender `login`; required by --auth app")
	fs.StringVar((*string)(&o.sharedChat), "shared-chat", "", "app-token delivery: source or all; --auth app sends source when unset")
	fs.BoolVar(&o.action, "action", false, "send lines as IRC /me actions; requires --transport irc")
	fs.Var(&o.messages, "message", "message `text`; repeatable, sent in order, all validated first; excludes --file")
	fs.Var(&o.messages, "m", "message `text`; repeatable, sent in order, all validated first; excludes --file")
	fs.Var(&o.files, "file", "input file `path`, - for stdin once; repeatable, read in order")
	fs.StringVar((*string)(&o.inputFormat), "input-format", string(InputLines), "lines, one message per line, or jsonl, one producer-input-v1 record per line")
	fs.StringVar((*string)(&o.delimiter), "delimiter", string(DelimiterNewline), "line record delimiter: newline or nul; lines input only")
	fs.StringVar(&o.reply, "reply-to", "", "reply parent message `id`; not with jsonl input or more than one channel")
	fs.StringVar((*string)(&o.onError), "on-error", string(OnErrorStop), "after a failed record: stop, or continue with the next; a mixed batch exits 8")
	fs.StringVar((*string)(&o.rate), "rate-limit", string(RateWait), "wait for a send permit, or fail to refuse the record locally (exit 5)")
	fs.BoolVar(&o.skipEmpty, "skip-empty", false, "skip empty records instead of failing them as invalid input")
	fs.BoolVar(&o.broadcast, "broadcast", false, "send every line record to each selected channel; needed for more than one")
	fs.BoolVar(&o.dryRun, "dry-run", false, "validate and route only: no credentials, no sends, validated receipts")
	fs.DurationVar(&o.interval, "min-interval", 0, "extra wait between sends to one channel; cannot relax Twitch limits")
	fs.DurationVar(&o.timeout, "request-timeout", defaultRequestTimeout, "timeout for each Twitch API call and chat send; an expired send is unknown (exit 4)")
	fs.DurationVar(&o.duration, "duration", 0, "deadline for the whole batch, rate waits and input reads included")
	parse.SetUsage(fs, produceSynopsis)
}

// parseProducer parses the `twi produce` command line. A non-nil error has
// already been reported: parse.ErrHelp after help, any other after a usage error.
func parseProducer(args []string, stdout, stderr io.Writer) (producerOptions, error) {
	var o producerOptions
	fs := flag.NewFlagSet("produce", flag.ContinueOnError)
	addProducerFlags(fs, &o)
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return o, err
	}
	if err := validateProducerOptions(fs, &o); err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return o, parse.ErrUsage
	}
	return o, nil
}

func validateProducerOptions(fs *flag.FlagSet, o *producerOptions) error {
	if fs.NArg() != 0 {
		return errors.New("stray positional arguments")
	}
	if err := dataflags.Validate(&o.dataOptions); err != nil {
		return err
	}
	if err := validateProducerAuth(&o.producerAuth); err != nil {
		return err
	}
	return validateProducerInputOptions(*o)
}

func validateProducerAuth(a *producerAuth) error {
	if err := cmp.Or(
		oneOf("--transport", a.transport, automation.TransportHelix, automation.TransportIRC),
		oneOf("--auth", a.authMode, automation.AuthorizationUser, automation.AuthorizationApp),
	); err != nil {
		return err
	}
	if a.authMode != automation.AuthorizationApp {
		if a.senderLogin != "" || a.sharedChat != "" {
			return errors.New("sender/shared-chat options require --auth app")
		}
		return nil
	}
	if a.transport != automation.TransportHelix || a.senderLogin == "" {
		return errors.New("app sending requires Helix and explicit --sender")
	}
	if a.sharedChat == "" {
		a.sharedChat = SharedChatSource
	}
	if err := oneOf("--shared-chat", a.sharedChat, SharedChatSource, SharedChatAll); err != nil {
		return err
	}
	channel, err := twitch.ParseChannel(a.senderLogin)
	if err != nil {
		return errors.New("invalid app sender login")
	}
	a.senderLogin = channel.String()
	return nil
}

func validateProducerInputOptions(o producerOptions) error {
	if o.action && (o.transport != automation.TransportIRC || o.inputFormat == InputJSONL) {
		return errors.New("--action requires IRC lines input; JSONL uses per-record action")
	}
	if len(o.messages) > 0 && len(o.files) > 0 {
		return errors.New("--message and --file are mutually exclusive")
	}
	if err := cmp.Or(
		oneOf("--input-format", o.inputFormat, InputLines, InputJSONL),
		oneOf("--delimiter", o.delimiter, DelimiterNewline, DelimiterNUL),
		oneOf("--on-error", o.onError, OnErrorStop, OnErrorContinue),
		oneOf("--rate-limit", o.rate, RateWait, RateFail),
	); err != nil {
		return err
	}
	if o.timeout <= 0 || o.interval < 0 || o.duration < 0 {
		return errors.New("invalid producer duration")
	}
	if o.inputFormat == InputJSONL && (o.broadcast || o.reply != "" || o.delimiter != DelimiterNewline || len(o.messages) > 0) {
		return errors.New("JSONL conflicts with broadcast, reply-to, delimiter, or message")
	}
	if o.inputFormat == InputLines && (len(o.Channels) == 0 || len(o.Channels) > 1 && !o.broadcast) {
		return errors.New("lines require one channel or explicit --broadcast")
	}
	if o.reply != "" && len(o.Channels) > 1 {
		return errors.New("reply-to cannot broadcast")
	}
	if first := slices.Index(o.files, "-"); first >= 0 && slices.Contains(o.files[first+1:], "-") {
		return errors.New("stdin may appear only once")
	}
	return nil
}
func validateProducerInput(raw []byte, o producerOptions) (automation.ProducerInput, []string, error) {
	var input automation.ProducerInput
	if len(raw) > maxProduceRecord {
		return input, nil, errRecordTooLarge
	}
	if !utf8.Valid(raw) {
		return input, nil, errors.New("invalid UTF-8")
	}
	if o.inputFormat == InputJSONL {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			return input, nil, errors.New("invalid JSONL record")
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return input, nil, errors.New("trailing JSON content")
		}
	} else {
		input.Text = string(raw)
		input.Reply = o.reply
		input.Action = o.action
	}
	if input.Action && o.transport != automation.TransportIRC {
		return input, nil, errors.New("action messages require explicit --transport irc")
	}
	if err := producer.ValidateMessage(input.Text, input.Reply, input.Action); err != nil {
		return input, nil, err
	}
	if len(input.ClientID) > producer.MaxIdentifierBytes || textsafe.NeedsSanitizing(input.ClientID) {
		return input, nil, errors.New("invalid record identifier")
	}
	channels := []string(o.Channels)
	if o.inputFormat == InputJSONL {
		if input.Channel == "" {
			if len(channels) != 1 {
				return input, nil, errors.New("JSONL requires channel or one default channel")
			}
			input.Channel = channels[0]
		}
		selected, err := twitch.ParseChannel(input.Channel)
		if err != nil {
			return input, nil, err
		}
		input.Channel = selected.String()
		if len(channels) > 0 && !slices.Contains(channels, input.Channel) {
			return input, nil, errors.New("record channel outside allowlist")
		}
		channels = []string{input.Channel}
	}
	return input, channels, nil
}

func (r *runner) runProduce(ctx context.Context, in invocation) exitCode {
	ctx, stopReading := context.WithCancel(ctx)
	defer stopReading()
	o, err := parseProducer(in.args, in.stdout, in.stderr)
	if err != nil {
		return parse.Exit(err)
	}
	if o.duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.duration)
		defer cancel()
	}
	stdout, stderr := dataflags.Streams(ctx, in.stdout, in.stderr)
	if len(o.messages) == 0 && (len(o.files) == 0 || slices.Contains(o.files, "-")) {
		if f, ok := in.stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", errors.New("provide --message, --file, or piped stdin"))
			return exitUsage
		}
	}
	// Explicit finite arguments are validated before any authentication or send.
	for _, message := range o.messages {
		if _, _, err := validateProducerInput([]byte(message), o); err != nil {
			dataflags.Diagnostic(stderr, o.dataOptions, "invalid_input", err)
			return exitUsage
		}
	}
	batch := &produceBatch{o: o, receipts: receiptWriter{out: stdout, format: o.Format}, stderr: stderr}
	if !o.dryRun {
		cfg, err := config.Load(r.environ, config.Overrides{ConfigPath: o.ConfigPath})
		if err != nil {
			dataflags.Diagnostic(stderr, o.dataOptions, "config_error", err)
			return exitLocalIO
		}
		credentialStatus, err := r.applyAccountCredentials(ctx, &cfg, o.Account)
		if err != nil {
			dataflags.Diagnostic(stderr, o.dataOptions, "credentials_error", err)
			return exitLocalIO
		}
		if strings.TrimSpace(cfg.Twitch.ClientID) == "" || o.authMode == automation.AuthorizationApp && !cfg.Twitch.ClientSecret.Present() || o.authMode != automation.AuthorizationApp && !cfg.Twitch.OAuthToken.Present() {
			dataflags.Diagnostic(stderr, o.dataOptions, "credentials_missing", errors.New("producer requires OAuth token and Twitch client ID; run twi login --capability chat-send"))
			return exitAuth
		}
		if batch.delivery, err = r.openDelivery(ctx, cfg, credentialStatus, o.deliverySettings()); err != nil {
			code := classifyProducerError(err)
			dataflags.Diagnostic(stderr, o.dataOptions, deliveryOpenDiagnosticCode(code), err)
			return code
		}
		defer batch.delivery.Close()
	}
	return batch.finish(ctx, batch.run(ctx, in.stdin))
}

func deliveryOpenDiagnosticCode(code exitCode) string {
	switch code {
	case exitAuth:
		return "auth_failed"
	case exitLocalIO:
		return "credentials_error"
	default:
		return "connection_failed"
	}
}
