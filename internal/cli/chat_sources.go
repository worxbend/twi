package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// chatSessionLog reports a chat session's failures on its debug log and
// stderr. It is the session's credentials.SecretSink: credentials the
// session loads, and tokens its refreshes install, after the log opened are
// redacted from both from then on.
type chatSessionLog struct {
	logger debuglog.Logger
	stderr io.Writer

	mu sync.Mutex
	// redactor starts as cfg's redactChatError redactor and only grows.
	redactor secret.Redactor
}

func newChatSessionLog(cfg config.Config, logger debuglog.Logger, stderr io.Writer) *chatSessionLog {
	return &chatSessionLog{logger: logger, stderr: stderr, redactor: parse.TwitchRedactor(cfg)}
}

// AddSecrets registers secrets with the debug log and the stderr redaction.
// It is safe for concurrent use: a reader refresh may call it mid-session.
func (l *chatSessionLog) AddSecrets(secrets ...secret.Secret) {
	l.logger.AddSecrets(secrets...)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.redactor = l.redactor.With(secrets...)
}

// learnCredentials registers the credentials loaded for the session with
// AddSecrets.
func (l *chatSessionLog) learnCredentials(loaded config.TwitchConfig) {
	l.AddSecrets(loaded.OAuthToken, loaded.RefreshToken, loaded.ClientSecret)
}

// fail logs err as cli.chat.failed and reports it on stderr.
func (l *chatSessionLog) fail(ctx context.Context, prefix string, err error) {
	l.logger.Log(ctx, "cli.chat.failed", debuglog.Err("error", err))
	l.report(prefix, err)
}

// shellFailed is fail for the error a chat shell run ended with, but prints
// nothing once ctx is done: a signal stopped the shell and main exits 129,
// 130 or 143 for it.
func (l *chatSessionLog) shellFailed(ctx context.Context, prefix string, err error) {
	if ctx.Err() == nil {
		l.fail(ctx, prefix, err)
		return
	}
	l.logger.Log(ctx, "cli.chat.failed", debuglog.Err("error", err))
}

// report prints err on stderr, after prefix when set, redacted as
// redactChatError does with every secret the session has learned.
func (l *chatSessionLog) report(prefix string, err error) {
	l.mu.Lock()
	redactor := l.redactor
	l.mu.Unlock()
	message := redactChatErrorWith(redactor, err)
	if prefix != "" {
		fmt.Fprintf(l.stderr, "%s: %s\n", prefix, message)
		return
	}
	fmt.Fprintln(l.stderr, message)
}

// runHistoryChat runs the TUI over the recorded history at opts.historyPath;
// opts.allowSend adds the acknowledged sender of opts.account.
func (r *runner) runHistoryChat(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) exitCode {
	logger, closeLog, ok := parse.OpenDebug(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	session := newChatSessionLog(cfg, logger, stderr)
	logger.Log(ctx, "cli.chat.start", slog.Bool("mock", false), slog.String("source", "history"), slog.Int("channel_count", len(cfg.Chat.DefaultChannels)))
	source, err := livechat.NewHistorySource(ctx, r.historySourceOpener(ctx, opts.historyPath), cfg.Chat.DefaultChannels, cfg.Chat.ScrollbackLimit)
	if err != nil {
		session.fail(ctx, "history attachment", err)
		return exitLocalIO
	}
	defer func() { _ = source.Close() }()
	clientOpts := r.withNotifier(app.ClientOptions{Context: ctx, DebugLogger: logger, Preferences: cfg.PreferencesFile(), SourceDetail: "local history"})
	if opts.allowSend {
		sender, code := r.chatSender(ctx, cfg, opts.account, nil, session)
		if sender == nil {
			logger.Log(ctx, "cli.chat.failed", slog.Int("exit_code", int(code)))
			return code
		}
		defer func() { _ = sender.Close() }()
		clientOpts.Sender = sender
		cfg.Twitch.Username = sender.delivery.Identity().Login
	}
	if err := r.runLiveChat(stdout, cfg, source, clientOpts); err != nil {
		session.shellFailed(ctx, "history chat", err)
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", false), slog.String("source", "history"))
	return exitOK
}

func (r *runner) runServiceChat(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) (result exitCode) {
	logger, closeLog, ok := parse.OpenDebug(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	session := newChatSessionLog(cfg, logger, stderr)
	logger.Log(ctx, "cli.chat.start", slog.Bool("mock", false), slog.String("source", string(opts.transport)), slog.Int("channel_count", len(cfg.Chat.DefaultChannels)))
	channels, err := eventSubChatChannels(cfg)
	if err != nil {
		session.fail(ctx, "", err)
		return exitUsage
	}
	recorder, closeRecorder, err := r.openChatRecorder(ctx, opts.recordHistory, channels, opts.transport)
	if err != nil {
		session.fail(ctx, "", err)
		return exitLocalIO
	}
	defer func() {
		if err := closeRecorder(); err != nil {
			session.report("", err)
			result = exitLocalIO
		}
	}()
	// Every reader the TUI opens and its --allow-send sender, which sends as
	// the same account, share the first reader's token manager (ADR 0010).
	chatAuth := &SessionAuth{}
	source, err := livechat.NewServiceSource(ctx, func(parent context.Context) (*chatservice.Service, error) {
		return r.openReader(parent, ReaderRequest{Account: opts.account, Channels: cfg.Chat.DefaultChannels, ConfigPath: opts.configPath, Transport: opts.transport, ConnectTimeout: dataflags.DefaultConnectTimeout, Interactive: true, Secrets: session, Logger: logger, Session: chatAuth})
	}, opts.transport, recorder)
	if err != nil {
		session.fail(ctx, "", err)
		return classifyDataError(err)
	}
	defer func() { _ = source.Close() }()
	if login := source.Identity().Login; login != "" {
		cfg.Twitch.Username = login
	}
	clientOpts := r.withNotifier(app.ClientOptions{Context: ctx, DebugLogger: logger, Preferences: cfg.PreferencesFile(), Recorder: recorder, SourceDetail: "Twitch " + string(opts.transport)})
	if opts.allowSend {
		sender, code := r.chatSender(ctx, cfg, opts.account, chatAuth.held(), session)
		if sender == nil {
			logger.Log(ctx, "cli.chat.failed", slog.Int("exit_code", int(code)))
			return code
		}
		defer func() { _ = sender.Close() }()
		clientOpts.Sender = sender
	}
	if err := r.runLiveChat(stdout, cfg, source, clientOpts); err != nil {
		session.shellFailed(ctx, "", err)
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", false), slog.String("source", string(opts.transport)))
	return exitOK
}

// eventSubChatChannels is the configured selection of `twi chat --transport
// eventsub`, checked before anything opens: every name valid, and no more
// than one EventSub session reads.
func eventSubChatChannels(cfg config.Config) ([]twitch.Channel, error) {
	channels, err := cfg.Chat.Channels()
	if err != nil {
		return nil, err
	}
	if len(channels) > twitch.MaxEventSubReadChannels {
		return nil, errTooManyEventSubChannels
	}
	return channels, nil
}

// openChatRecorder opens the --record-history store at path and a capture
// recorder over it. It returns a nil recorder and a no-op close when path is
// empty. closeRecorder ends capture, then closes the store.
func (d historyDeps) openChatRecorder(ctx context.Context, path string, channels []twitch.Channel, transport automation.Transport) (recorder livechat.Recorder, closeRecorder func() error, err error) {
	if path == "" {
		return nil, func() error { return nil }, nil
	}
	store, err := d.openHistoryWriter(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	rec, err := capture.Open(ctx, store, channels, transport, capture.Options{SessionPrefix: history.TUISessionPrefix})
	if err != nil {
		return nil, nil, errors.Join(err, store.Close())
	}
	return rec, func() error { return errors.Join(rec.Close(), store.Close()) }, nil
}

type acknowledgedSender struct {
	delivery  *producer.Service
	mu        sync.Mutex
	closeOnce sync.Once
	closeErr  error
}

func (s *acknowledgedSender) Close() error {
	if s == nil || s.delivery == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.closeErr = s.delivery.Close()
	})
	return s.closeErr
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
	return result, errors.New("Twitch send " + receipt.Status + ": " + parse.RedactErrorText(result.Detail))
}

// chatSender loads the saved credentials of account into a copy of cfg and
// builds the acknowledged sender over shared, the chat's token manager for
// that account, or over its own when shared is nil. session learns the
// loaded credentials and every token the sender's refreshes install, so its
// debug log and stderr redact them. It reports failures on stderr: a
// credential load is local storage on every chat path; sender setup keeps the
// producer class.
func (r *runner) chatSender(ctx context.Context, cfg config.Config, account string, shared *runtimeauth.Manager, session *chatSessionLog) (*acknowledgedSender, exitCode) {
	status, err := r.applyAccountCredentials(ctx, &cfg, account)
	session.learnCredentials(cfg.Twitch)
	if err != nil {
		session.report("load credentials", err)
		return nil, exitLocalIO
	}
	sender, err := r.newAcknowledgedSender(ctx, sendAccount{cfg: cfg, status: status, session: shared}, session)
	if err != nil {
		session.report("", err)
		return nil, classifyProducerError(err)
	}
	return sender, exitOK
}

// sendAccount is the account an acknowledged sender sends as: cfg's
// credentials as status resolved them. session, when not nil, is the live
// chat's token manager over that same resolution, which the sender then
// shares instead of building its own (ADR 0010).
type sendAccount struct {
	cfg     config.Config
	status  credentials.Resolution
	session *runtimeauth.Manager
}

// newAcknowledgedSender takes account's cfg and status from one credential
// resolution; resolving again would mark the applied saved token as shadowed
// and drop the sender's Reload and Persist (CLI-005). secrets learns the
// tokens the sender's delivery installs.
func (d dataDeps) newAcknowledgedSender(ctx context.Context, account sendAccount, secrets credentials.SecretSink) (*acknowledgedSender, error) {
	delivery, err := d.openDelivery(ctx, account.cfg, account.status, DeliverySettings{Transport: automation.TransportHelix, Auth: automation.AuthorizationUser, Rate: RateWait, RequestTimeout: defaultRequestTimeout, ConnectTimeout: dataflags.DefaultConnectTimeout, Secrets: secrets, Session: account.session})
	if err != nil {
		return nil, err
	}
	return &acknowledgedSender{delivery: delivery}, nil
}

// acknowledgedSends builds the acknowledged Helix sender of account for the
// live IRC chat, closing source when it fails. session learns the tokens the
// sender installs and reports a failure on stderr. The chat UI sends through
// it (app.ClientOptions.Sender) and still reads source's own capabilities.
func (d dataDeps) acknowledgedSends(ctx context.Context, source livechat.Source, account sendAccount, session *chatSessionLog) (*acknowledgedSender, exitCode) {
	sender, err := d.newAcknowledgedSender(ctx, account, session)
	if err != nil {
		_ = source.Close()
		session.report("", err)
		return nil, classifyProducerError(err)
	}
	return sender, exitOK
}

// historySourceOpener opens the local history at path read-only for the chat
// UI's history source. livechat.HistoryOpener takes no context, so the chat
// run's ctx, which bounds the open, is bound here.
func (d historyDeps) historySourceOpener(ctx context.Context, path string) livechat.HistoryOpener {
	return func() (livechat.HistoryStore, error) {
		store, err := d.openHistoryReader(ctx, path)
		if err != nil {
			// A nil HistoryReadStore must stay a nil HistoryStore.
			return nil, err
		}
		return store, nil
	}
}
