package irc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// maxAuthRefreshes bounds how many times one connect attempt will
	// refresh and retry, so a server that keeps rejecting a freshly minted
	// token cannot spin.
	maxAuthRefreshes = 3
)

// connectWithAuthRefresh connects, refreshing the access token and retrying
// when Twitch rejects it.
//
// It loops rather than refreshing once. A session can outlive several token
// expiries -- an eight-hour stream crosses at least one -- and the previous
// single shot ended in a bare return, so the second expiry disconnected chat
// with no way back except restarting twi. The attempt count is bounded so a
// server that keeps rejecting freshly minted tokens cannot spin.
func (c *Client) connectWithAuthRefresh(ctx context.Context, emit func(twitch.Event), client chatSession) error {
	for attempt := range maxAuthRefreshes {
		// Stop before connecting anything if the client has been closed.
		//
		// A refresh installs a replacement session and then loops back here
		// to connect it. A Close landing in that window disconnects the
		// replacement -- which is not connected yet, so it reports "not
		// open" and is treated as success -- and then this loop would open a
		// fresh TCP and TLS session that nothing holds a reference to and
		// nothing can ever close. Returning nil reports a clean shutdown,
		// which is what a Close is.
		select {
		case <-c.done:
			return nil
		default:
		}

		err := c.connectOnceWithAuthRefresh(ctx, emit, client)
		if !errors.Is(err, errAuthRetryable) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.logger.Log(ctx, "twitch.irc.auth_refresh.retry", slog.Int("attempt", attempt+1))
		client = c.currentClient()
	}
	// Joined to ErrAuthFailed like every other credential rejection: having
	// exhausted the refresh attempts, the credentials are the problem, and
	// the app should say so rather than report a generic connection failure.
	return fmt.Errorf("twitch IRC authentication kept failing after refreshing the access token: %w", twitch.ErrAuthFailed)
}

func (c *Client) connectOnceWithAuthRefresh(ctx context.Context, emit func(twitch.Event), client chatSession) error {
	err := client.ConnectContext(ctx)
	if !errors.Is(err, gempir.ErrLoginAuthenticationFailed) || !c.recovery.available() {
		return err
	}

	emit(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{
		Type:   twitch.ConnectionEventReconnect,
		At:     c.now(),
		Reason: "Twitch IRC authentication failed; refreshing access token",
	}})
	c.logger.Log(ctx, "twitch.irc.auth_refresh.start")

	refreshedAt := c.now().UTC()
	refreshed, refreshErr := c.recovery.refresh(ctx, refreshedAt)
	if refreshErr != nil {
		if c.isClosed() {
			return nil
		}
		c.logger.Log(ctx, "twitch.irc.auth_refresh.failed", slog.String("error", redactError(refreshErr.Error(), c.recovery.snapshot(&c.mu)...)))
		return fmt.Errorf("refresh Twitch OAuth token after IRC auth failure: %w", refreshErr)
	}
	token, err := validateWireToken(refreshed.AccessToken.Reveal())
	if err != nil {
		return fmt.Errorf("refresh Twitch OAuth token after IRC auth failure: %w", err)
	}
	c.logger.AddSecrets(secret.NewSecret(token), refreshed.AccessToken, refreshed.RefreshToken)
	c.logger.Log(ctx, "twitch.irc.auth_refresh.succeeded", slog.Bool("refresh_token_updated", refreshed.RefreshTokenUpdated))

	c.mu.Lock()
	c.token = token
	c.recovery.secrets = append(c.recovery.secrets, secret.NewSecret(token), refreshed.AccessToken, refreshed.RefreshToken)
	c.client = c.newSession(token, c.channels)
	c.mu.Unlock()

	if err := c.persistOAuthRefresh(ctx, refreshed, emit); err != nil {
		c.logger.Log(ctx, "twitch.irc.auth_refresh.persistence_failed", slog.String("error", err.Error()))
	}

	// Hand the replacement session back to the loop rather than connecting it
	// here, so a later expiry can refresh again instead of ending the session.
	return errAuthRetryable
}

func (c *Client) persistOAuthRefresh(ctx context.Context, refreshed auth.RefreshResult, emit func(twitch.Event)) error {
	if c.recovery.onRefresh == nil {
		return nil
	}
	err := c.recovery.onRefresh(ctx, refreshed)
	if err == nil {
		c.logger.Log(ctx, "twitch.irc.auth_refresh.persistence_succeeded")
		return nil
	}
	warning := c.refreshPersistenceWarning(err)
	emit(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{
		Type:   twitch.ConnectionEventReconnect,
		At:     c.now(),
		Reason: warning,
	}})
	return errors.New(warning)
}

// refreshPersistenceWarning redacts every credential this client has held:
// the configured secrets and each token pair a refresh has minted since.
func (c *Client) refreshPersistenceWarning(err error) string {
	detail := redactError(err.Error(), c.recovery.snapshot(&c.mu)...)
	return "warning: Twitch IRC refreshed OAuth credentials but could not save them (" + detail + "); using refreshed credentials in memory for this chat session only. Run `twi login` on a supported Unix platform or update env/config credentials before the next session."
}

// authRecovery is the caller's answer to a login rejection: new tokens from
// the shared account owner, a hook that persists them, and every credential
// the persistence warning must redact. secrets is guarded by Client.mu.
type authRecovery struct {
	refresh   func(context.Context, time.Time) (auth.RefreshResult, error)
	onRefresh func(context.Context, auth.RefreshResult) error
	secrets   []secret.Secret
}

// snapshot returns a copy of every credential registered on r under mu.
func (r *authRecovery) snapshot(mu *sync.RWMutex) []secret.Secret {
	mu.RLock()
	defer mu.RUnlock()
	return append([]secret.Secret(nil), r.secrets...)
}

// available reports whether a rejected login can be refreshed and retried.
// It reads only refresh, which never changes after NewClient.
func (r *authRecovery) available() bool {
	return r.refresh != nil
}
