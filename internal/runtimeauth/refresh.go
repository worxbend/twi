package runtimeauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// rotationTimeout bounds a refresh_token grant and the save of its rotation.
// They run on their own time, not the caller's: Twitch redeems the refresh
// token as soon as it answers, so a grant cut short by the caller's deadline
// can leave a rotation that is live at Twitch but never saved.
const rotationTimeout = 30 * time.Second

// sharedRefreshTimeout bounds one shared refresh: the wait for the
// account's lock, the reload, and the rotation.
const sharedRefreshTimeout = time.Minute

// RefreshOutcome describes a completed token refresh or adoption.
// Result carries the active credentials and whether the refresh token changed;
// PersistWarning is non-nil when the rotation is active in memory but
// private credential persistence failed.
type RefreshOutcome struct {
	Result         auth.RefreshResult
	PersistWarning error
}

// PersistError returns PersistWarning wrapped as a redacted credential-store
// error, or nil when persistence succeeded.
func (o RefreshOutcome) PersistError() error {
	if o.PersistWarning == nil {
		return nil
	}
	return credentialStoreError("refreshed token active but private credential persistence failed", o.PersistWarning)
}

// Refresh is only safe after an explicit authentication rejection, never an ambiguous send response.
func (m *Manager) Refresh(ctx context.Context) error {
	return m.refreshFrom(ctx, m.Credentials().OAuthToken)
}

// RefreshDetail replaces the current token like Refresh and returns the
// installed RefreshResult alongside any non-fatal persistence warning. Even
// when persistence fails, the rotated token is validated so live sessions can
// keep using it while reporting PersistWarning.
func (m *Manager) RefreshDetail(ctx context.Context) (RefreshOutcome, error) {
	return m.refreshOutcomeFrom(ctx, m.Credentials().OAuthToken, true)
}

func (m *Manager) refreshFrom(ctx context.Context, stale secret.Secret) error {
	outcome, err := m.refreshOutcomeFrom(ctx, stale, false)
	if err != nil {
		return err
	}
	return outcome.PersistError()
}

// refreshOutcomeFrom replaces the stale token and validates its replacement.
// Concurrent callers share one refresh, and a caller whose stale token was
// already replaced does not refresh again: a second grant would spend a
// refresh token Twitch has already rotated.
//
// The shared refresh runs on its own time, not on the context of the caller
// that started it, so that caller's cancellation cannot fail the others.
// Each caller stops waiting when its own context ends, and a caller whose
// context has already ended starts none.
func (m *Manager) refreshOutcomeFrom(ctx context.Context, stale secret.Secret, validateOnPersistFailure bool) (RefreshOutcome, error) {
	if err := ctx.Err(); err != nil {
		return RefreshOutcome{}, err
	}
	shared := m.refreshes.DoChan("refresh", func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedRefreshTimeout)
		defer cancel()
		return m.replace(detached, stale)
	})
	var outcome RefreshOutcome
	select {
	case result := <-shared:
		if result.Err != nil {
			return RefreshOutcome{}, result.Err
		}
		outcome = result.Val.(RefreshOutcome)
	case <-ctx.Done():
		return RefreshOutcome{}, ctx.Err()
	}
	if outcome.PersistWarning != nil && !validateOnPersistFailure {
		return outcome, nil
	}
	if err := m.validateCurrent(ctx); err != nil {
		return outcome, err
	}
	return outcome, nil
}

// replace swaps in new credentials unless stale is no longer current. It runs
// inside the account's cross-process lock, where another process's saved
// token wins over a new grant.
func (m *Manager) replace(ctx context.Context, stale secret.Secret) (RefreshOutcome, error) {
	current := m.Credentials()
	if current.OAuthToken != stale {
		return RefreshOutcome{Result: m.lastRefreshResult(current)}, nil
	}
	if !current.RefreshAvailable() {
		return RefreshOutcome{}, fmt.Errorf("OAuth refresh unavailable; run twi login for required capability: %w", twitch.ErrAuthFailed)
	}
	var outcome RefreshOutcome
	err := m.withRefreshLock(ctx, m.lockKey(current), func() error {
		adopted, adoptedResult, err := m.adoptSaved(ctx, current, current.RefreshToken)
		if err != nil {
			return err
		}
		if adopted {
			outcome = RefreshOutcome{Result: adoptedResult}
			return nil
		}
		outcome, err = m.rotate(ctx, current)
		return err
	})
	return outcome, err
}

// rotate redeems current's refresh token, installs the rotation and saves
// it over the saved token. A failed save leaves the rotation installed: it
// is the newest token, and saved still names the stale one, so the next
// refresh rotates again and saves over it instead of adopting it. A save
// that finds someone else's record adopts that record instead.
func (m *Manager) rotate(ctx context.Context, current auth.TokenCredentials) (RefreshOutcome, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rotationTimeout)
	defer cancel()
	rotation, err := m.grant(ctx, current)
	if err != nil {
		return RefreshOutcome{}, err
	}
	rotated := withRotation(current, rotation)
	m.install(rotated, rotation)
	if m.config.Persist == nil {
		return RefreshOutcome{Result: rotation}, nil
	}
	err = m.config.Persist(ctx, m.saved, rotation)
	if errors.Is(err, auth.ErrSavedCredentialsChanged) {
		if adopted, adoptedResult, adoptErr := m.adoptSaved(ctx, rotated, current.RefreshToken); adopted || adoptErr != nil {
			return RefreshOutcome{Result: adoptedResult}, adoptErr
		}
	}
	if err != nil {
		return RefreshOutcome{Result: rotation, PersistWarning: err}, nil
	}
	m.saved = ircForm(rotation.AccessToken)
	return RefreshOutcome{Result: rotation}, nil
}

// adoptSaved installs the saved credentials when another process saved a
// token since this manager last loaded or saved one, and reports whether it
// did. A saved token this manager already knows is older than current when
// current's save failed, so it is never adopted.
func (m *Manager) adoptSaved(ctx context.Context, current auth.TokenCredentials, previousRefresh secret.Secret) (bool, auth.RefreshResult, error) {
	if m.config.Reload == nil {
		return false, auth.RefreshResult{}, nil
	}
	latest, err := m.config.Reload(ctx)
	if err != nil {
		return false, auth.RefreshResult{}, credentialStoreError("cannot reload private credentials", err)
	}
	saved := ircForm(latest.OAuthToken)
	if saved == "" || saved == m.saved {
		return false, auth.RefreshResult{}, nil
	}
	m.saved = saved
	if saved == ircForm(current.OAuthToken) {
		return false, auth.RefreshResult{}, nil
	}
	adopted := auth.RefreshResult{
		AccessToken:         saved,
		RefreshToken:        latest.RefreshToken,
		RefreshedAt:         m.now(),
		RefreshTokenUpdated: latest.RefreshToken.Present() && latest.RefreshToken != previousRefresh,
	}
	m.install(latest, adopted)
	return true, adopted, nil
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
	rotation.AccessToken = ircForm(tokens.AccessToken)
	rotation.RefreshTokenUpdated = tokens.RefreshToken.Present() && tokens.RefreshToken != current.RefreshToken
	if !tokens.RefreshToken.Present() {
		rotation.RefreshToken = current.RefreshToken
	}
	rotation.RefreshedAt = m.now()
	return rotation, nil
}

// withRotation returns current holding the tokens of rotation.
func withRotation(current auth.TokenCredentials, rotation auth.RefreshResult) auth.TokenCredentials {
	current.OAuthToken = rotation.AccessToken
	current.RefreshToken = rotation.RefreshToken
	return current
}

func (m *Manager) install(creds auth.TokenCredentials, outcome auth.RefreshResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.creds = creds
	m.lastRefresh = outcome
}

func (m *Manager) lastRefreshResult(current auth.TokenCredentials) auth.RefreshResult {
	m.mu.RLock()
	last := m.lastRefresh
	m.mu.RUnlock()
	if last.AccessToken.Present() && ircForm(last.AccessToken) == ircForm(current.OAuthToken) {
		return last
	}
	return auth.RefreshResult{
		AccessToken:  ircForm(current.OAuthToken),
		RefreshToken: current.RefreshToken,
		RefreshedAt:  m.now(),
	}
}

// refreshFailure hides cause text (it can carry tokens). A 400, 401 or 403
// is an auth failure; without a client secret the message says a confidential client needs one.
func refreshFailure(err error, app auth.ClientApp) error {
	if refusal, ok := errors.AsType[*auth.TokenStatusError](err); ok {
		if !isGrantRefusal(refusal.Status) {
			return twitch.NewSafeError(fmt.Sprintf("OAuth refresh endpoint unavailable (HTTP %d)", refusal.Status), err)
		}
		hint := "run twi login"
		if !app.Secret.Present() {
			hint = "a confidential Twitch application also needs TWI_TWITCH_CLIENT_SECRET, else run twi login"
		}
		return twitch.NewSafeError(fmt.Sprintf("OAuth refresh rejected (HTTP %d); %s: %s", refusal.Status, hint, twitch.ErrAuthFailed), errors.Join(twitch.ErrAuthFailed, err))
	}
	if errors.Is(err, auth.ErrTokenResponseInvalid) || errors.Is(err, auth.ErrTokenResponseUnreadable) {
		return twitch.NewSafeError("invalid OAuth refresh response", err)
	}
	return twitch.NewSafeError("OAuth refresh request failed", err)
}

func isGrantRefusal(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden
}

// credentialStoreError hides cause's text, which can carry tokens, while
// errors.Is and errors.As still reach both auth.ErrCredentialStore and cause.
func credentialStoreError(detail string, cause error) error {
	return twitch.NewSafeError(detail+": "+auth.ErrCredentialStore.Error(), errors.Join(auth.ErrCredentialStore, cause))
}
