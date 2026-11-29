package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
)

// rejoinTimeout bounds one replay of runtime joins and parts on a new transport.
const rejoinTimeout = 30 * time.Second

// ServiceIRCClient supplies IRC's optional enqueue/join capabilities around the
// same live lifecycle used by EventSub and headless capture. It owns no network
// session and never claims an IRC enqueue is an acknowledged Twitch send.
type ServiceIRCClient struct {
	source *ServiceChatSource
	logger debuglog.Logger
	// lifetime is the source's parent context; Close ends it.
	lifetime    context.Context
	endLifetime context.CancelFunc
	channels    runtimeChannels
	rejoins     sync.WaitGroup
	// ircMu guards ircTransport and stopRejoin. Close ends lifetime under it,
	// so no replay starts once Close waits for rejoins.
	ircMu        sync.RWMutex
	ircTransport twitch.ChatClient
	stopRejoin   context.CancelFunc
}

func NewServiceIRCClient(ctx context.Context, factory ChatTransportFactory, channels []string, recorder ChatRecorder, logger debuglog.Logger) (*ServiceIRCClient, error) {
	lifetime, endLifetime := context.WithCancel(ctx)
	client := &ServiceIRCClient{logger: logger, lifetime: lifetime, endLifetime: endLifetime, stopRejoin: func() {}}
	source, err := NewServiceChatSource(lifetime, func(context.Context) (*chatservice.Service, error) {
		selected, err := twitch.ParseChannels(channels)
		if err != nil {
			return nil, err
		}
		return chatservice.New(chatservice.Config{Channels: selected, AllowEmptySelection: true, Factory: func(ctx context.Context) (chatservice.Reader, error) { return factory(ctx) }, ReaderChanged: client.readerChanged})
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

// The streams and lifecycle are the shared source's; IRC adds only joins and sends.
func (c *ServiceIRCClient) Messages() <-chan twitch.ChatMessage { return c.source.Messages() }
func (c *ServiceIRCClient) ConnectionStates() <-chan ConnectionState {
	return c.source.ConnectionStates()
}
func (c *ServiceIRCClient) Moderations() <-chan twitch.ModerationEvent { return c.source.Moderations() }
func (c *ServiceIRCClient) UserStates() <-chan twitch.UserState        { return c.source.UserStates() }
func (c *ServiceIRCClient) Memberships() <-chan twitch.MembershipEvent { return c.source.Memberships() }
func (c *ServiceIRCClient) DroppedMessages() uint64                    { return c.source.DroppedMessages() }
func (c *ServiceIRCClient) Identity() twitch.TokenIdentity             { return c.source.Identity() }
func (c *ServiceIRCClient) Reconnect(ctx context.Context) error        { return c.source.Reconnect(ctx) }

// Close ends the lifetime first, so a hanging replay returns, then waits for
// every replay before the source closes the streams they report on.
func (c *ServiceIRCClient) Close() error {
	c.ircMu.Lock()
	c.endLifetime()
	c.ircMu.Unlock()
	c.rejoins.Wait()
	return c.source.Close()
}

// readerChanged runs on chatservice's goroutine and must not block. It records
// the new transport and replays runtime channels on a goroutine Close waits
// for. A new reader, or nil at teardown, abandons the previous replay.
func (c *ServiceIRCClient) readerChanged(reader chatservice.Reader) {
	transport, _ := reader.(twitch.ChatClient)
	c.ircMu.Lock()
	defer c.ircMu.Unlock()
	c.ircTransport = transport
	c.stopRejoin()
	c.stopRejoin = func() {}
	joiner, ok := transport.(twitch.ChannelJoiner)
	replay := c.channels.snapshot()
	if !ok || replay.empty() || c.lifetime.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.lifetime, rejoinTimeout)
	c.stopRejoin = cancel
	c.rejoins.Go(func() {
		defer cancel()
		c.rejoin(ctx, joiner, replay)
	})
}

// rejoin reports every failure except an abandoned replay's: its transport is
// gone or the client is closing. A timeout is a failure.
func (c *ServiceIRCClient) rejoin(ctx context.Context, joiner twitch.ChannelJoiner, replay runtimeReplay) {
	for _, channel := range replay.joined {
		if err := joiner.Join(ctx, channel); err != nil && !abandoned(ctx) {
			c.logger.Log(ctx, "live_chat.rejoin_failed", slog.String("channel", channel), debuglog.Err("error", err))
			c.source.emitState(ctx, ConnectionState{Status: ConnectionFailed, Channel: channel, Detail: "rejoin failed: " + credentialSafeDetail(err), Err: err, At: time.Now()})
		}
	}
	// A failed re-part is only logged: a state naming the channel would put
	// the channel the user closed back in the sidebar.
	for _, channel := range replay.parted {
		if err := joiner.Depart(ctx, channel); err != nil && !abandoned(ctx) {
			c.logger.Log(ctx, "live_chat.repart_failed", slog.String("channel", channel), debuglog.Err("error", err))
		}
	}
}

func abandoned(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }
func (c *ServiceIRCClient) current() (twitch.ChatClient, error) {
	c.ircMu.RLock()
	defer c.ircMu.RUnlock()
	if c.ircTransport == nil {
		return nil, ErrLiveChatDisconnected
	}
	return c.ircTransport, nil
}
func (c *ServiceIRCClient) Send(ctx context.Context, request SendRequest) (SendResult, error) {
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
		return SendResult{RateLimited: isRateLimited(err), Detail: credentialSafeSendDetail(err)}, credentialSafeSendError(err)
	}
	return SendResult{QueuedAt: time.Now(), Detail: "queued (delivery unconfirmed)"}, nil
}
func (c *ServiceIRCClient) JoinChannel(ctx context.Context, value string) error {
	channel, err := twitch.ParseChannel(value)
	if err != nil {
		return err
	}
	transport, err := c.current()
	if err != nil {
		return err
	}
	joiner, ok := transport.(twitch.ChannelJoiner)
	if !ok {
		return errors.New("channel join unavailable")
	}
	if err := joiner.Join(ctx, channel.String()); err != nil {
		return err
	}
	c.channels.recordJoin(channel.String())
	c.source.setCaptureSelected(ctx, channel.String(), true)
	return nil
}
func (c *ServiceIRCClient) PartChannel(ctx context.Context, value string) error {
	channel, err := twitch.ParseChannel(value)
	if err != nil {
		return err
	}
	transport, err := c.current()
	if err != nil {
		return err
	}
	joiner, ok := transport.(twitch.ChannelJoiner)
	if !ok {
		return errors.New("channel part unavailable")
	}
	if err := joiner.Depart(ctx, channel.String()); err != nil {
		return err
	}
	c.channels.recordPart(channel.String())
	c.source.setCaptureSelected(ctx, channel.String(), false)
	return nil
}
