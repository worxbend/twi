// Package runtimeauth validates precise capabilities and refreshes headless sessions.
package runtimeauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
	Env         paths.Env // holds the refresh locks; zero is this process's
}

// rotationTimeout bounds a refresh_token grant and the save of its rotation.
// They run on their own time, not the caller's: Twitch redeems the refresh
// token as soon as it answers, so a grant cut short by the caller's deadline
// can leave a rotation that is live at Twitch but never saved.
const rotationTimeout = 30 * time.Second

// sharedRefreshTimeout bounds one shared refresh: the wait for the
// account's lock, the reload, and the rotation.
const sharedRefreshTimeout = time.Minute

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
	creds := m.Credentials()
	result, err := m.check(ctx, creds)
	if err != nil {
		return err
	}
	if (result.Status == auth.TokenValidationExpired || result.Status == auth.TokenValidationMalformed) && creds.RefreshAvailable() {
		return m.refreshFrom(ctx, creds.OAuthToken)
	}
	if applied, err := m.applyIfCurrent(creds.OAuthToken, result); applied {
		return err
	}
	return m.validateCurrent(ctx)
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
	m.validatedAt = time.Now()
	return nil
}
func (m *Manager) ValidateIfDue(ctx context.Context) error {
	m.mu.RLock()
	due := time.Since(m.validatedAt) >= time.Hour
	m.mu.RUnlock()
	if due {
		return m.Validate(ctx)
	}
	return nil
}

// Refresh is only safe after an explicit authentication rejection, never an ambiguous send response.
func (m *Manager) Refresh(ctx context.Context) error {
	return m.refreshFrom(ctx, m.Credentials().OAuthToken)
}

// refreshFrom replaces the stale token and validates its replacement.
// Concurrent callers share one refresh, and a caller whose stale token was
// already replaced does not refresh again: a second grant would spend a
// refresh token Twitch has already rotated.
//
// The shared refresh runs on its own time, not on the context of the caller
// that started it, so that caller's cancellation cannot fail the others.
// Each caller stops waiting when its own context ends, and a caller whose
// context has already ended starts none.
func (m *Manager) refreshFrom(ctx context.Context, stale secret.Secret) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	shared := m.refreshes.DoChan("refresh", func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedRefreshTimeout)
		defer cancel()
		return nil, m.replace(detached, stale)
	})
	select {
	case result := <-shared:
		if result.Err != nil {
			return result.Err
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	return m.validateCurrent(ctx)
}

// replace swaps in new credentials unless stale is no longer current. It runs
// inside the account's cross-process lock, where another process's saved
// token wins over a new grant.
func (m *Manager) replace(ctx context.Context, stale secret.Secret) error {
	current := m.Credentials()
	if current.OAuthToken != stale {
		return nil
	}
	if !current.RefreshAvailable() {
		return fmt.Errorf("OAuth refresh unavailable; run twi login for required capability: %w", twitch.ErrAuthFailed)
	}
	return m.withRefreshLock(ctx, m.lockKey(current), func() error {
		if adopted, err := m.adoptSaved(ctx, current); adopted || err != nil {
			return err
		}
		return m.rotate(ctx, current)
	})
}

// rotate redeems current's refresh token, installs the rotation and saves
// it over the saved token. A failed save leaves the rotation installed: it
// is the newest token, and saved still names the stale one, so the next
// refresh rotates again and saves over it instead of adopting it. A save
// that finds someone else's record adopts that record instead.
func (m *Manager) rotate(ctx context.Context, current auth.TokenCredentials) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rotationTimeout)
	defer cancel()
	rotation, err := m.grant(ctx, current)
	if err != nil {
		return err
	}
	rotated := withRotation(current, rotation)
	m.install(rotated)
	if m.config.Persist == nil {
		return nil
	}
	err = m.config.Persist(ctx, m.saved, rotation)
	if errors.Is(err, auth.ErrSavedCredentialsChanged) {
		if adopted, adoptErr := m.adoptSaved(ctx, rotated); adopted || adoptErr != nil {
			return adoptErr
		}
	}
	if err != nil {
		return credentialStoreError("refreshed token active but private credential persistence failed", err)
	}
	m.saved = ircForm(rotation.AccessToken)
	return nil
}

// adoptSaved installs the saved credentials when another process saved a
// token since this manager last loaded or saved one, and reports whether it
// did. A saved token this manager already knows is older than current when
// current's save failed, so it is never adopted.
func (m *Manager) adoptSaved(ctx context.Context, current auth.TokenCredentials) (bool, error) {
	if m.config.Reload == nil {
		return false, nil
	}
	latest, err := m.config.Reload(ctx)
	if err != nil {
		return false, credentialStoreError("cannot reload private credentials", err)
	}
	saved := ircForm(latest.OAuthToken)
	if saved == "" || saved == m.saved {
		return false, nil
	}
	m.saved = saved
	if saved == ircForm(current.OAuthToken) {
		return false, nil
	}
	m.install(latest)
	return true, nil
}

// ircForm is token as the store and the IRC transport spell it.
func ircForm(token secret.Secret) secret.Secret {
	return secret.NewSecret(twitch.NormalizeIRCOAuthToken(token.Reveal()))
}

// grant runs the refresh_token grant for current and returns the rotation:
// the access token in its IRC form and the refresh token now in effect.
func (m *Manager) grant(ctx context.Context, current auth.TokenCredentials) (auth.RefreshResult, error) {
	if m.config.Refresh == nil {
		return auth.RefreshResult{}, errNotConfigured
	}
	tokens, err := m.config.Refresh(ctx, current)
	if err != nil {
		return auth.RefreshResult{}, refreshFailure(err, current.Credential().Client)
	}
	if !tokens.AccessToken.Present() {
		return auth.RefreshResult{}, twitch.NewSafeError("invalid OAuth refresh response", errors.New("access_token missing"))
	}
	rotation := tokens
	rotation.AccessToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(tokens.AccessToken.Reveal()))
	rotation.RefreshTokenUpdated = tokens.RefreshToken.Present()
	if !rotation.RefreshTokenUpdated {
		rotation.RefreshToken = current.RefreshToken
	}
	rotation.RefreshedAt = time.Now()
	return rotation, nil
}

// withRotation returns current holding the tokens of rotation.
func withRotation(current auth.TokenCredentials, rotation auth.RefreshResult) auth.TokenCredentials {
	current.OAuthToken = rotation.AccessToken
	current.RefreshToken = rotation.RefreshToken
	return current
}

func (m *Manager) install(creds auth.TokenCredentials) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.creds = creds
}

// refreshFailure is the session error for a failed refresh_token grant. Only
// a refusal of the grant itself (400, 401, 403) is an auth failure; the
// cause's text can carry tokens, so it stays behind a safe message. A refused
// secretless refresh names the secret: twi cannot know whether app is a
// public client, and a confidential one needs it.
func refreshFailure(err error, app auth.ClientApp) error {
	var refusal *auth.TokenStatusError
	switch {
	case errors.As(err, &refusal) && isGrantRefusal(refusal.Status) && !app.Secret.Present():
		return fmt.Errorf("OAuth refresh rejected (HTTP %d); a confidential Twitch application also needs TWI_TWITCH_CLIENT_SECRET, else run twi login: %w", refusal.Status, twitch.ErrAuthFailed)
	case errors.As(err, &refusal) && isGrantRefusal(refusal.Status):
		return fmt.Errorf("OAuth refresh rejected (HTTP %d); run twi login: %w", refusal.Status, twitch.ErrAuthFailed)
	case errors.As(err, &refusal):
		return fmt.Errorf("OAuth refresh endpoint unavailable (HTTP %d)", refusal.Status)
	case errors.Is(err, auth.ErrTokenResponseInvalid), errors.Is(err, auth.ErrTokenResponseUnreadable):
		return twitch.NewSafeError("invalid OAuth refresh response", err)
	default:
		return twitch.NewSafeError("OAuth refresh request failed", err)
	}
}

func isGrantRefusal(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden
}

// credentialStoreError hides cause's text, which can carry tokens, while
// errors.Is and errors.As still reach both auth.ErrCredentialStore and cause.
func credentialStoreError(detail string, cause error) error {
	return twitch.NewSafeError(detail+": "+auth.ErrCredentialStore.Error(), errors.Join(auth.ErrCredentialStore, cause))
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
