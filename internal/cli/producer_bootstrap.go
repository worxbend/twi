package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeapp"
	"github.com/worxbend/twi/internal/runtimeauth"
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
	roles, quota := helix.NewModeratedChannelsClient(hc), sendquota.Default()
	var ircSender *irc.Producer
	if o.transport == automation.TransportIRC {
		var err error
		ircSender, err = irc.NewProducer(ctx, irc.ProducerConfig{Login: manager.Identity().Login, Token: manager.Token, Quota: quota})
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
			resolved, err := users.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: []string{channel}})
			if err != nil {
				return "", err
			}
			if len(resolved) != 1 {
				return "", errors.New("channel unavailable")
			}
			return resolved[0].UserID, nil
		},
		PermitRole: func(ctx context.Context, account, channel string, role sendquota.Role) error {
			return quota.AcquireForRole(ctx, sendquota.Permit{Account: account, Channel: channel, Role: role, Policy: sendquota.FailFastIf(o.rate == "fail"), Interval: o.interval})
		},
		Send: func(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
			if ircSender != nil {
				bounded, cancel := context.WithTimeout(ctx, o.timeout)
				defer cancel()
				return ircAcknowledgement(ircSender.Send(bounded, twitch.OutboundMessage{Channel: request.Channel.String(), Text: request.Text, ReplyToMessageID: request.Reply, Action: request.Action}))
			}
			receipt, err := sender.Send(ctx, helix.SendChatRequest{BroadcasterID: request.BroadcasterID, SenderID: request.SenderID, Message: request.Text, ReplyToMessageID: request.Reply})
			return helixAcknowledgement(receipt), err
		},
	})
}

// ircAcknowledgement maps an IRC send error onto the acknowledgement that
// Deliver turns into a receipt and exit code. A written message is only
// unconfirmed: IRC returns no message ID. An auth failure keeps
// twitch.ErrAuthFailed, so Deliver refreshes once. A refused JOIN means Twitch
// did not take the message, so it is a drop like Helix is_sent=false
// (rejected, exit 5), not an unknown outcome.
func ircAcknowledgement(err error) (producer.Acknowledgement, error) {
	var refused *irc.JoinRefusedError
	if errors.As(err, &refused) {
		return producer.Acknowledgement{DropReason: &automation.DropReason{Code: refused.Notice, Message: refused.Error()}}, nil
	}
	return producer.Acknowledgement{Unconfirmed: err == nil}, err
}

// helixAcknowledgement maps a Helix send receipt onto the acknowledgement
// Deliver turns into a send result. A drop reason is reported only when
// Twitch gave one.
func helixAcknowledgement(receipt twitch.SendReceipt) producer.Acknowledgement {
	ack := producer.Acknowledgement{MessageID: receipt.MessageID, Sent: receipt.Sent}
	if receipt.DropCode != "" || receipt.DropMessage != "" {
		ack.DropReason = &automation.DropReason{Code: receipt.DropCode, Message: receipt.DropMessage}
	}
	return ack
}

func newAppProducerDelivery(ctx context.Context, cfg config.Config, o producerOptions) (*producer.Service, error) {
	tokens := helix.NewAppTokenClient(helix.AppTokenConfig{ClientID: cfg.Twitch.ClientID, ClientSecret: cfg.Twitch.ClientSecret})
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
	sender, err := users.GetUsers(setup, broadcast.UserLookupRequest{UserLogins: []string{o.senderLogin}})
	if err != nil {
		return nil, err
	}
	if len(sender) != 1 {
		return nil, fmt.Errorf("explicit app sender login unavailable: %w", twitch.ErrAuthFailed)
	}
	manager.SetSender(auth.TokenIdentity{UserID: sender[0].UserID, Login: sender[0].Login})
	manager.SetAuthority(helix.NewAuthorizationClient(hc), helix.NewModeratedChannelsClient(hc))
	sendClient, quota := helix.NewSendChatClient(hc), sendquota.Default()
	sourceOnly := o.sharedChat != "all"
	return producer.New(producer.Config{Auth: manager, AuthorizeDestination: manager.AuthorizeDestination, ModeratorProof: manager.ModeratorProof, LookupTimeout: o.connectTimeout, RefreshTimeout: o.timeout,
		Resolve: func(ctx context.Context, login string) (string, error) {
			items, err := users.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: []string{login}})
			if err != nil {
				return "", err
			}
			if len(items) != 1 {
				return "", errors.New("channel unavailable")
			}
			return items[0].UserID, nil
		},
		PermitRole: func(ctx context.Context, account, channel string, role sendquota.Role) error {
			return quota.AcquireForRole(ctx, sendquota.Permit{Account: account, Channel: channel, Role: role, Policy: sendquota.FailFastIf(o.rate == "fail"), Interval: o.interval})
		},
		Send: func(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
			receipt, err := sendClient.Send(ctx, helix.SendChatRequest{BroadcasterID: request.BroadcasterID, SenderID: request.SenderID, Message: request.Text, ReplyToMessageID: request.Reply, ForSourceOnly: &sourceOnly})
			return helixAcknowledgement(receipt), err
		},
	})
}

// deliverProducerInput sends one validated record and returns its receipt
// with the exit status of its outcome.
func deliverProducerInput(ctx context.Context, delivery *producer.Service, channel string, input producerInput) (automation.SendResult, exitCode) {
	receipt, outcome := delivery.DeliverAction(ctx, channel, input.Text, input.Reply, input.Action)
	return receipt, outcomeExit(outcome)
}
