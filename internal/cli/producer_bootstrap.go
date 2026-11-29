package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeapp"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

func newProducerDelivery(ctx context.Context, cfg config.Config, status credentialLoadStatus, o producerOptions) (*producer.Service, error) {
	if o.authMode == "app" {
		return newAppProducerDelivery(ctx, cfg, o)
	}
	required := []auth.Scope{auth.ScopeUserWriteChat}
	if o.transport == automation.TransportIRC {
		required = []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit}
	}
	manager := runtimeauth.New(newRuntimeAuthConfig(cfg.Twitch.TokenCredentials(), cfg, status, required...))
	setup, cancel := context.WithTimeout(ctx, o.connectTimeout)
	err := manager.Validate(setup)
	cancel()
	if err != nil {
		return nil, err
	}
	hc := helix.ClientConfig{ClientID: cfg.Twitch.ClientID, OAuthTokenSource: manager.Token, RequestTimeout: o.timeout}
	if o.rate == "fail" {
		hc.RetryPolicy = &helix.RetryPolicy{Wait: false}
	}
	sender, users := helix.NewSendChatClient(hc), helix.NewUsersClient(hc)
	roles := helix.NewModeratedChannelsClient(hc)
	var ircSender *irc.Producer
	if o.transport == automation.TransportIRC {
		var err error
		ircSender, err = irc.NewProducer(ctx, irc.ProducerConfig{Login: manager.Identity().Login, Token: manager.Token})
		if err != nil {
			return nil, err
		}
	}
	return producer.New(producer.Config{AllowAction: o.transport == automation.TransportIRC, Close: func() error {
		if ircSender != nil {
			return ircSender.Close()
		}
		return nil
	}, ModeratorProof: func(ctx context.Context, broadcasterID string) (bool, error) {
		if !slices.Contains(manager.Scopes(), auth.ScopeUserReadModeratedChannels) {
			return false, nil
		}
		proof, err := roles.GetModeratedChannels(ctx, manager.Identity().UserID, []string{broadcasterID})
		return len(proof) == 1 && proof[0].BroadcasterID == broadcasterID, err
	}, Auth: manager, LookupTimeout: o.connectTimeout, RefreshTimeout: o.timeout,
		Resolve: func(ctx context.Context, channel string) (string, error) {
			resolved, err := users.GetUsers(ctx, twitch.UserLookupRequest{UserLogins: []string{channel}})
			if err != nil {
				return "", err
			}
			if len(resolved) != 1 {
				return "", errors.New("channel unavailable")
			}
			return resolved[0].UserID, nil
		},
		PermitRole: func(ctx context.Context, account, channel string, role sendquota.Role) error {
			return sendquota.AcquireForRole(ctx, account, channel, role, o.rate == "fail", o.interval)
		},
		Send: func(ctx context.Context, request producer.Request) (producer.Acknowledgement, int, error) {
			if ircSender != nil {
				bounded, cancel := context.WithTimeout(ctx, o.timeout)
				defer cancel()
				return ircAcknowledgement(ircSender.Send(bounded, twitch.OutboundMessage{Channel: request.Channel.String(), Text: request.Text, ReplyToMessageID: request.Reply, Action: request.Action}))
			}
			result, status, err := sender.Send(ctx, helix.SendChatRequest{BroadcasterID: request.BroadcasterID, SenderID: request.SenderID, Message: request.Text, ReplyToMessageID: request.Reply})
			ack := producer.Acknowledgement{MessageID: result.MessageID, Sent: result.IsSent}
			if result.DropReason != nil {
				ack.DropReason = &automation.DropReason{Code: result.DropReason.Code, Message: result.DropReason.Message}
			}
			return ack, status, err
		},
	})
}

// ircAcknowledgement maps an IRC send error onto the acknowledgement and
// HTTP-like status that Deliver turns into a receipt and exit code. A written
// message is only unconfirmed: IRC returns no message ID. An auth failure
// reports 401 so Deliver refreshes once. A refused JOIN means Twitch did not
// take the message, so it is a drop like Helix is_sent=false (rejected,
// exit 5), not an unknown outcome.
func ircAcknowledgement(err error) (producer.Acknowledgement, int, error) {
	var refused *irc.JoinRefusedError
	if errors.As(err, &refused) {
		return producer.Acknowledgement{DropReason: &automation.DropReason{Code: refused.Notice, Message: refused.Error()}}, 0, nil
	}
	status := 0
	if errors.Is(err, twitch.ErrAuthFailed) {
		status = 401
	}
	return producer.Acknowledgement{Unconfirmed: err == nil}, status, err
}

func newAppProducerDelivery(ctx context.Context, cfg config.Config, o producerOptions) (*producer.Service, error) {
	tokens := helix.NewAppTokenClient(helix.AppTokenConfig{ClientID: cfg.Twitch.ClientID, ClientSecret: secret.NewSecret(cfg.Twitch.ClientSecret)})
	manager := runtimeapp.New(runtimeapp.Config{Tokens: tokens})
	setup, cancel := context.WithTimeout(ctx, o.connectTimeout)
	defer cancel()
	if err := manager.ValidateIfDue(setup); err != nil {
		return nil, err
	}
	hc := helix.ClientConfig{ClientID: cfg.Twitch.ClientID, OAuthTokenSource: manager.Token, RequestTimeout: o.timeout}
	if o.rate == "fail" {
		hc.RetryPolicy = &helix.RetryPolicy{Wait: false}
	}
	users := helix.NewUsersClient(hc)
	sender, err := users.GetUsers(setup, twitch.UserLookupRequest{UserLogins: []string{o.senderLogin}})
	if err != nil {
		return nil, err
	}
	if len(sender) != 1 {
		return nil, fmt.Errorf("explicit app sender login unavailable: %w", twitch.ErrAuthFailed)
	}
	manager.SetSender(twitch.TokenIdentity{UserID: sender[0].UserID, Login: sender[0].Login})
	manager.SetAuthority(helix.NewAuthorizationClient(hc), helix.NewModeratedChannelsClient(hc))
	sendClient := helix.NewSendChatClient(hc)
	sourceOnly := o.sharedChat != "all"
	return producer.New(producer.Config{Auth: manager, AuthorizeDestination: manager.AuthorizeDestination, ModeratorProof: manager.ModeratorProof, LookupTimeout: o.connectTimeout, RefreshTimeout: o.timeout,
		Resolve: func(ctx context.Context, login string) (string, error) {
			items, err := users.GetUsers(ctx, twitch.UserLookupRequest{UserLogins: []string{login}})
			if err != nil {
				return "", err
			}
			if len(items) != 1 {
				return "", errors.New("channel unavailable")
			}
			return items[0].UserID, nil
		},
		PermitRole: func(ctx context.Context, account, channel string, role sendquota.Role) error {
			return sendquota.AcquireForRole(ctx, account, channel, role, o.rate == "fail", o.interval)
		},
		Send: func(ctx context.Context, request producer.Request) (producer.Acknowledgement, int, error) {
			result, status, err := sendClient.Send(ctx, helix.SendChatRequest{BroadcasterID: request.BroadcasterID, SenderID: request.SenderID, Message: request.Text, ReplyToMessageID: request.Reply, ForSourceOnly: &sourceOnly})
			ack := producer.Acknowledgement{MessageID: result.MessageID, Sent: result.IsSent}
			if result.DropReason != nil {
				ack.DropReason = &automation.DropReason{Code: result.DropReason.Code, Message: result.DropReason.Message}
			}
			return ack, status, err
		},
	})
}

// deliverProducerInput sends one validated record and returns its receipt
// with the producer's exit class.
func deliverProducerInput(ctx context.Context, delivery *producer.Service, channel string, input producerInput) (automation.SendResult, exitCode) {
	receipt, code := delivery.DeliverAction(ctx, channel, input.Text, input.Reply, input.Action)
	return receipt, exitCode(code)
}
