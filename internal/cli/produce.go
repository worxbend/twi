package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
	"golang.org/x/term"
)

const maxProduceRecord = 64 * 1024

var errRecordTooLarge = errors.New("input record exceeds 64 KiB")

type producerOptions struct {
	transport                         automation.Transport
	authMode, senderLogin, sharedChat string
	dataOptions
	messages, files                              stringList
	inputFormat, delimiter, reply, onError, rate string
	action, skipEmpty, broadcast, dryRun         bool
	interval, timeout, duration                  time.Duration
}
type producerInput struct {
	Channel  string `json:"channel"`
	Text     string `json:"text"`
	Reply    string `json:"reply_to_message_id,omitempty"`
	ClientID string `json:"client_id,omitempty"`
	Action   bool   `json:"action,omitempty"`
}

func parseProducer(args []string, stdout, stderr io.Writer) (producerOptions, exitCode, bool) {
	var o producerOptions
	fs := flag.NewFlagSet("produce", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addDataFlags(fs, &o.dataOptions, false)
	fs.StringVar((*string)(&o.transport), "transport", string(automation.TransportHelix), "send transport: helix or explicit unconfirmed irc")
	fs.StringVar(&o.authMode, "auth", "user", "authorization: user or app")
	fs.StringVar(&o.senderLogin, "sender", "", "explicit app-token sender login")
	fs.StringVar(&o.sharedChat, "shared-chat", "", "app-token delivery: source or all (default source)")
	fs.BoolVar(&o.action, "action", false, "IRC action message; requires --transport irc")
	fs.Var(&o.messages, "message", "explicit message; repeatable")
	fs.Var(&o.messages, "m", "explicit message; repeatable")
	fs.Var(&o.files, "file", "input file; repeatable; - for stdin")
	fs.StringVar(&o.inputFormat, "input-format", "lines", "lines or jsonl")
	fs.StringVar(&o.delimiter, "delimiter", "newline", "newline or nul")
	fs.StringVar(&o.reply, "reply-to", "", "reply parent ID")
	fs.StringVar(&o.onError, "on-error", "stop", "stop or continue")
	fs.StringVar(&o.rate, "rate-limit", "wait", "wait or fail")
	fs.BoolVar(&o.skipEmpty, "skip-empty", false, "skip empty lines")
	fs.BoolVar(&o.broadcast, "broadcast", false, "explicit multi-channel fan-out")
	fs.BoolVar(&o.dryRun, "dry-run", false, "validate without authentication or sending")
	fs.DurationVar(&o.interval, "min-interval", 0, "additional per-channel send interval")
	fs.DurationVar(&o.timeout, "request-timeout", defaultRequestTimeout, "timeout for each Twitch API call and chat send")
	fs.DurationVar(&o.duration, "duration", 0, "maximum total producer duration")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: twi produce -t CHANNEL [-m TEXT | --file PATH] [--dry-run]")
		fs.PrintDefaults()
	}

	var parseOutput bytes.Buffer
	fs.SetOutput(&parseOutput)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fs.Usage()
			return o, exitOK, false
		}
		_, _ = io.Copy(stderr, &parseOutput)
		return o, exitUsage, false
	}
	fs.SetOutput(stderr)
	invalid := func(message string) (producerOptions, exitCode, bool) {
		dataDiagnostic(stderr, o.dataOptions, "invalid_arguments", errors.New(message))
		return o, exitUsage, false
	}
	if fs.NArg() != 0 {
		return invalid("stray positional arguments")
	}
	if err := validateDataOptions(&o.dataOptions); err != nil {
		return invalid(err.Error())
	}
	if o.transport != automation.TransportHelix && o.transport != automation.TransportIRC || o.authMode != "user" && o.authMode != "app" {
		return invalid("transport must be helix or irc; auth must be user or app")
	}
	if o.authMode == "app" {
		if o.transport != automation.TransportHelix || o.senderLogin == "" {
			return invalid("app sending requires Helix and explicit --sender")
		}
		if o.sharedChat == "" {
			o.sharedChat = "source"
		}
		if o.sharedChat != "source" && o.sharedChat != "all" {
			return invalid("shared-chat must be source or all")
		}
		if channel, err := twitch.ParseChannel(o.senderLogin); err != nil {
			return invalid("invalid app sender login")
		} else {
			o.senderLogin = channel.String()
		}
	} else if o.senderLogin != "" || o.sharedChat != "" {
		return invalid("sender/shared-chat options require --auth app")
	}
	if o.action && (o.transport != automation.TransportIRC || o.inputFormat == "jsonl") {
		return invalid("--action requires IRC lines input; JSONL uses per-record action")
	}
	if len(o.messages) > 0 && len(o.files) > 0 {
		return invalid("--message and --file are mutually exclusive")
	}
	if o.inputFormat != "lines" && o.inputFormat != "jsonl" || o.delimiter != "newline" && o.delimiter != "nul" || o.onError != "stop" && o.onError != "continue" || o.rate != "wait" && o.rate != "fail" {
		return invalid("unsupported producer option")
	}
	if o.timeout <= 0 || o.interval < 0 || o.duration < 0 {
		return invalid("invalid producer duration")
	}
	if o.inputFormat == "jsonl" && (o.broadcast || o.reply != "" || o.delimiter != "newline" || len(o.messages) > 0) {
		return invalid("JSONL conflicts with broadcast, reply-to, delimiter, or message")
	}
	if o.inputFormat == "lines" && (len(o.channels) == 0 || len(o.channels) > 1 && !o.broadcast) {
		return invalid("lines require one channel or explicit --broadcast")
	}
	if o.reply != "" && len(o.channels) > 1 {
		return invalid("reply-to cannot broadcast")
	}
	if first := slices.Index(o.files, "-"); first >= 0 && slices.Contains(o.files[first+1:], "-") {
		return invalid("stdin may appear only once")
	}
	return o, exitOK, true
}
func validateProducerInput(raw []byte, o producerOptions) (producerInput, []string, error) {
	var input producerInput
	if len(raw) > maxProduceRecord {
		return input, nil, errRecordTooLarge
	}
	if !utf8.Valid(raw) {
		return input, nil, errors.New("invalid UTF-8")
	}
	if o.inputFormat == "jsonl" {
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
	channels := []string(o.channels)
	if o.inputFormat == "jsonl" {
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

func (r *runner) runProduce(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) exitCode {
	ctx, stopReading := context.WithCancel(ctx)
	defer stopReading()
	o, code, ok := parseProducer(args, stdout, stderr)
	if !ok {
		return code
	}
	if err := validateAccount(o.account); err != nil {
		dataDiagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return exitUsage
	}
	if o.duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.duration)
		defer cancel()
	}
	stdout, stderr = dataStreams(ctx, stdout, stderr)
	if len(o.messages) == 0 && (len(o.files) == 0 || slices.Contains(o.files, "-")) {
		if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			dataDiagnostic(stderr, o.dataOptions, "invalid_arguments", errors.New("provide --message, --file, or piped stdin"))
			return exitUsage
		}
	}
	// Explicit finite arguments are validated before any authentication or send.
	for _, message := range o.messages {
		if _, _, err := validateProducerInput([]byte(message), o); err != nil {
			dataDiagnostic(stderr, o.dataOptions, "invalid_input", err)
			return exitUsage
		}
	}
	batch := &produceBatch{o: o, receipts: receiptWriter{out: stdout, format: o.format}, stderr: stderr}
	if !o.dryRun {
		cfg, err := config.Load(r.environ, config.Overrides{ConfigPath: o.configPath})
		if err != nil {
			dataDiagnostic(stderr, o.dataOptions, "config_error", err)
			return exitLocalIO
		}
		credentialStatus, err := r.applyAccountCredentials(ctx, &cfg, o.account)
		if err != nil {
			dataDiagnostic(stderr, o.dataOptions, "credentials_error", err)
			return exitLocalIO
		}
		if strings.TrimSpace(cfg.Twitch.ClientID) == "" || o.authMode == "app" && !cfg.Twitch.ClientSecret.Present() || o.authMode != "app" && !cfg.Twitch.OAuthToken.Present() {
			dataDiagnostic(stderr, o.dataOptions, "credentials_missing", errors.New("producer requires OAuth token and Twitch client ID; run twi login --capability chat-send"))
			return exitAuth
		}
		if batch.delivery, err = r.openDelivery(ctx, cfg, credentialStatus, o.deliverySettings()); err != nil {
			dataDiagnostic(stderr, o.dataOptions, "auth_failed", err)
			return classifyProducerError(err)
		}
		defer batch.delivery.Close()
	}
	return batch.finish(ctx, batch.run(ctx, stdin))
}
