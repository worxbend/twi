// Package runtimeauth validates precise capabilities and refreshes headless sessions.
package runtimeauth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// RefreshFunc runs the refresh_token grant for creds. The composition root
// chooses it, and the endpoint and HTTP client behind it.
type RefreshFunc func(ctx context.Context, creds auth.TokenCredentials) (auth.RefreshResult, error)

// EndpointRefresh is the RefreshFunc over a Twitch token endpoint.
func EndpointRefresh(endpoint auth.TokenEndpoint) RefreshFunc {
	return func(ctx context.Context, creds auth.TokenCredentials) (auth.RefreshResult, error) {
		tokens, err := endpoint.Refresh(ctx, creds.Credential().Client, creds.RefreshToken)
		return auth.RefreshResult{
			AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken,
			TokenType: tokens.TokenType, Scopes: tokens.Scopes, ExpiresAt: tokens.ExpiresAt,
		}, err
	}
}

// Config is what a Manager needs. Validator and Refresh are required: the
// composition root injects the Twitch adapters.
//
// Reload and Persist must be paired when credentials came from the private store.
// Explicit environment credentials remain in memory and never overwrite saved credentials.
//
// Persist receives each rotation the manager installs: the new access token,
// the refresh token now in effect (the old one when Twitch did not rotate
// it), the response's token type, scopes and expiry, and when it happened.
// It also gets replaced, the saved access token the rotation replaces, and
// must save only over it; auth.ErrSavedCredentialsChanged reports a record
// someone else changed, which the manager then adopts.
//
// LockKey names the cross-process lock refreshes hold (WithCredentialLock).
// Set it to the key of the store Reload and Persist use, so `twi login` and
// `twi logout` exclude refreshes; empty means a lock per client and login.
type Config struct {
	Credentials auth.TokenCredentials
	Required    []auth.Scope
	Validator   auth.TokenValidator
	Refresh     RefreshFunc
	Reload      func(context.Context) (auth.TokenCredentials, error)
	Persist     func(ctx context.Context, replaced secret.Secret, rotation auth.RefreshResult) error
	LockKey     string
	Env         paths.Env        // holds the refresh locks; zero is this process's
	Now         func() time.Time // optional clock seam; defaults to time.Now
}

// Manager owns one account's token for a process. Readers never wait for the
// network: validation and refresh run unlocked, and mu guards only the swap
// of their results. Concurrent refreshes share one grant through refreshes.
type Manager struct {
	config    Config
	refreshes singleflight.Group
	// saved is the access token, in IRC form, this manager last loaded from
	// or saved to the private store. A saved token that differs from it was
	// written by another process. Only replace touches it, and refreshes
	// runs one replace at a time.
	saved secret.Secret

	mu          sync.RWMutex
	creds       auth.TokenCredentials
	identity    auth.TokenIdentity
	scopes      []auth.Scope
	validatedAt time.Time
	lastRefresh auth.RefreshResult
}

// errNotConfigured reports a Config without its required Validator or
// Refresh: a wiring defect, never a Twitch answer.
var errNotConfigured = errors.New("runtimeauth: token validator or refresh not configured")

// ScopeMissingError is a token that validates but lacks scopes the command
// needs. It wraps twitch.ErrAuthFailed.
type ScopeMissingError struct {
	Missing []auth.Scope
}

func (e *ScopeMissingError) Error() string {
	return fmt.Sprintf("auth_scope_missing: requires %v; run twi login --capability chat-read, chat-send, or eventsub-read: %v", auth.ScopeValues(e.Missing), twitch.ErrAuthFailed)
}

func (e *ScopeMissingError) Unwrap() error { return twitch.ErrAuthFailed }

func New(cfg Config) *Manager {
	return &Manager{config: cfg, creds: cfg.Credentials, saved: ircForm(cfg.Credentials.OAuthToken)}
}

func (m *Manager) now() time.Time {
	if m.config.Now != nil {
		return m.config.Now()
	}
	return time.Now()
}

func (m *Manager) Token() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.creds.OAuthToken.Reveal()
}

func (m *Manager) Identity() auth.TokenIdentity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.identity
}

// Validate checks the current token and refreshes it once when Twitch calls
// it expired or malformed.
func (m *Manager) Validate(ctx context.Context) error {
	outcome, err := m.validateDetail(ctx, false)
	if err != nil {
		return err
	}
	return outcome.PersistError()
}

// ValidateDetail checks the current token like Validate, refreshing once when
// expired or malformed. If that refresh could not persist, the rotated token
// stays active and validated, and PersistWarning reports the save failure.
func (m *Manager) ValidateDetail(ctx context.Context) (RefreshOutcome, error) {
	return m.validateDetail(ctx, true)
}

func (m *Manager) validateDetail(ctx context.Context, validateOnPersistFailure bool) (RefreshOutcome, error) {
	creds := m.Credentials()
	result, err := m.check(ctx, creds)
	if err != nil {
		return RefreshOutcome{}, err
	}
	if (result.Status == auth.TokenValidationExpired || result.Status == auth.TokenValidationMalformed) && creds.RefreshAvailable() {
		return m.refreshOutcomeFrom(ctx, creds.OAuthToken, validateOnPersistFailure)
	}
	if applied, err := m.applyIfCurrent(creds.OAuthToken, result); applied {
		return RefreshOutcome{}, err
	}
	return RefreshOutcome{}, m.validateCurrent(ctx)
}

// validateCurrent checks the current token without refreshing it. A refresh
// that lands mid-check makes the answer stale, so the replacement is checked
// once more; a token replaced again is left to its refresher, which validates
// what it installs.
func (m *Manager) validateCurrent(ctx context.Context) error {
	for range 2 {
		creds := m.Credentials()
		result, err := m.check(ctx, creds)
		if err != nil {
			return err
		}
		if applied, err := m.applyIfCurrent(creds.OAuthToken, result); applied {
			return err
		}
	}
	return nil
}

func (m *Manager) check(ctx context.Context, creds auth.TokenCredentials) (auth.TokenValidationResult, error) {
	if m.config.Validator == nil {
		return auth.TokenValidationResult{}, errNotConfigured
	}
	return m.config.Validator.ValidateToken(ctx, creds)
}

// applyIfCurrent records result when token is still the current one, and
// reports whether it did.
func (m *Manager) applyIfCurrent(token secret.Secret, result auth.TokenValidationResult) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.creds.OAuthToken != token {
		return false, nil
	}
	return true, m.applyLocked(result)
}

func (m *Manager) applyLocked(result auth.TokenValidationResult) error {
	if m.identity.UserID != "" && result.Identity.UserID != m.identity.UserID {
		return fmt.Errorf("OAuth token account changed during session: %w", twitch.ErrAuthFailed)
	}
	if auth.LoginMismatch(m.creds.Username, result.Identity.Login) {
		return fmt.Errorf("OAuth token belongs to another account: %w", twitch.ErrAuthFailed)
	}
	if result.ClientID != "" && m.creds.ClientID != "" && result.ClientID != m.creds.ClientID {
		return fmt.Errorf("OAuth token belongs to another client application: %w", twitch.ErrAuthFailed)
	}
	if result.Status != auth.TokenValidationValid && result.Status != auth.TokenValidationMissingScope {
		return fmt.Errorf("OAuth token invalid; run twi login for required capability: %w", twitch.ErrAuthFailed)
	}
	if missing := auth.MissingScopes(result.Scopes, m.config.Required); len(missing) > 0 {
		return &ScopeMissingError{Missing: missing}
	}
	if m.creds.Username == "" {
		m.creds.Username = result.Identity.Login
	}
	m.identity = result.Identity
	m.scopes = append([]auth.Scope(nil), result.Scopes...)
	m.validatedAt = m.now()
	return nil
}

func (m *Manager) ValidateIfDue(ctx context.Context) error {
	m.mu.RLock()
	validatedAt := m.validatedAt
	m.mu.RUnlock()
	if validatedAt.IsZero() || m.now().Sub(validatedAt) >= time.Hour {
		return m.Validate(ctx)
	}
	return nil
}

// Credentials returns a private snapshot for a transport adapter. Never print it.
func (m *Manager) Credentials() auth.TokenCredentials {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.creds
}

// Scopes returns a copy of currently validated grants for optional reader capabilities.
func (m *Manager) Scopes() []auth.Scope {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]auth.Scope(nil), m.scopes...)
}
