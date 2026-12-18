// Package producer owns acknowledged sending, authorization, routing, and quota
// decisions. The CLI owns input decoding and output streams; HTTP stays in adapters.
package producer

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

type Config struct {
	AllowAction          bool
	AuthorizeDestination func(context.Context, string) error
	Close                func() error
	Auth                 Authorization
	Resolver             Resolver
	Sender               Sender
	Quota                Quota
	// RoleProof is optional; without it, or when it errors, sends keep normal pacing.
	RoleProof RoleProof
	// LookupTimeout bounds each broadcaster lookup, destination check and
	// role proof; RefreshTimeout bounds a token refresh. New requires both.
	LookupTimeout, RefreshTimeout time.Duration
}

// Service is a serialized producer session. The input loop calls Deliver in order.
type Service struct {
	config   Config
	channels map[string]string
}

// Message is one chat message to deliver. Action sends it as an IRC /me
// action, which only a sender with Config.AllowAction takes.
type Message struct {
	Channel, Text, Reply string
	Action               bool
}

// verdict is how a delivery ended: the receipt status, the outcome, and the
// drop reason when twi or Twitch gave one.
type verdict struct {
	status  string
	outcome Outcome
	drop    *automation.DropReason
}

// refused ends a delivery before or at Twitch with a rejected receipt.
func refused(outcome Outcome, code, message string) *verdict {
	return &verdict{status: "rejected", outcome: outcome, drop: &automation.DropReason{Code: code, Message: message}}
}

// New returns a producer over config's ports. The lookup and refresh
// timeouts must be positive: the caller owns their defaults.
func New(config Config) (*Service, error) {
	if config.Auth == nil || config.Resolver == nil || config.Sender == nil || config.Quota == nil {
		return nil, errors.New("producer requires authorization, resolver, sender, and quota ports")
	}
	if config.LookupTimeout <= 0 || config.RefreshTimeout <= 0 {
		return nil, errors.New("producer requires positive lookup and refresh timeouts")
	}
	return &Service{config: config, channels: make(map[string]string)}, nil
}

// Deliver returns one acknowledgement and its Outcome.
// Sender failures carry a twitch send class (ErrSendRejected,
// ErrSendForbidden, ErrAuthFailed); an unclassified failure is an unknown
// outcome. Only twitch.ErrAuthFailed permits one refresh and retry. Ambiguous
// writes never retry here; an adapter may wait and retry definitive
// rate-limit rejections.
func (s *Service) Deliver(ctx context.Context, msg Message) (automation.SendResult, Outcome) {
	request, end := s.prepare(ctx, msg)
	receipt := automation.SendResult{SchemaVersion: 1, Type: automation.RecordTypeSendResult, Channel: automation.Channel{Login: msg.Channel, ID: request.BroadcasterID}}
	if request.Channel.Valid() {
		receipt.Channel.Login = request.Channel.String()
	}
	if end == nil {
		var ack Acknowledgement
		ack, end = s.sendWithOneRefresh(ctx, request)
		receipt.MessageID = ack.MessageID
	}
	receipt.Status, receipt.DropReason, receipt.ObservedAt = end.status, end.drop, time.Now().UTC()
	return receipt, end.outcome
}

// prepare runs every check before the send, in order: input, authorization,
// broadcaster, destination, quota. It returns the request as far as it got,
// with the verdict that stopped it, if any.
func (s *Service) prepare(ctx context.Context, msg Message) (Request, *verdict) {
	request := Request{Text: msg.Text, Reply: msg.Reply, Action: msg.Action}
	channel, end := s.validate(msg)
	if end != nil {
		return request, end
	}
	request.Channel = channel
	if err := s.config.Auth.ValidateIfDue(ctx); err != nil {
		outcome := ClassifyAuthError(err)
		return request, refused(outcome, authValidationDropCode(outcome), err.Error())
	}
	id, end := s.resolveBroadcaster(ctx, channel.String())
	if end != nil {
		return request, end
	}
	request.BroadcasterID = id
	if end := s.authorizeDestination(ctx, id); end != nil {
		return request, end
	}
	return request, s.permit(ctx, channel.String(), s.selectRole(ctx, id))
}

func authValidationDropCode(outcome Outcome) string {
	switch outcome {
	case OutcomeAuthFailed:
		return "auth_scope_missing"
	case OutcomeLocalFailure:
		return "credentials_error"
	default:
		return "auth_unavailable"
	}
}

// validate applies the rules that need no port: action support, the
// message rules, then the channel, which it returns canonical.
func (s *Service) validate(msg Message) (twitch.Channel, *verdict) {
	if msg.Action && !s.config.AllowAction {
		return twitch.Channel{}, refused(OutcomeInvalid, "invalid_input", "action unsupported by selected sender")
	}
	if err := ValidateMessage(msg.Text, msg.Reply, msg.Action); err != nil {
		return twitch.Channel{}, refused(OutcomeInvalid, "invalid_input", err.Error())
	}
	channel, err := twitch.ParseChannel(msg.Channel)
	if err != nil {
		return twitch.Channel{}, refused(OutcomeInvalid, "invalid_channel", err.Error())
	}
	return channel, nil
}

// resolveBroadcaster returns the broadcaster ID of channel, from a bounded
// cache of up to 100 channels or the Resolver.
func (s *Service) resolveBroadcaster(ctx context.Context, channel string) (string, *verdict) {
	if id := s.channels[channel]; id != "" {
		return id, nil
	}
	lookup, cancel := context.WithTimeout(ctx, s.config.LookupTimeout)
	id, err := s.config.Resolver.Resolve(lookup, channel)
	cancel()
	if err != nil || id == "" {
		return "", refused(OutcomeUnavailable, "channel_unavailable", "cannot resolve channel")
	}
	if len(s.channels) >= 100 {
		clear(s.channels)
	}
	s.channels[channel] = id
	return id, nil
}

// authorizeDestination asks the optional destination check whether the
// sender may post to broadcasterID.
func (s *Service) authorizeDestination(ctx context.Context, broadcasterID string) *verdict {
	if s.config.AuthorizeDestination == nil {
		return nil
	}
	bounded, cancel := context.WithTimeout(ctx, s.config.LookupTimeout)
	err := s.config.AuthorizeDestination(bounded, broadcasterID)
	cancel()
	if err != nil {
		return refused(ClassifyAuthError(err), "app_authorization_failed", err.Error())
	}
	return nil
}

// selectRole is the quota role the sender holds in broadcasterID: its own
// channel, a freshly proven moderator role, else normal.
func (s *Service) selectRole(ctx context.Context, broadcasterID string) Role {
	if broadcasterID == s.config.Auth.Identity().UserID && broadcasterID != "" {
		return RoleBroadcaster
	}
	if s.config.RoleProof == nil {
		return RoleNormal
	}
	bounded, cancel := context.WithTimeout(ctx, s.config.LookupTimeout)
	verified, err := s.config.RoleProof.ModeratorProof(bounded, broadcasterID)
	cancel()
	if err == nil && verified {
		return RoleModerator
	}
	return RoleNormal
}

// permit takes one send permit. A fail-fast refusal is rejected, any other
// quota failure local, and either is unavailable once ctx has ended.
func (s *Service) permit(ctx context.Context, channel string, role Role) *verdict {
	err := s.config.Quota.PermitRole(ctx, strings.ToLower(s.config.Auth.Identity().Login), channel, role)
	if err == nil {
		return nil
	}
	outcome, reason := OutcomeLocalFailure, "quota_error"
	if errors.Is(err, ErrLimited) {
		outcome, reason = OutcomeRejected, "rate_limited"
	}
	if ctx.Err() != nil {
		outcome = OutcomeUnavailable
	}
	return refused(outcome, reason, "send permit unavailable")
}

// sendWithOneRefresh sends request and, after a definitive authorization
// failure only, refreshes once and resends. A failed refresh ends the send
// rejected with the refresh error's class.
func (s *Service) sendWithOneRefresh(ctx context.Context, request Request) (Acknowledgement, *verdict) {
	request.SenderID = s.config.Auth.Identity().UserID
	ack, err := s.config.Sender.Send(ctx, request)
	if !errors.Is(err, twitch.ErrAuthFailed) {
		return ack, classify(ack, err)
	}
	refresh, cancel := context.WithTimeout(ctx, s.config.RefreshTimeout)
	refreshErr := s.config.Auth.Refresh(refresh)
	cancel()
	if refreshErr != nil {
		return ack, refused(ClassifyAuthError(refreshErr), "send_rejected", refreshErr.Error())
	}
	request.SenderID = s.config.Auth.Identity().UserID
	ack, err = s.config.Sender.Send(ctx, request)
	return ack, classify(ack, err)
}

// classify turns a send's acknowledgement or failure into its verdict.
func classify(ack Acknowledgement, err error) *verdict {
	switch {
	case err != nil:
		outcome, status := sendFailureClass(err)
		return &verdict{status: status, outcome: outcome, drop: &automation.DropReason{Code: "send_" + status, Message: err.Error()}}
	case ack.Unconfirmed:
		return &verdict{status: "unconfirmed", outcome: OutcomeUnconfirmed}
	case !ack.Sent:
		return &verdict{status: "rejected", outcome: OutcomeRejected, drop: ack.DropReason}
	default:
		return &verdict{status: "sent", outcome: OutcomeSent}
	}
}

// sendFailureClass maps a send failure's twitch class to its outcome and
// receipt status. A failure with no class may have reached Twitch: unknown.
func sendFailureClass(err error) (Outcome, string) {
	switch {
	case errors.Is(err, twitch.ErrAuthFailed), errors.Is(err, twitch.ErrSendForbidden):
		return OutcomeAuthFailed, "rejected"
	case errors.Is(err, twitch.ErrSendRejected):
		return OutcomeRejected, "rejected"
	default:
		return OutcomeUnavailable, "unknown"
	}
}

// Identity returns the validated sender identity without credential material.
func (s *Service) Identity() auth.TokenIdentity { return s.config.Auth.Identity() }

func (s *Service) Close() error {
	if s.config.Close != nil {
		return s.config.Close()
	}
	return nil
}
