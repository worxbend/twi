package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/worxbend/twi/internal/secret"
)

// DefaultTwitchOAuthRevokeURL is Twitch's token revocation endpoint.
const DefaultTwitchOAuthRevokeURL = "https://id.twitch.tv/oauth2/revoke"

// ErrRevokeNeedsClientID means a credential cannot be revoked because it does
// not name the application its tokens were issued to; Twitch requires it.
var ErrRevokeNeedsClientID = errors.New("revoking a Twitch token needs its client ID")

// GrantRevocation is how RevokeGrant left a credential's grant at Twitch.
type GrantRevocation int

const (
	// GrantRevoked means Twitch confirmed it revoked a live access token.
	GrantRevoked GrantRevocation = iota + 1
	// GrantAlreadyInvalid means Twitch reported every held token invalid, or
	// the credential held none, so nothing could use the grant.
	GrantAlreadyInvalid
)

// Revoke asks Twitch to revoke one access token issued to clientID. Twitch
// takes no client secret here. access may be in its IRC form ("oauth:"
// prefix, as a refreshed token is saved); Twitch gets the bare token. A
// refusal is a *TokenStatusError.
func (e TokenEndpoint) Revoke(ctx context.Context, clientID string, access secret.Secret) error {
	form := url.Values{"client_id": {clientID}, "token": {bareAccessToken(access.Reveal())}}
	status, body, err := postForm(ctx, e.client(), e.timeout(), e.revokeURL(), form)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return newTokenStatusError(status, body)
	}
	return nil
}

// RevokeGrant ends credential's grant at Twitch. It revokes the access
// token; when Twitch says that token is invalid (an expired one is), it
// redeems the refresh token and revokes the fresh access token, because an
// expired access token says nothing about the refresh token, which a copy
// could still redeem. Credential.Client.Secret is sent with that refresh when
// present. An error means revocation was not confirmed; its text names only
// HTTP statuses and transport failures, never a token.
func (e TokenEndpoint) RevokeGrant(ctx context.Context, credential Credential) (GrantRevocation, error) {
	if strings.TrimSpace(credential.Client.ID) == "" {
		return 0, ErrRevokeNeedsClientID
	}
	redactor := secret.NewRedactor(credential.Access, credential.Refresh, credential.Client.Secret)
	if credential.Access.Present() {
		err := e.Revoke(ctx, credential.Client.ID, credential.Access)
		if err == nil {
			return GrantRevoked, nil
		}
		if !refusalSays(err, "invalid token") {
			return 0, revokeSafeError("revoke access token", err, redactor)
		}
	}
	if !credential.Refresh.Present() {
		return GrantAlreadyInvalid, nil
	}
	return e.revokeViaRefresh(ctx, credential, redactor)
}

// revokeViaRefresh redeems credential's refresh token and revokes the access
// token it mints. A refresh token Twitch calls invalid leaves nothing to end.
func (e TokenEndpoint) revokeViaRefresh(ctx context.Context, credential Credential, redactor secret.Redactor) (GrantRevocation, error) {
	tokens, err := e.Refresh(ctx, credential.Client, credential.Refresh)
	if refusalSays(err, "invalid refresh token") {
		return GrantAlreadyInvalid, nil
	}
	if err != nil {
		return 0, revokeSafeError("redeem refresh token to revoke it", err, redactor)
	}
	redactor = redactor.With(tokens.AccessToken, tokens.RefreshToken)
	if !tokens.AccessToken.Present() {
		return 0, revokeSafeError("redeem refresh token to revoke it", fmt.Errorf("%w: no access token", ErrTokenResponseInvalid), redactor)
	}
	if err := e.Revoke(ctx, credential.Client.ID, tokens.AccessToken); err != nil {
		return 0, revokeSafeError("revoke refreshed access token", err, redactor)
	}
	return GrantRevoked, nil
}

func revokeSafeError(action string, err error, redactor secret.Redactor) error {
	cause := err
	if refusal, ok := errors.AsType[*TokenStatusError](err); ok {
		cause = &TokenStatusError{
			Status: refusal.Status,
			Code:   redactor.RedactDisplay(refusal.Code),
			Detail: redactor.RedactDisplay(refusal.Detail),
		}
	}
	return redactedWrapError{
		message: redactor.RedactDisplay(action + ": " + err.Error()),
		cause:   cause,
	}
}

// refusalSays reports whether err is an HTTP 400 refusal whose detail
// contains phrase. Twitch answers 400 for an invalid token and for malformed
// requests alike, so the status alone does not prove the token is dead.
func refusalSays(err error, phrase string) bool {
	refusal, ok := errors.AsType[*TokenStatusError](err)
	return ok && refusal.Status == http.StatusBadRequest &&
		strings.Contains(strings.ToLower(refusal.Detail), phrase)
}

// bareAccessToken strips the "oauth:" prefix (any case) of an IRC-form token.
// It mirrors twitch.BareAccessToken, which auth may not import (ADR 0011).
func bareAccessToken(value string) string {
	value = strings.TrimSpace(value)
	if prefix, body, ok := strings.Cut(value, ":"); ok && strings.EqualFold(prefix, "oauth") {
		return strings.TrimSpace(body)
	}
	return value
}

func (e TokenEndpoint) revokeURL() string {
	if endpoint := strings.TrimSpace(e.RevokeURL); endpoint != "" {
		return endpoint
	}
	return DefaultTwitchOAuthRevokeURL
}
