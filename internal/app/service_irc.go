package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// ServiceIRCClient supplies IRC's optional enqueue/join capabilities around the
// same live lifecycle used by EventSub and headless capture. It owns no network
// session and never claims an IRC enqueue is an acknowledged Twitch send.
type ServiceIRCClient struct {
	source       *ServiceChatSource
	lifetime     context.Context
	channels     runtimeChannels
	ircMu        sync.RWMutex
	ircTransport twitch.ChatClient
}

func NewServiceIRCClient(ctx context.Context, factory LiveChatTransportFactory, channels []string, recorder ChatRecorder) (*ServiceIRCClient, error) {
	client := &ServiceIRCClient{lifetime: ctx}
	source, err := NewServiceChatSource(ctx, func(context.Context) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{Channels: channels, AllowEmptySelection: true, Factory: func(ctx context.Context) (chatservice.Reader, error) { return factory(ctx) }, ReaderChanged: client.readerChanged})
	}, "irc", recorder)
	if err != nil {
		return nil, err
	}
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
func (c *ServiceIRCClient) Close() error                               { return c.source.Close() }
func (c *ServiceIRCClient) readerChanged(reader chatservice.Reader) {
	c.ircMu.Lock()
	transport, _ := reader.(twitch.ChatClient)
	c.ircTransport = transport
	c.ircMu.Unlock()
	replay := c.channels.snapshot()
	if joiner, ok := transport.(twitch.ChannelJoiner); ok {
		ctx, cancel := context.WithTimeout(c.lifetime, 30*time.Second)
		defer cancel()
		for _, channel := range replay.joined {
			_ = joiner.Join(ctx, channel)
		}
		for _, channel := range replay.parted {
			_ = joiner.Depart(ctx, channel)
		}
	}
}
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
