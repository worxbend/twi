package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch/jsonbody"
)

type oauthValidatedToken struct {
	ClientID  string
	Identity  Identity
	Scopes    []Scope
	ExpiresAt time.Time
}

type oauthValidateResponse struct {
	ClientID  string   `json:"client_id"`
	Login     string   `json:"login"`
	Scopes    []string `json:"scopes"`
	UserID    string   `json:"user_id"`
	ExpiresIn int64    `json:"expires_in"`
}

func (f *TwitchOAuthLoginFlow) validateAccessToken(ctx context.Context, accessToken secret.Secret, redactor secret.Redactor) (oauthValidatedToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.validateEndpoint, nil)
	if err != nil {
		return oauthValidatedToken{}, oauthSafeError("create Twitch OAuth validation request", err, redactor)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "OAuth "+accessToken.Reveal())

	resp, err := noRedirectClient(f.httpClient).Do(req)
	if err != nil {
		return oauthValidatedToken{}, oauthSafeError("validate Twitch OAuth token", err, redactor)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, err := oauthResponseDetail(resp.Body)
		if err != nil {
			return oauthValidatedToken{}, oauthSafeError("read Twitch OAuth validation response", err, redactor)
		}
		return oauthValidatedToken{}, oauthStatusError("validate Twitch OAuth token", resp.StatusCode, detail, redactor)
	}

	var decoded oauthValidateResponse
	if err := jsonbody.Decode(resp.Body, maxOAuthResponseBodySize, &decoded); err != nil {
		return oauthValidatedToken{}, oauthSafeError("decode Twitch OAuth validation response", err, redactor)
	}
	clientID := strings.TrimSpace(textsafe.Display(decoded.ClientID))
	userID := strings.TrimSpace(textsafe.Display(decoded.UserID))
	login := strings.TrimSpace(textsafe.Display(decoded.Login))
	if userID == "" || login == "" {
		return oauthValidatedToken{}, errors.New("validate Twitch OAuth token: validation response did not include a user identity")
	}
	if clientID == "" {
		return oauthValidatedToken{}, errors.New("validate Twitch OAuth token: validation response did not include a client ID")
	}
	if decoded.ExpiresIn <= 0 {
		return oauthValidatedToken{}, errors.New("validate Twitch OAuth token: Twitch reported an expired access token; restart login")
	}
	rawScopes := make([]string, len(decoded.Scopes))
	for i, scope := range decoded.Scopes {
		rawScopes[i] = textsafe.Display(scope)
	}

	return oauthValidatedToken{
		ClientID: clientID,
		Identity: Identity{
			UserID: userID,
			Login:  login,
		},
		Scopes:    Scopes(rawScopes...),
		ExpiresAt: f.now().Add(ClampExpiresIn(decoded.ExpiresIn)),
	}, nil
}

func oauthDeniedError(callback LoginCallback, redactor secret.Redactor) error {
	code := remoteErrorDetail(callback.Error, redactor)
	if code == "" {
		code = "access_denied"
	}
	message := "complete Twitch OAuth login: Twitch authorization denied (" + code + ")"
	if detail := remoteErrorDetail(callback.ErrorDescription, redactor); detail != "" {
		message += ": " + detail
	}
	return errors.New(redactor.Redact(message))
}

func missingScopesError(source string, missing, required []Scope) error {
	return errors.New(source + " is missing required OAuth scope(s): " + strings.Join(ScopeValues(missing), ", ") + "; restart login and approve: " + strings.Join(ScopeValues(required), ", "))
}

func oauthStatusError(action string, statusCode int, detail string, redactor secret.Redactor) error {
	message := action + ": Twitch returned HTTP " + strconv.Itoa(statusCode)
	if safeDetail := remoteErrorDetail(detail, redactor); safeDetail != "" {
		message += ": " + safeDetail
	}
	return errors.New(redactor.Redact(message))
}

func oauthSafeError(action string, err error, redactor secret.Redactor) error {
	if err == nil {
		return nil
	}
	var cause error
	switch {
	case errors.Is(err, context.Canceled):
		cause = context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		cause = context.DeadlineExceeded
	}
	return redactedWrapError{
		message: redactor.RedactDisplay(action + ": " + err.Error()),
		cause:   cause,
	}
}

func oauthResponseDetail(body io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxOAuthResponseBodySize))
	if err != nil {
		return "", err
	}
	return oauthErrorDetail(data), nil
}
