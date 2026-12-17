package runtimeapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

type appTokens struct{ calls int }

func (t *appTokens) Acquire(context.Context) (secret.Secret, time.Time, error) {
	t.calls++
	return secret.NewSecret("fake-app-token"), time.Now().Add(time.Hour), nil
}
func (t *appTokens) Validate(context.Context, secret.Secret) error { return nil }

type grants struct {
	senderScopes []auth.Scope
	channelBot   bool
	calls        int
}

func (g *grants) GetGrants(_ context.Context, ids []string) ([]auth.AuthorizationGrant, error) {
	g.calls++
	result := []auth.AuthorizationGrant{}
	for _, id := range ids {
		scopes := []auth.Scope{}
		if id == "sender" {
			scopes = g.senderScopes
		}
		if id == "broadcaster" && g.channelBot {
			scopes = []auth.Scope{"channel:bot"}
		}
		result = append(result, auth.AuthorizationGrant{UserID: id, Authorized: true, Scopes: scopes})
	}
	return result, nil
}

type moderatorProof struct {
	verified bool
	calls    int
}

func (m *moderatorProof) GetModeratedChannels(context.Context, string, []string) ([]broadcast.ModeratedChannel, error) {
	m.calls++
	if m.verified {
		return []broadcast.ModeratedChannel{{BroadcasterID: "broadcaster"}}, nil
	}
	return nil, nil
}
func mustNew(t *testing.T, config Config) *Manager {
	t.Helper()
	manager, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func TestNewRejectsAnUnfinishedSender(t *testing.T) {
	t.Parallel()
	tokens, sender := NewTokens(&appTokens{}), auth.TokenIdentity{UserID: "sender", Login: "bot"}
	for name, tc := range map[string]struct {
		config   Config
		authFail bool
	}{
		"no tokens":    {config: Config{Grants: &grants{}, Sender: sender}},
		"nil provider": {config: Config{Tokens: NewTokens(nil), Grants: &grants{}, Sender: sender}},
		"no grants":    {config: Config{Tokens: tokens, Sender: sender}},
		"no sender id": {config: Config{Tokens: tokens, Grants: &grants{}, Sender: auth.TokenIdentity{Login: "bot"}}, authFail: true},
	} {
		manager, err := New(tc.config)
		if err == nil || manager != nil {
			t.Fatalf("%s: New = %v, %v; want an error", name, manager, err)
		}
		if got := errors.Is(err, twitch.ErrAuthFailed); got != tc.authFail {
			t.Fatalf("%s: errors.Is(ErrAuthFailed) = %v, want %v: %v", name, got, tc.authFail, err)
		}
	}
	if _, err := New(Config{Tokens: tokens, Grants: &grants{}, Sender: sender}); err != nil {
		t.Fatalf("finished sender rejected: %v", err)
	}
}
func TestAppAuthorizationRequiresFreshDelegatedSenderAndDestinationGrants(t *testing.T) {
	t.Parallel()
	tokens := &appTokens{}
	authority := &grants{senderScopes: []auth.Scope{"user:write:chat", "user:bot"}, channelBot: true}
	manager := mustNew(t, Config{Tokens: NewTokens(tokens), Grants: authority, Sender: auth.TokenIdentity{UserID: "sender", Login: "bot"}})
	if err := manager.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.AuthorizeDestination(context.Background(), "broadcaster"); err != nil {
		t.Fatal(err)
	}
	authority.channelBot = false
	if err := manager.AuthorizeDestination(context.Background(), "broadcaster"); !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("revoked destination grant ignored: %v", err)
	}
	authority.channelBot = true
	authority.senderScopes = []auth.Scope{"user:write:chat"}
	if err := manager.AuthorizeDestination(context.Background(), "broadcaster"); !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("missing bot delegation ignored: %v", err)
	}
	if authority.calls != 3 || tokens.calls != 1 {
		t.Fatalf("fresh grant checks=%d token acquisitions=%d", authority.calls, tokens.calls)
	}
}
func TestAppModeratorAlternativeRequiresActualRoleProof(t *testing.T) {
	t.Parallel()
	authority := &grants{senderScopes: []auth.Scope{"user:write:chat", "user:bot", "user:read:moderated_channels"}}
	roles := &moderatorProof{verified: true}
	manager := mustNew(t, Config{Tokens: NewTokens(&appTokens{}), Grants: authority, Moderators: roles, Sender: auth.TokenIdentity{UserID: "sender"}})
	if err := manager.AuthorizeDestination(context.Background(), "broadcaster"); err != nil {
		t.Fatal(err)
	}
	if verified, _ := manager.ModeratorProof(context.Background(), "broadcaster"); !verified {
		t.Fatal("current moderator proof lost")
	}
	roles.verified = false
	if err := manager.AuthorizeDestination(context.Background(), "broadcaster"); !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("role revocation ignored: %v", err)
	}
	if verified, _ := manager.ModeratorProof(context.Background(), "broadcaster"); verified {
		t.Fatal("stale moderator privilege retained")
	}
}

func TestTokensRejectNilReceiverOrProvider(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tokens := range map[string]*Tokens{
		"nil receiver": nil,
		"nil provider": NewTokens(nil),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := tokens.Token(); got != "" {
				t.Fatalf("Token() = %q, want empty", got)
			}
			if err := tokens.ValidateIfDue(ctx); err == nil {
				t.Fatal("ValidateIfDue() = nil, want error")
			}
			if err := tokens.Refresh(ctx); err == nil {
				t.Fatal("Refresh() = nil, want error")
			}
			if err := tokens.replace(ctx, ""); err == nil {
				t.Fatal("replace() = nil, want error")
			}
		})
	}
}

type clockedProvider struct {
	now       func() time.Time
	acquires  int
	validates int
}

func (p *clockedProvider) Acquire(context.Context) (secret.Secret, time.Time, error) {
	p.acquires++
	return secret.NewSecret("fake-app-token"), p.now().Add(2 * time.Hour), nil
}

func (p *clockedProvider) Validate(context.Context, secret.Secret) error {
	p.validates++
	return nil
}

func TestTokensNowDrivesExpirationAndRevalidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	provider := &clockedProvider{now: func() time.Time { return now }}
	tokens := NewTokens(provider)
	tokens.Now = func() time.Time { return now }

	if err := tokens.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Minute)
	if err := tokens.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if provider.acquires != 1 || provider.validates != 0 {
		t.Fatalf("before 1h: acquires=%d validates=%d, want 1/0", provider.acquires, provider.validates)
	}

	now = now.Add(time.Minute)
	if err := tokens.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if provider.acquires != 1 || provider.validates != 1 {
		t.Fatalf("at 1h: acquires=%d validates=%d, want 1/1", provider.acquires, provider.validates)
	}

	now = now.Add(59*time.Minute + 30*time.Second)
	if err := tokens.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if provider.acquires != 2 {
		t.Fatalf("near expiry: acquires=%d, want 2", provider.acquires)
	}
}
