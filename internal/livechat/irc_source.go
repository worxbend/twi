package livechat

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// rejoinTimeout bounds one replay of runtime joins and parts on a new transport.
const rejoinTimeout = 30 * time.Second

// DebugLogger is the debug log the IRC source reports failed rejoins and
// re-parts to; debuglog.Logger is the one twi passes, and it redacts every
// record. A nil one logs nothing.
type DebugLogger interface {
	Log(ctx context.Context, event string, attrs ...slog.Attr)
}

type noDebugLog struct{}

func (noDebugLog) Log(context.Context, string, ...slog.Attr) {}

// IRCSource supplies IRC's optional enqueue/join capabilities around the
// same live lifecycle used by EventSub and headless capture. It owns no network
// session and never claims an IRC enqueue is an acknowledged Twitch send.
type IRCSource struct {
	source *ServiceSource
	logger DebugLogger
	// lifetime is the source's parent context; Close ends it.
	lifetime    context.Context
	endLifetime context.CancelFunc
	startup     map[string]bool
	channels    runtimeChannels
	rejoins     sync.WaitGroup
	// ircMu guards ircTransport and stopRejoin. Close ends lifetime under it,
	// so no replay starts once Close waits for rejoins.
	ircMu        sync.RWMutex
	ircTransport twitch.ChatClient
	stopRejoin   context.CancelFunc
}

// The shell finds these capabilities by type assertion, so a renamed method
// would switch one off silently.
var (
	_ Source             = (*IRCSource)(nil)
	_ Sender             = (*IRCSource)(nil)
	_ ChannelJoiner      = (*IRCSource)(nil)
	_ MembershipSource   = (*IRCSource)(nil)
	_ MessageDropCounter = (*IRCSource)(nil)
	_ ModerationSource   = (*IRCSource)(nil)
	_ UserStateSource    = (*IRCSource)(nil)
	_ Reconnector        = (*IRCSource)(nil)
)

// NewIRCSource connects through factory, which is called again on every
// reconnect, and reads channels until ctx ends or Close. A channel that is not
// ready by the readiness deadline fails alone, as a ConnectionFailed naming
// it; the session ends only when no channel is ready. The source is the
// TUI's, so it reconnects until ctx ends or Close: an outage longer than the
// headless budget of five attempts, about 8 s, does not end chat (ADR 0010).
// An authentication failure still ends the session at once. The caller owns
// the source and must Close it.
func NewIRCSource(ctx context.Context, factory ChatTransportFactory, channels []string, recorder Recorder, logger DebugLogger) (*IRCSource, error) {
	if factory == nil {
		return nil, errors.New("live IRC source requires transport factory")
	}
	if logger == nil {
		logger = noDebugLog{}
	}
	selected, err := twitch.ParseChannels(channels)
	if err != nil {
		return nil, err
	}
	startup := make(map[string]bool, len(selected))
	for _, ch := range selected {
		startup[ch.String()] = true
	}
	lifetime, endLifetime := context.WithCancel(ctx)
	client := &IRCSource{logger: logger, lifetime: lifetime, endLifetime: endLifetime, startup: startup, stopRejoin: func() {}}
	source, err := NewServiceSource(lifetime, func(context.Context) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{Channels: slices.Clone(selected), AllowEmptySelection: true, AllowPartial: true, MaxReconnects: math.MaxInt, Factory: func(ctx context.Context) (chatservice.Reader, error) { return factory(ctx) }, ReaderChanged: client.readerChanged})
	}, automation.TransportIRC, recorder)
	if err != nil {
		endLifetime()
		return nil, err
	}
	// A replay starts only after a runtime join or part, which needs the
	// returned client, so a replay never reads source before this write.
	client.source = source
	return client, nil
}

// Messages returns the shared source's chat message stream. The remaining
// stream and lifecycle methods below also delegate to the shared source; IRC
// adds only joins and sends.
func (c *IRCSource) Messages() <-chan twitch.ChatMessage { return c.source.Messages() }
func (c *IRCSource) ConnectionStates() <-chan ConnectionState {
	return c.source.ConnectionStates()
}
func (c *IRCSource) Moderations() <-chan twitch.ModerationEvent { return c.source.Moderations() }
func (c *IRCSource) UserStates() <-chan twitch.UserState        { return c.source.UserStates() }
func (c *IRCSource) Memberships() <-chan twitch.MembershipEvent { return c.source.Memberships() }
func (c *IRCSource) DroppedMessages() uint64                    { return c.source.DroppedMessages() }
func (c *IRCSource) Identity() auth.TokenIdentity               { return c.source.Identity() }
func (c *IRCSource) Reconnect(ctx context.Context) error        { return c.source.Reconnect(ctx) }

// Close ends the lifetime first, so a hanging replay returns, then waits for
// every replay before the source closes the streams they report on.
func (c *IRCSource) Close() error {
	c.ircMu.Lock()
	c.endLifetime()
	c.ircMu.Unlock()
	c.rejoins.Wait()
	return c.source.Close()
}

// readerChanged runs on chatservice's goroutine and must not block. It records
// the new transport and replays runtime channels on a goroutine Close waits
// for. A new reader, or nil at teardown, abandons the previous replay.
func (c *IRCSource) readerChanged(reader chatservice.Reader) {
	transport, _ := reader.(twitch.ChatClient)
	c.ircMu.Lock()
	defer c.ircMu.Unlock()
	c.ircTransport = transport
	c.startReplayLocked()
}

// startReplayLocked cancels any in-flight replay and starts a bounded replay of
// runtime channels on c.ircTransport when alive. Caller must hold c.ircMu.
func (c *IRCSource) startReplayLocked() {
	c.stopRejoin()
	c.stopRejoin = func() {}
	joiner, ok := c.ircTransport.(twitch.ChannelJoiner)
	replay := c.channels.snapshot()
	if !ok || replay.empty() || c.lifetime.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.lifetime, rejoinTimeout)
	c.stopRejoin = cancel
	c.rejoins.Go(func() {
		defer cancel()
		defer func() {
			noteConnectionPanic(recover(), func(state ConnectionState) { c.source.emitState(ctx, state) })
		}()
		c.rejoin(ctx, joiner, replay)
	})
}

// rejoin reports every failure except an abandoned replay's: its transport is
// gone or the client is closing. A timeout is a failure.
func (c *IRCSource) rejoin(ctx context.Context, joiner twitch.ChannelJoiner, replay runtimeReplay) {
	for _, channel := range replay.joined {
		if err := joiner.Join(ctx, channel); err != nil && !abandoned(ctx) {
			c.logger.Log(ctx, "live_chat.rejoin_failed", slog.String("channel", channel), slog.Any("error", err))
			c.source.emitState(ctx, ConnectionState{Status: ConnectionFailed, Channel: channel, Detail: "rejoin failed: " + SafeDetail(err), Err: credentialSafeError(err), At: time.Now()})
		}
	}
	// A failed re-part is only logged: a state naming the channel would put
	// the channel the user closed back in the sidebar.
	for _, channel := range replay.parted {
		if err := joiner.Part(ctx, channel); err != nil && !abandoned(ctx) {
			c.logger.Log(ctx, "live_chat.repart_failed", slog.String("channel", channel), slog.Any("error", err))
		}
	}
}

func abandoned(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }
func (c *IRCSource) current() (twitch.ChatClient, error) {
	c.ircMu.RLock()
	defer c.ircMu.RUnlock()
	if c.ircTransport == nil {
		return nil, ErrDisconnected
	}
	return c.ircTransport, nil
}

// Send enqueues request on the current IRC transport. Success sets only
// QueuedAt: IRC confirms nothing. Without a transport it is ErrDisconnected.
func (c *IRCSource) Send(ctx context.Context, request SendRequest) (SendResult, error) {
	transport, err := c.current()
	if err != nil {
		return SendResult{}, err
	}
	text := strings.TrimSpace(request.Text)
	if text == "" {
		return SendResult{}, errors.New("message text cannot be empty")
	}
	err = transport.Send(ctx, twitch.OutboundMessage{Channel: request.Channel, Text: text, ReplyToMessageID: request.ReplyToMessageID, Action: request.Action})
	if err != nil {
		return SendResult{RateLimited: isRateLimited(err), Detail: SafeSendDetail(err)}, credentialSafeSendError(err)
	}
	return SendResult{QueuedAt: time.Now(), Detail: "queued (delivery unconfirmed)"}, nil
}

// JoinChannel joins value on the current transport and records it, so a
// reconnect joins it again. Between transports it records the join for the
// next transport to replay. Once the source is closed it is ErrDisconnected.
func (c *IRCSource) JoinChannel(ctx context.Context, value string) error {
	return c.changeMembership(ctx, value, membershipOp{
		name:         "join",
		wire:         joinOne,
		record:       c.channels.recordJoin,
		reportBefore: c.source.channelJoined,
		rollback:     c.source.channelParted,
	})
}

// PartChannel leaves value and records it, so a reconnect stays out.
// Between transports it records the part for the next transport to replay.
// Once the source is closed it is ErrDisconnected.
func (c *IRCSource) PartChannel(ctx context.Context, value string) error {
	return c.changeMembership(ctx, value, membershipOp{
		name:        "part",
		wire:        twitch.ChannelJoiner.Part,
		record:      c.channels.recordPart,
		reportAfter: c.source.channelParted,
	})
}

// membershipOp is what a runtime join and a part differ in: the wire call,
// how the channel is recorded for replay and reported to the source (joins
// before the wire call or replay so an early ROOMSTATE is never dropped, with
// rollback on a failed new join; parts after), and the name a transport that
// cannot join or part is refused with.
type membershipOp struct {
	name         string
	wire         func(twitch.ChannelJoiner, context.Context, string) error
	record       func(string)
	reportBefore func(string)
	reportAfter  func(string)
	rollback     func(string)
}

// joinOne joins channel alone, so a join has the same wire call shape as
// twitch.ChannelJoiner.Part.
func joinOne(joiner twitch.ChannelJoiner, ctx context.Context, channel string) error {
	return joiner.Join(ctx, channel)
}

// changeMembership parses value and applies op to it on the current transport,
// then records it. Joins notify the recorder before the wire call so a fast
// ROOMSTATE cannot arrive before the channel is selected (rolling back on wire
// error when the channel was not previously joined); parts notify after.
// Between transports it goes through recordWithoutTransport. A transport
// adopted while the wire call ran replays the recorded channel set at once.
func (c *IRCSource) changeMembership(ctx context.Context, value string, op membershipOp) error {
	channel, err := twitch.ParseChannel(value)
	if err != nil {
		return err
	}
	name := channel.String()
	transport, err := c.current()
	if errors.Is(err, ErrDisconnected) {
		return c.recordWithoutTransport(name, op)
	}
	if err != nil {
		return err
	}
	joiner, ok := transport.(twitch.ChannelJoiner)
	if !ok {
		return errors.New("channel " + op.name + " unavailable")
	}
	if op.reportBefore != nil {
		op.reportBefore(name)
	}
	if err := op.wire(joiner, ctx, name); err != nil {
		if op.rollback != nil && !c.channels.isJoined(name, c.startup) {
			op.rollback(name)
		}
		return err
	}
	c.ircMu.Lock()
	op.record(name)
	if c.ircTransport != transport && c.ircTransport != nil && c.lifetime.Err() == nil {
		c.startReplayLocked()
	}
	c.ircMu.Unlock()
	if op.reportAfter != nil {
		op.reportAfter(name)
	}
	return nil
}

// recordWithoutTransport records a join or part made while no transport is
// current, as during a reconnect, so the next transport replays it. Joins
// notify the recorder before recording or starting replay so a replayed
// ROOMSTATE cannot race ahead of selection. A transport adopted since
// current() returned replays it at once. Once the lifetime has ended it is
// ErrDisconnected.
func (c *IRCSource) recordWithoutTransport(channel string, op membershipOp) error {
	c.ircMu.Lock()
	if c.lifetime.Err() != nil {
		c.ircMu.Unlock()
		return ErrDisconnected
	}
	if op.reportBefore != nil {
		op.reportBefore(channel)
	}
	op.record(channel)
	if c.ircTransport != nil {
		c.startReplayLocked()
	}
	c.ircMu.Unlock()
	if op.reportAfter != nil {
		op.reportAfter(channel)
	}
	return nil
}
