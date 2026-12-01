package runtimeauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

const causeSecret = "leaked-secret-token"

// statusCause is a token-endpoint HTTP failure whose text carries a
// credential. The status stays reachable; the text must not.
type statusCause struct {
	status *auth.TokenStatusError
	token  string
}

func (e *statusCause) Error() string {
	return fmt.Sprintf("Twitch returned HTTP %d near %s", e.status.Status, e.token)
}

func (e *statusCause) Unwrap() error { return e.status }

// tokenBearingError stands in for a store or transport failure whose text
// carries a credential, as raw transport and keyring errors can.
type tokenBearingError struct{ token string }

func (e *tokenBearingError) Error() string { return "failure near " + e.token }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func refreshCredentials() auth.TokenCredentials {
	return auth.TokenCredentials{Username: "reader", OAuthToken: "old", RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}
}

func noValidation() auth.TokenValidator {
	return validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return auth.TokenValidationResult{}, errors.New("validation must not run after a failed refresh")
	})
}

// assertRedactedText fails when any rendering of err shows the secret.
func assertRedactedText(t *testing.T, err error) {
	t.Helper()
	for _, text := range []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%s", err)} {
		if strings.Contains(text, causeSecret) {
			t.Fatalf("error text leaks the credential: %q", text)
		}
	}
}

func TestRefreshStoreFailuresKeepCauseBehindRedactedText(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cause := &tokenBearingError{token: causeSecret}
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"new-access"}`))
	}))
	defer tokenServer.Close()
	failingReload := func(context.Context) (auth.TokenCredentials, error) { return auth.TokenCredentials{}, cause }
	unchangedReload := func(context.Context) (auth.TokenCredentials, error) { return refreshCredentials(), nil }
	failingPersist := func(context.Context, secret.Secret, auth.RefreshResult) error { return cause }
	cases := map[string]Config{
		"reload":  {Reload: failingReload},
		"persist": {Reload: unchangedReload, Persist: failingPersist, Refresh: EndpointRefresh(auth.TokenEndpoint{URL: tokenServer.URL})},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			cfg.Credentials, cfg.Validator = refreshCredentials(), noValidation()
			err := New(cfg).Refresh(context.Background())
			if err == nil {
				t.Fatal("missing error")
			}
			assertRedactedText(t, err)
			if !errors.Is(err, auth.ErrCredentialStore) {
				t.Fatalf("lost ErrCredentialStore: %v", err)
			}
			var target *tokenBearingError
			if !errors.Is(err, cause) || !errors.As(err, &target) {
				t.Fatalf("cause unreachable: %v", err)
			}
		})
	}
}

func TestRefreshTransportFailureKeepsCauseBehindRedactedText(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cause := &tokenBearingError{token: causeSecret}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", causeSecret, cause)
	})}
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: "https://id.example/token", Client: client})})
	err := manager.Refresh(context.Background())
	if err == nil {
		t.Fatal("missing error")
	}
	assertRedactedText(t, err)
	var transport *url.Error
	if !errors.Is(err, cause) || !errors.As(err, &transport) {
		t.Fatalf("cause unreachable: %v", err)
	}
}

func TestRefreshCancelledRequestReportsContextCause(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, context.Canceled
	})}
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: "https://id.example/token", Client: client})})
	if err := manager.Refresh(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation unreachable: %v", err)
	}
}

func TestRefreshRequestBuildFailureKeepsCauseBehindRedactedText(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: "http://[" + causeSecret})})
	err := manager.Refresh(context.Background())
	if err == nil {
		t.Fatal("missing error")
	}
	assertRedactedText(t, err)
	var parse *url.Error
	if !errors.As(err, &parse) {
		t.Fatalf("cause unreachable: %v", err)
	}
}

func TestRefreshMalformedResponseKeepsCauseBehindRedactedText(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"` + causeSecret + `",}`))
	}))
	defer server.Close()
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})
	err := manager.Refresh(context.Background())
	if err == nil {
		t.Fatal("missing error")
	}
	assertRedactedText(t, err)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("cause unreachable: %v", err)
	}
}

func TestRefreshHTTPStatusKeepsCauseBehindRedactedText(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cases := []struct {
		name     string
		status   int
		secret   string
		wantAuth bool
		wantText string
	}{
		{
			name:     "grant refused",
			status:   http.StatusBadRequest,
			secret:   "secret",
			wantAuth: true,
			wantText: "OAuth refresh rejected (HTTP 400); run twi login: twitch authentication failed",
		},
		{
			name:     "grant refused without secret",
			status:   http.StatusUnauthorized,
			wantAuth: true,
			wantText: "OAuth refresh rejected (HTTP 401); a confidential Twitch application " +
				"also needs TWI_TWITCH_CLIENT_SECRET, else run twi login: twitch authentication failed",
		},
		{
			name:     "endpoint unavailable",
			status:   http.StatusServiceUnavailable,
			secret:   "secret",
			wantText: "OAuth refresh endpoint unavailable (HTTP 503)",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			credentials := refreshCredentials()
			credentials.ClientSecret = secret.NewSecret(tt.secret)
			cause := &statusCause{
				status: &auth.TokenStatusError{Status: tt.status, Detail: "bad " + causeSecret},
				token:  causeSecret,
			}
			refresh := func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
				return auth.RefreshResult{}, cause
			}
			cfg := Config{Credentials: credentials, Validator: noValidation(), Refresh: refresh}
			err := New(cfg).Refresh(context.Background())
			if err == nil || err.Error() != tt.wantText {
				t.Fatalf("Refresh error = %v, want %q", err, tt.wantText)
			}
			assertRedactedText(t, err)
			if errors.Is(err, twitch.ErrAuthFailed) != tt.wantAuth {
				t.Fatalf("ErrAuthFailed = %t, want %t (%v)", errors.Is(err, twitch.ErrAuthFailed), tt.wantAuth, err)
			}
			var leaked *statusCause
			var refusal *auth.TokenStatusError
			causeKept := errors.As(err, &leaked) && leaked.token == causeSecret
			causeKept = causeKept && errors.As(err, &refusal) && refusal.Status == tt.status
			causeKept = causeKept && strings.Contains(refusal.Detail, causeSecret)
			if !causeKept {
				t.Fatalf("HTTP status cause unreachable: %v", err)
			}
		})
	}
}

func TestRefreshResponseWithoutAccessTokenFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"refresh_token":"rotated"}`))
	}))
	defer server.Close()
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})
	if err := manager.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid OAuth refresh response") {
		t.Fatalf("empty access token accepted: %v", err)
	}
}
