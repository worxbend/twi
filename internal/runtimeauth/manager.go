// Package runtimeauth validates precise capabilities and refreshes headless sessions.
package runtimeauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
)

var ErrCredentialStore = errors.New("private credential store failure")

// Reload and Persist must be paired when credentials came from the private store.
// Explicit environment credentials remain in memory and never overwrite saved credentials.
type Config struct {
	Credentials twitch.TokenCredentials
	Required    []auth.Scope
	Validator   twitch.TokenValidator
	HTTPClient  *http.Client
	TokenURL    string
	Reload      func(context.Context) (twitch.TokenCredentials, error)
	Persist     func(context.Context, twitch.TokenCredentials) error
}
type Manager struct {
	mu          sync.RWMutex
	config      Config
	tokens      auth.TokenEndpoint
	identity    twitch.TokenIdentity
	scopes      []auth.Scope
	validatedAt time.Time
}

func New(cfg Config) *Manager {
	if cfg.Validator == nil {
		cfg.Validator = helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{HTTPClient: cfg.HTTPClient})
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Manager{config: cfg, tokens: auth.TokenEndpoint{URL: cfg.TokenURL, Client: cfg.HTTPClient}}
}
func (m *Manager) Token() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Credentials.OAuthToken.Reveal()
}
func (m *Manager) Identity() twitch.TokenIdentity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.identity
}
func (m *Manager) Validate(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	result, err := m.config.Validator.ValidateToken(ctx, m.config.Credentials)
	if err != nil {
		return err
	}
	if (result.Status == twitch.TokenValidationExpired || result.Status == twitch.TokenValidationMalformed) && m.config.Credentials.RefreshAvailable() {
		if err = m.refreshLocked(ctx); err != nil {
			return err
		}
		return m.validateLocked(ctx)
	}
	return m.applyValidation(result)
}
func (m *Manager) validateLocked(ctx context.Context) error {
	result, err := m.config.Validator.ValidateToken(ctx, m.config.Credentials)
	if err != nil {
		return err
	}
	return m.applyValidation(result)
}
func (m *Manager) applyValidation(result twitch.TokenValidationResult) error {
	if m.identity.UserID != "" && result.Identity.UserID != m.identity.UserID {
		return fmt.Errorf("OAuth token account changed during session: %w", twitch.ErrAuthFailed)
	}
	if twitch.LoginMismatch(m.config.Credentials.Username, result.Identity.Login) {
		return fmt.Errorf("OAuth token belongs to another account: %w", twitch.ErrAuthFailed)
	}
	if result.ClientID != "" && m.config.Credentials.ClientID != "" && result.ClientID != m.config.Credentials.ClientID {
		return fmt.Errorf("OAuth token belongs to another client application: %w", twitch.ErrAuthFailed)
	}
	if result.Status != twitch.TokenValidationValid && result.Status != twitch.TokenValidationMissingScope {
		return fmt.Errorf("OAuth token invalid; run twi login for required capability: %w", twitch.ErrAuthFailed)
	}
	if missing := auth.MissingScopes(result.Scopes, m.config.Required); len(missing) > 0 {
		return fmt.Errorf("auth_scope_missing: requires %v; run twi login --capability chat-read, chat-send, or eventsub-read: %w", auth.ScopeValues(missing), twitch.ErrAuthFailed)
	}
	if m.config.Credentials.Username == "" {
		m.config.Credentials.Username = result.Identity.Login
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.refreshLocked(ctx); err != nil {
		return err
	}
	return m.validateLocked(ctx)
}
func (m *Manager) refreshLocked(ctx context.Context) error {
	previous := m.config.Credentials
	if !previous.RefreshAvailable() {
		return fmt.Errorf("OAuth refresh unavailable; run twi login for required capability: %w", twitch.ErrAuthFailed)
	}
	return withRefreshLock(ctx, previous.ClientID+":"+strings.ToLower(previous.Username), func() error {
		if m.config.Reload != nil {
			latest, err := m.config.Reload(ctx)
			if err != nil {
				return credentialStoreError("cannot reload private credentials", err)
			}
			if latest.OAuthToken != "" && latest.OAuthToken != previous.OAuthToken {
				m.config.Credentials = latest
				return nil
			}
		}
		app := previous.Credential().Client
		tokens, err := m.tokens.Refresh(ctx, app, previous.RefreshToken)
		if err != nil {
			return refreshFailure(err, app)
		}
		if !tokens.AccessToken.Present() {
			return twitch.NewSafeError("invalid OAuth refresh response", errors.New("access_token missing"))
		}
		refreshed := previous
		refreshed.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(tokens.AccessToken.Reveal()))
		if tokens.RefreshToken.Present() {
			refreshed.RefreshToken = tokens.RefreshToken
		}
		m.config.Credentials = refreshed
		if m.config.Persist != nil {
			if err = m.config.Persist(ctx, refreshed); err != nil {
				return credentialStoreError("refreshed token active but private credential persistence failed", err)
			}
		}
		return nil
	})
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
// errors.Is and errors.As still reach both ErrCredentialStore and cause.
func credentialStoreError(detail string, cause error) error {
	return twitch.NewSafeError(detail+": "+ErrCredentialStore.Error(), errors.Join(ErrCredentialStore, cause))
}

// Credentials returns a private snapshot for a transport adapter. Never print it.
func (m *Manager) Credentials() twitch.TokenCredentials {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Credentials
}

// Scopes returns a copy of currently validated grants for optional reader capabilities.
func (m *Manager) Scopes() []auth.Scope {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]auth.Scope(nil), m.scopes...)
}
