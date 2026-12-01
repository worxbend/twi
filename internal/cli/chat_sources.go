package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/twitch"
)

// runHistoryChat runs the TUI over the recorded history at opts.historyPath;
// opts.allowSend adds the acknowledged sender of opts.account.
func (r *runner) runHistoryChat(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) exitCode {
	source, err := livechat.NewHistorySource(ctx, r.historySourceOpener(opts.historyPath), cfg.Chat.DefaultChannels, cfg.Chat.ScrollbackLimit)
	if err != nil {
		fmt.Fprintf(stderr, "history attachment: %s\n", config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	defer source.Close()
	var display livechat.Source = source
	if opts.allowSend {
		sender, code := r.chatSender(ctx, cfg, opts.account, stderr)
		if sender == nil {
			return code
		}
		display = &historySendingSource{HistorySource: source, acknowledgedSender: sender}
		cfg.Twitch.Username = sender.delivery.Identity().Login
	}
	if err := r.runLiveChat(stdout, cfg, display, app.ClientOptions{Context: ctx, SourceDetail: "local history"}); err != nil {
		fmt.Fprintf(stderr, "history chat: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	return exitOK
}

func (r *runner) runServiceChat(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) (result exitCode) {
	channels, err := recordedChannels(cfg, opts.recordHistory)
	if err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	recorder, closeRecorder, err := r.openChatRecorder(ctx, opts.recordHistory, channels, opts.transport)
	if err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	defer func() {
		if err := closeRecorder(); err != nil {
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			result = exitLocalIO
		}
	}()
	source, err := livechat.NewServiceSource(ctx, func(parent context.Context) (*chatservice.Service, error) {
		return r.openReader(parent, ReaderRequest{Account: opts.account, Channels: cfg.Chat.DefaultChannels, ConfigPath: opts.configPath, Transport: opts.transport, ConnectTimeout: defaultConnectTimeout})
	}, opts.transport, recorder)
	if err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return classifyDataError(err)
	}
	defer source.Close()
	if login := source.Identity().Login; login != "" {
		cfg.Twitch.Username = login
	}
	var display livechat.Source = source
	if opts.allowSend {
		sender, code := r.chatSender(ctx, cfg, opts.account, stderr)
		if sender == nil {
			return code
		}
		display = &serviceSendingSource{ServiceSource: source, acknowledgedSender: sender}
	}
	if err := r.runLiveChat(stdout, cfg, display, app.ClientOptions{Context: ctx, Recorder: recorder, SourceDetail: "Twitch " + string(opts.transport)}); err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	return exitOK
}

// recordedChannels parses the configured selection when path records.
// An empty path records nothing, so the names stay unparsed.
func recordedChannels(cfg config.Config, path string) ([]twitch.Channel, error) {
	if path == "" {
		return nil, nil
	}
	return cfg.Chat.Channels()
}

// openChatRecorder opens the --record-history store at path and a capture
// recorder over it. It returns a nil recorder and a no-op close when path is
// empty. closeRecorder ends capture, then closes the store.
func (d historyDeps) openChatRecorder(ctx context.Context, path string, channels []twitch.Channel, transport automation.Transport) (recorder livechat.Recorder, closeRecorder func() error, err error) {
	if path == "" {
		return nil, func() error { return nil }, nil
	}
	store, err := d.openHistoryWriter(path)
	if err != nil {
		return nil, nil, err
	}
	rec, err := capture.Open(ctx, store, channels, transport, capture.Options{SessionPrefix: "tui-"})
	if err != nil {
		return nil, nil, errors.Join(err, store.Close())
	}
	return rec, func() error { return errors.Join(rec.Close(), store.Close()) }, nil
}

type acknowledgedSender struct {
	delivery *producer.Service
	mu       sync.Mutex
}

func (s *acknowledgedSender) Send(ctx context.Context, request livechat.SendRequest) (livechat.SendResult, error) {
	if request.Action {
		return livechat.SendResult{}, errors.New("acknowledged Helix sender does not support /me actions")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	receipt, outcome := s.delivery.Deliver(ctx, producer.Message{Channel: request.Channel, Text: request.Text, Reply: request.ReplyToMessageID})
	result := livechat.SendResult{MessageID: receipt.MessageID, Detail: receipt.Status}
	if !outcome.Failed() {
		result.AcceptedAt = receipt.ObservedAt
		return result, nil
	}
	if receipt.DropReason != nil {
		result.Detail, result.RateLimited = receipt.DropReason.Message, receipt.DropReason.Code == "rate_limited"
	}
	if result.RateLimited {
		return result, twitch.ErrRateLimited
	}
	return result, errors.New("Twitch send " + receipt.Status + ": " + config.RedactDisplayValue(result.Detail))
}

// chatSender loads the saved credentials of account into a copy of cfg and
// builds the acknowledged sender. It reports failures on stderr: a credential
// load is local storage on every chat path; sender setup keeps the producer
// class.
func (r *runner) chatSender(ctx context.Context, cfg config.Config, account string, stderr io.Writer) (*acknowledgedSender, exitCode) {
	status, err := r.applyAccountCredentials(ctx, &cfg, account)
	if err != nil {
		fmt.Fprintf(stderr, "load credentials: %s\n", config.RedactDisplayValue(err.Error()))
		return nil, exitLocalIO
	}
	sender, err := r.newAcknowledgedSender(ctx, cfg, status)
	if err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return nil, classifyProducerError(err)
	}
	return sender, exitOK
}

// newAcknowledgedSender takes cfg and status from one credential resolution;
// resolving again would mark the applied saved token as shadowed and drop the
// sender's Reload and Persist (CLI-005).
func (d dataDeps) newAcknowledgedSender(ctx context.Context, cfg config.Config, status credentials.Resolution) (*acknowledgedSender, error) {
	delivery, err := d.openDelivery(ctx, cfg, status, DeliverySettings{Transport: automation.TransportHelix, Auth: "user", Rate: "wait", RequestTimeout: defaultRequestTimeout, ConnectTimeout: defaultConnectTimeout})
	if err != nil {
		return nil, err
	}
	return &acknowledgedSender{delivery: delivery}, nil
}

// withAcknowledgedSends routes the live IRC source's sends through the
// acknowledged Helix sender, closing source when it fails. The wrapper embeds
// the concrete *livechat.IRCSource because the TUI probes its source for
// optional capabilities (moderation, membership, reconnect, channel joins); a
// wrapper around the livechat.Source interface would hide them.
func (d dataDeps) withAcknowledgedSends(ctx context.Context, source livechat.Source, cfg config.Config, status credentials.Resolution, stderr io.Writer) (livechat.Source, exitCode) {
	sender, err := d.newAcknowledgedSender(ctx, cfg, status)
	if err != nil {
		_ = source.Close()
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return nil, classifyProducerError(err)
	}
	ircSource, ok := source.(*livechat.IRCSource)
	if !ok {
		_ = source.Close()
		fmt.Fprintln(stderr, "acknowledged sends require the shared IRC source")
		return nil, exitUsage
	}
	return &ircSendingSource{IRCSource: ircSource, sender: sender}, exitOK
}

// historySourceOpener opens the local history at path read-only for the chat
// UI's history source.
func (d historyDeps) historySourceOpener(path string) livechat.HistoryOpener {
	return func() (livechat.HistoryStore, error) {
		store, err := d.openHistoryReader(path)
		if err != nil {
			// A nil HistoryReadStore must stay a nil HistoryStore.
			return nil, err
		}
		return store, nil
	}
}

type historySendingSource struct {
	*livechat.HistorySource
	*acknowledgedSender
}
type serviceSendingSource struct {
	*livechat.ServiceSource
	*acknowledgedSender
}
type ircSendingSource struct {
	*livechat.IRCSource
	sender *acknowledgedSender
}

func (s *ircSendingSource) Send(ctx context.Context, request livechat.SendRequest) (livechat.SendResult, error) {
	return s.sender.Send(ctx, request)
}
