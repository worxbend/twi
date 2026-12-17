// Package runtimeapp owns explicit app-token sending authorization. App tokens
// remain in memory and are isolated from saved user tokens and refresh grants.
package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

type TokenProvider interface {
	Acquire(context.Context) (secret.Secret, time.Time, error)
	Validate(context.Context, secret.Secret) error
}
type GrantLookup interface {
	GetGrants(context.Context, []string) ([]auth.AuthorizationGrant, error)
}

// acquireTimeout bounds one shared app token grant.
const acquireTimeout = 30 * time.Second

// Tokens holds the in-memory app token. Build it first, so the sender can be
// resolved with Token before the Manager exists. Readers never wait for the
// network: validation and acquisition run unlocked, and mu guards only the
// swap of their results. Concurrent refreshes share one grant through
// refreshes.
type Tokens struct {
	provider  TokenProvider
	Now       func() time.Time // optional clock seam; defaults to time.Now
	refreshes singleflight.Group

	mu                 sync.RWMutex
	token              secret.Secret
	expires, validated time.Time
}

func NewTokens(provider TokenProvider) *Tokens { return &Tokens{provider: provider} }
func (t *Tokens) Token() string                { return t.current().Reveal() }

func (t *Tokens) now() time.Time {
	if t != nil && t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// ValidateIfDue replaces a missing or expiring token, and revalidates the
// current one hourly, replacing it when the provider rejects it.
func (t *Tokens) ValidateIfDue(ctx context.Context) error {
	if t == nil || t.provider == nil {
		return errors.New("app token provider missing")
	}
	t.mu.RLock()
	token, expires, validated := t.token, t.expires, t.validated
	t.mu.RUnlock()
	now := t.now()
	if !token.Present() || expires.Sub(now) < time.Minute {
		return t.refreshFrom(ctx, token)
	}
	if !validated.IsZero() && now.Sub(validated) < time.Hour {
		return nil
	}
	if err := t.provider.Validate(ctx, token); err != nil {
		return t.refreshFrom(ctx, token)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token == token {
		t.validated = t.now()
	}
	return nil
}

// Refresh replaces the current token.
func (t *Tokens) Refresh(ctx context.Context) error {
	if t == nil || t.provider == nil {
		return errors.New("app token provider missing")
	}
	return t.refreshFrom(ctx, t.current())
}

// refreshFrom replaces stale with a new grant. Concurrent callers share one
// grant, and a caller whose stale token was already replaced does not ask
// for another. The shared grant runs on its own time, not on the context of
// the caller that started it, so that caller's cancellation cannot fail the
// others; each caller stops waiting when its own context ends, and a caller
// whose context has already ended starts none.
func (t *Tokens) refreshFrom(ctx context.Context, stale secret.Secret) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	shared := t.refreshes.DoChan("refresh", func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), acquireTimeout)
		defer cancel()
		return nil, t.replace(detached, stale)
	})
	select {
	case result := <-shared:
		return result.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// replace swaps in a new token unless stale is no longer current.
func (t *Tokens) replace(ctx context.Context, stale secret.Secret) error {
	if t == nil || t.provider == nil {
		return errors.New("app token provider missing")
	}
	if t.current() != stale {
		return nil
	}
	token, expires, err := t.provider.Acquire(ctx)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.token, t.expires, t.validated = token, expires, t.now()
	return nil
}

func (t *Tokens) current() secret.Secret {
	if t == nil {
		return ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.token
}

// Config is a finished app sender: Tokens, Grants and Sender.UserID are
// required; Moderators is optional.
type Config struct {
	Tokens     *Tokens
	Grants     GrantLookup
	Moderators broadcast.ModeratedChannelLookup
	Sender     auth.TokenIdentity
}

// Manager authorizes app-token sends. New fixes its config; only the
// moderator proofs change after that.
type Manager struct {
	*Tokens
	grants     GrantLookup
	roles      broadcast.ModeratedChannelLookup
	sender     auth.TokenIdentity
	proofMu    sync.RWMutex
	moderators map[string]bool
}

// New returns a Manager, or an error when config lacks Tokens, Grants or
// Sender.UserID. A missing sender ID wraps twitch.ErrAuthFailed.
func New(config Config) (*Manager, error) {
	if config.Tokens == nil || config.Tokens.provider == nil || config.Grants == nil {
		return nil, errors.New("app manager requires tokens with a provider and a grant lookup")
	}
	if config.Sender.UserID == "" {
		return nil, fmt.Errorf("app sender identity missing: %w", twitch.ErrAuthFailed)
	}
	return &Manager{Tokens: config.Tokens, grants: config.Grants, roles: config.Moderators, sender: config.Sender, moderators: map[string]bool{}}, nil
}
func (m *Manager) Identity() auth.TokenIdentity { return m.sender }

// AuthorizeDestination rechecks remote grants/roles before every application send.
// A granted bot scope alone never proves permission in a broadcaster's room.
func (m *Manager) AuthorizeDestination(ctx context.Context, broadcasterID string) error {
	sender, roles := m.sender, m.roles
	ids := []string{sender.UserID}
	if broadcasterID != sender.UserID {
		ids = append(ids, broadcasterID)
	}
	grants, err := m.grants.GetGrants(ctx, ids)
	if err != nil {
		return err
	}
	byID := map[string]auth.AuthorizationGrant{}
	for _, grant := range grants {
		byID[grant.UserID] = grant
	}
	bot := byID[sender.UserID]
	if !bot.Authorized || !slices.Contains(bot.Scopes, auth.ScopeUserWriteChat) || !slices.Contains(bot.Scopes, auth.ScopeUserBot) {
		return fmt.Errorf("sender must authorize user:write:chat and user:bot for this app: %w", twitch.ErrAuthFailed)
	}
	broadcaster := byID[broadcasterID]
	channelBot := broadcaster.Authorized && slices.Contains(broadcaster.Scopes, auth.ScopeChannelBot)
	verified := false
	if roles != nil && slices.Contains(bot.Scopes, auth.ScopeUserReadModeratedChannels) && sender.UserID != broadcasterID {
		proof, err := roles.GetModeratedChannels(ctx, sender.UserID, []string{broadcasterID})
		if err != nil && !channelBot {
			return err
		}
		verified = err == nil && len(proof) == 1 && proof[0].BroadcasterID == broadcasterID
	}
	m.proofMu.Lock()
	if len(m.moderators) >= 100 {
		clear(m.moderators)
	}
	m.moderators[broadcasterID] = verified
	m.proofMu.Unlock()
	if channelBot || verified {
		return nil
	}
	return fmt.Errorf("broadcaster must authorize channel:bot or sender must have verified moderator status: %w", twitch.ErrAuthFailed)
}
func (m *Manager) ModeratorProof(_ context.Context, id string) (bool, error) {
	m.proofMu.RLock()
	defer m.proofMu.RUnlock()
	return m.moderators[id], nil
}
