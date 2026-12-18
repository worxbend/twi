package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeapp"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

func (w wiring) newProducerDelivery(ctx context.Context, cfg config.Config, status credentials.Resolution, s cli.DeliverySettings) (*producer.Service, error) {
	if s.Auth == automation.AuthorizationApp {
		return w.newAppProducerDelivery(ctx, cfg, s)
	}
	manager := s.Session
	if manager == nil {
		manager = w.deliveryAuth(cfg, status, s)
	}
	return newUserProducerDelivery(ctx, manager, helix.ClientConfig{ClientID: cfg.Twitch.ClientID, Endpoint: w.endpoints.helix}, irc.ProducerConfig{Quota: w.quota}, s)
}

// deliveryAuth is the token manager of the user-token delivery s selects,
// when it sends for no chat session. s.Secrets, when set, learns the starting
// credentials and, as readerAuth's sink does, every token the manager
// installs before it installs it.
func (w wiring) deliveryAuth(cfg config.Config, status credentials.Resolution, s cli.DeliverySettings) *runtimeauth.Manager {
	if s.Secrets != nil {
		starting := cfg.Twitch.TokenCredentials()
		s.Secrets.AddSecrets(starting.OAuthToken, starting.RefreshToken, starting.ClientSecret)
	}
	return w.newTokenManager(cfg, status, s.Secrets, deliveryScopes(s)...)
}

// deliveryScopes are the scopes the user-token delivery s selects needs.
func deliveryScopes(s cli.DeliverySettings) []auth.Scope {
	if s.Transport == automation.TransportIRC {
		return []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit}
	}
	return []auth.Scope{auth.ScopeUserWriteChat}
}

// newUserProducerDelivery builds a user-token delivery on hc and ic, which a
// test points at fakes. A chat session's manager requires only the scopes
// chat needs, so the delivery checks its own once the token validates.
func newUserProducerDelivery(ctx context.Context, manager *runtimeauth.Manager, hc helix.ClientConfig, ic irc.ProducerConfig, s cli.DeliverySettings) (*producer.Service, error) {
	setup, cancel := context.WithTimeout(ctx, s.ConnectTimeout)
	defer cancel()
	if err := manager.Validate(setup); err != nil {
		return nil, err
	}
	if missing := auth.MissingScopes(manager.Scopes(), deliveryScopes(s)); len(missing) > 0 {
		return nil, &runtimeauth.ScopeMissingError{Missing: missing}
	}
	hc = helixSendConfig(hc, manager.Token, s)
	config := producerConfig(manager, moderatorProof{manager, helix.NewModeratedChannelsClient(hc)}, hc, ic.Quota, s)
	if s.Transport == automation.TransportIRC {
		ic.Login, ic.Token = manager.Identity().Login, manager.Token
		session, err := irc.NewProducer(ctx, ic)
		if err != nil {
			return nil, err
		}
		config.AllowAction, config.Close, config.Sender = true, session.Close, ircSender{session, s.RequestTimeout}
	}
	return producer.New(config)
}

// producerConfig is the producer configuration both deliveries start from:
// authz and proof, s's lookup and refresh timeouts, channel lookup and sends
// over Helix client hc, and pacing by quota. An IRC delivery replaces the
// sender; an app-token delivery adds its destination check.
func producerConfig(authz producer.Authorization, proof producer.RoleProof, hc helix.ClientConfig, quota *sendquota.Store, s cli.DeliverySettings) producer.Config {
	return producer.Config{Auth: authz, RoleProof: proof, LookupTimeout: s.ConnectTimeout, RefreshTimeout: s.RequestTimeout,
		Resolver: channelResolver{helix.NewUsersClient(hc)}, Quota: sendPermits{quota, s},
		Sender: helixSender{helix.NewSendChatClient(hc), s.ForSourceOnly()}}
}

// helixSendConfig is hc with the producer's token and request timeout. With
// --rate-limit fail a rejected Helix request fails at once, without a retry.
func helixSendConfig(hc helix.ClientConfig, token func() string, s cli.DeliverySettings) helix.ClientConfig {
	hc.OAuthTokenSource, hc.RequestTimeout = token, s.RequestTimeout
	if s.Rate == cli.RateFail {
		hc.RetryPolicy = &helix.RetryPolicy{Wait: false}
	}
	return hc
}

// ircAcknowledgement maps an IRC send error onto the acknowledgement that
// Deliver turns into a receipt and exit code. A written message is only
// unconfirmed: IRC returns no message ID. An auth failure keeps
// twitch.ErrAuthFailed, so Deliver refreshes once. A refused JOIN means Twitch
// did not take the message, so it is a drop like Helix is_sent=false
// (rejected, exit 5), not an unknown outcome.
func ircAcknowledgement(err error) (producer.Acknowledgement, error) {
	if refused, ok := errors.AsType[*irc.JoinRefusedError](err); ok {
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

func (w wiring) newAppProducerDelivery(ctx context.Context, cfg config.Config, s cli.DeliverySettings) (*producer.Service, error) {
	tokens := runtimeapp.NewTokens(helix.NewAppTokenClient(helix.AppTokenConfig{ClientID: cfg.Twitch.ClientID, ClientSecret: cfg.Twitch.ClientSecret, TokenURL: w.endpoints.oauthToken, ValidateURL: w.endpoints.oauthValidate}))
	setup, cancel := context.WithTimeout(ctx, s.ConnectTimeout)
	defer cancel()
	if err := tokens.ValidateIfDue(setup); err != nil {
		return nil, err
	}
	hc := helixSendConfig(helix.ClientConfig{ClientID: cfg.Twitch.ClientID, Endpoint: w.endpoints.helix}, tokens.Token, s)
	users := helix.NewUsersClient(hc)
	sender, err := users.GetUsers(setup, broadcast.UserLookupRequest{UserLogins: []string{s.SenderLogin}})
	if err != nil {
		return nil, classifyHelixAuthError(err)
	}
	if len(sender) != 1 {
		return nil, fmt.Errorf("explicit app sender login unavailable: %w", twitch.ErrAuthFailed)
	}
	manager, err := runtimeapp.New(runtimeapp.Config{Tokens: tokens, Sender: auth.TokenIdentity{UserID: sender[0].UserID, Login: sender[0].Login},
		Grants: helix.NewAuthorizationClient(hc), Moderators: helix.NewModeratedChannelsClient(hc)})
	if err != nil {
		return nil, err
	}
	config := producerConfig(manager, manager, hc, w.quota, s)
	config.AuthorizeDestination = manager.AuthorizeDestination
	return producer.New(config)
}

// channelResolver is the producer Resolver over Helix user lookup.
type channelResolver struct{ users *helix.UsersClient }

func (r channelResolver) Resolve(ctx context.Context, login string) (string, error) {
	resolved, err := r.users.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: []string{login}})
	if err != nil {
		return "", err
	}
	if len(resolved) != 1 {
		return "", errors.New("channel unavailable")
	}
	return resolved[0].UserID, nil
}

// sendPermits is the producer Quota over the local send quota, paced by settings.
type sendPermits struct {
	store    *sendquota.Store
	settings cli.DeliverySettings
}

func (q sendPermits) PermitRole(ctx context.Context, account, channel string, role producer.Role) error {
	quota, err := quotaRole(role)
	if err != nil {
		return err
	}
	err = q.store.AcquireForRole(ctx, sendquota.Permit{
		Account:  account,
		Channel:  channel,
		Role:     quota,
		Policy:   sendquota.FailFastIf(q.settings.Rate == cli.RateFail),
		Interval: q.settings.MinInterval,
	})
	if errors.Is(err, sendquota.ErrLimited) {
		return errors.Join(producer.ErrLimited, err)
	}
	return err
}

// quotaRole maps the producer's pacing role onto the quota journal's role.
// An unknown role is refused so it cannot be paced as a known privilege.
func quotaRole(role producer.Role) (sendquota.Role, error) {
	switch role {
	case producer.RoleNormal:
		return sendquota.RoleNormal, nil
	case producer.RoleBroadcaster:
		return sendquota.RoleBroadcaster, nil
	case producer.RoleModerator:
		return sendquota.RoleModerator, nil
	default:
		return "", errors.New("invalid send role")
	}
}

// moderatorProof is the producer RoleProof over Helix moderated channels for
// a user token. It proves nothing without the moderated-channels scope.
type moderatorProof struct {
	manager *runtimeauth.Manager
	roles   *helix.ModeratedChannelsClient
}

func (p moderatorProof) ModeratorProof(ctx context.Context, broadcasterID string) (bool, error) {
	if !slices.Contains(p.manager.Scopes(), auth.ScopeUserReadModeratedChannels) {
		return false, nil
	}
	proof, err := p.roles.GetModeratedChannels(ctx, p.manager.Identity().UserID, []string{broadcasterID})
	return len(proof) == 1 && proof[0].BroadcasterID == broadcasterID, err
}

// helixSender is the producer Sender over Helix; sourceOnly is app-token only.
type helixSender struct {
	client     *helix.SendChatClient
	sourceOnly *bool
}

func (s helixSender) Send(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
	receipt, err := s.client.Send(ctx, helix.SendChatRequest{BroadcasterID: request.BroadcasterID, SenderID: request.SenderID, Message: request.Text, ReplyToMessageID: request.Reply, ForSourceOnly: s.sourceOnly})
	return helixAcknowledgement(receipt), err
}

// ircSender is the producer Sender over an IRC session, timeout per send.
type ircSender struct {
	session *irc.Producer
	timeout time.Duration
}

func (s ircSender) Send(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
	bounded, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	return ircAcknowledgement(s.session.Send(bounded, twitch.OutboundMessage{Channel: request.Channel.String(), Text: request.Text, ReplyToMessageID: request.Reply, Action: request.Action}))
}
