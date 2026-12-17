package helix

import (
	"context"
	"net/http"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// This file holds one policy: what twi is allowed to say about a failed Twitch
// call. A Helix or OAuth error body echoes back the request that produced it,
// and that request carries the credentials, so every error this package returns
// passes through here before anyone can see it.

// credentialSafeError wraps err with a message safe to display and to log.
//
// A bare cancelled or timed-out context is returned unchanged: it carries no
// remote or URL text to redact. Every other error -- including wrapped context
// errors such as *url.Error -- keeps its cause reachable through errors.Is and
// errors.As while its displayed text is sanitized and redacted.
func credentialSafeError(action string, err error, credentials auth.TokenCredentials) error {
	return credentialSafeSecretsError(action, err, credentials.OAuthToken, credentials.RefreshToken, credentials.ClientSecret)
}

func credentialSafeSecretsError(action string, err error, secrets ...secret.Secret) error {
	if err == nil {
		return nil
	}
	if err == context.Canceled || err == context.DeadlineExceeded {
		return err
	}
	return twitch.NewSafeError(action+": "+secret.NewRedactor(secrets...).RedactDisplay(err.Error()), err)
}

// requestAuthSecrets collects the current live token (raw and bare) and any
// Bearer token sent on req, so an in-flight token rotation cannot leak either
// value.
func requestAuthSecrets(liveToken string, req *http.Request) []secret.Secret {
	secrets := []secret.Secret{
		secret.NewSecret(liveToken),
		secret.NewSecret(twitch.BareAccessToken(liveToken)),
	}
	if req != nil {
		if header := strings.TrimSpace(req.Header.Get("Authorization")); header != "" {
			if prefix, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(prefix, "bearer") {
				if token = strings.TrimSpace(token); token != "" {
					secrets = append(secrets, secret.NewSecret(token))
				}
			}
		}
	}
	return secrets
}

// credentialSafeUserError is credentialSafeError for the Helix adapters, which
// hold an OAuth token and nothing else -- no refresh token, no client secret.
//
// The two used to be separate functions with byte-identical bodies. Only the
// call site differs, so the shorter one is now an adapter over the other and
// the redaction rules have a single implementation.
func credentialSafeUserError(action string, err error, oauthToken string) error {
	return credentialSafeError(action, err, auth.TokenCredentials{OAuthToken: secret.NewSecret(oauthToken)})
}

// redactCredentials makes a Helix response or error safe to show and to log.
//
// The rules live in internal/secret, which owns this policy for the whole
// program. This package used to carry its own copy of the patterns, and it had
// drifted: it never matched access_token, oauth_token, code_verifier,
// code_challenge or state, so a Helix error body echoing any of those printed
// the value.
func redactCredentials(value string, credentials auth.TokenCredentials) string {
	return secret.NewRedactor(
		credentials.OAuthToken,
		credentials.RefreshToken,
		credentials.ClientSecret,
	).RedactDisplay(value)
}
