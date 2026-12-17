package runtimeauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

type validatorFunc func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error)

func (f validatorFunc) ValidateToken(ctx context.Context, credentials auth.TokenCredentials) (auth.TokenValidationResult, error) {
	return f(ctx, credentials)
}
func TestReadCapabilityDoesNotRequireSend(t *testing.T) {
	validator := validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Scopes: []auth.Scope{auth.ScopeChatRead}, Identity: auth.TokenIdentity{UserID: "42", Login: "reader"}}, nil
	})
	manager := New(Config{Required: []auth.Scope{auth.ScopeChatRead}, Validator: validator})
	if err := manager.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	manager = New(Config{Required: []auth.Scope{auth.ScopeUserWriteChat}, Validator: validator})
	err := manager.Validate(context.Background())
	var missing *ScopeMissingError
	if !errors.As(err, &missing) || !errors.Is(err, twitch.ErrAuthFailed) || !strings.Contains(err.Error(), "auth_scope_missing") {
		t.Fatalf("missing scope: %v", err)
	}
	if !slices.Equal(missing.Missing, []auth.Scope{auth.ScopeUserWriteChat}) {
		t.Fatalf("missing scopes = %v, want user:write:chat", missing.Missing)
	}
}
func TestExpiredTokenRefreshAndPersistence(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	refreshCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls++
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh" {
			t.Error("refresh fields")
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh"}`))
	}))
	defer server.Close()
	persisted := false
	credentials := auth.TokenCredentials{Username: "reader", OAuthToken: "oauth:old-access", RefreshToken: "old-refresh", ClientID: "client", ClientSecret: "secret"}
	validator := validatorFunc(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
		if c.OAuthToken == "oauth:old-access" {
			return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
		}
		return auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}, ExpiresAt: time.Now().Add(time.Hour)}, nil
	})
	manager := New(Config{Credentials: credentials, Required: []auth.Scope{auth.ScopeChatRead}, Validator: validator, Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL}), Reload: func(context.Context) (auth.TokenCredentials, error) { return credentials, nil }, Persist: func(_ context.Context, _ secret.Secret, c auth.RefreshResult) error {
		persisted = true
		if c.RefreshToken != "new-refresh" {
			t.Error("rotated refresh missing")
		}
		return nil
	}})
	if err := manager.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if manager.Token() != "oauth:new-access" || !persisted || refreshCalls != 1 {
		t.Fatalf("token %q persisted %v calls %d", manager.Token(), persisted, refreshCalls)
	}
}
func TestRefreshUsesOtherProcessToken(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	credentials := auth.TokenCredentials{Username: "reader", OAuthToken: "old", RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}
	manager := New(Config{Credentials: credentials, Required: []auth.Scope{auth.ScopeChatRead}, Validator: validatorFunc(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
		if c.OAuthToken != "new" {
			t.Error("did not use reloaded token")
		}
		return auth.TokenValidationResult{Status: auth.TokenValidationValid, Scopes: []auth.Scope{auth.ScopeChatRead}, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}}, nil
	}), Reload: func(context.Context) (auth.TokenCredentials, error) {
		latest := credentials
		latest.OAuthToken = "new"
		return latest, nil
	}})
	if err := manager.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if manager.Token() != "new" {
		t.Fatal("token not adopted")
	}
}

func TestRefreshHTTPFailuresKeepErrorClass(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, status := range []int{400, 401, 403, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			manager := New(Config{Credentials: auth.TokenCredentials{Username: "reader", OAuthToken: "old", RefreshToken: "refresh", ClientID: "client", ClientSecret: "secret"}, Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})
			err := manager.Refresh(context.Background())
			if err == nil {
				t.Fatal("missing error")
			}
			wantAuth := status == 400 || status == 401 || status == 403
			if errors.Is(err, twitch.ErrAuthFailed) != wantAuth {
				t.Fatalf("status %d error %v", status, err)
			}
		})
	}
}

// A 307 or 308 makes Go replay the form, refresh token and client secret
// included, to the new host; the refresh must stop at the redirect instead.
func TestRefreshDoesNotForwardSecretsToRedirect(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	forwarded := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		forwarded = true
		_, _ = w.Write([]byte(`{"access_token":"stolen"}`))
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})

	err := manager.Refresh(context.Background())
	if err == nil || forwarded || !strings.Contains(err.Error(), "HTTP 307") {
		t.Fatalf("Refresh error = %v forwarded = %t, want the redirect refused", err, forwarded)
	}
}

// A token answer is a few hundred bytes; anything over the 4 KiB cap every
// token endpoint call shares is refused rather than decoded.
func TestRefreshRejectsOversizedResponse(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"new-access","pad":"` + strings.Repeat("x", 8192) + `"}`))
	}))
	defer server.Close()
	manager := New(Config{Credentials: refreshCredentials(), Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})

	err := manager.Refresh(context.Background())
	if err == nil || !strings.Contains(err.Error(), "invalid OAuth refresh response") || manager.Token() != "old" {
		t.Fatalf("Refresh error = %v token = %q, want the oversized answer refused", err, manager.Token())
	}
}

// A device-flow login holds no client secret. Twitch lets a public client
// refresh without one, so an expired token is refreshed, not abandoned.
func TestPublicClientRefreshesWithoutSecret(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if _, sent := r.PostForm["client_secret"]; sent || r.PostForm.Get("client_id") != "client" {
			t.Errorf("refresh form = %v, want client_id and no client_secret", r.PostForm)
		}
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh"}`))
	}))
	defer server.Close()
	credentials := auth.TokenCredentials{Username: "reader", OAuthToken: "oauth:old-access", RefreshToken: "old-refresh", ClientID: "client"}
	validator := validatorFunc(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
		if c.OAuthToken == "oauth:old-access" {
			return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
		}
		return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
	})
	manager := New(Config{Credentials: credentials, Required: []auth.Scope{auth.ScopeChatRead}, Validator: validator, Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})})

	if err := manager.Validate(context.Background()); err != nil {
		t.Fatalf("Validate error = %v, want the public client refreshed", err)
	}
	if manager.Token() != "oauth:new-access" || manager.Credentials().RefreshToken != "new-refresh" {
		t.Fatalf("token %q refresh %q, want the rotated pair", manager.Token(), manager.Credentials().RefreshToken)
	}
}

// A confidential application refuses a refresh without its secret; the error
// names the fix instead of only saying "run twi login".
func TestSecretlessRefreshRefusalNamesClientSecret(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":400,"message":"missing client secret"}`))
	}))
	defer server.Close()
	for _, tt := range []struct {
		name     string
		secret   string
		wantHint bool
	}{
		{name: "without secret", wantHint: true},
		{name: "with secret", secret: "secret"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			credentials := refreshCredentials()
			credentials.ClientSecret = secret.NewSecret(tt.secret)
			err := New(Config{Credentials: credentials, Validator: noValidation(), Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL})}).Refresh(context.Background())
			if !errors.Is(err, twitch.ErrAuthFailed) {
				t.Fatalf("Refresh error = %v, want ErrAuthFailed", err)
			}
			if hint := strings.Contains(err.Error(), "TWI_TWITCH_CLIENT_SECRET"); hint != tt.wantHint {
				t.Fatalf("Refresh error = %q, want client secret hint=%t", err.Error(), tt.wantHint)
			}
		})
	}
}

// Persist receives the whole rotation (SEC-002 step 3): the refresh response's
// token type, scopes and expiry, when it happened, and the refresh token in
// effect, which is the old one when Twitch did not rotate it.
func TestPersistReceivesTheRefreshResponse(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"new-access","expires_in":3600,"scope":["chat:read"],"token_type":"bearer"}`))
	}))
	defer server.Close()
	var persisted auth.RefreshResult
	valid := validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
	})
	manager := New(Config{Credentials: refreshCredentials(), Validator: valid, Refresh: EndpointRefresh(auth.TokenEndpoint{URL: server.URL}),
		Persist: func(_ context.Context, _ secret.Secret, r auth.RefreshResult) error { persisted = r; return nil }})
	before := time.Now()

	if err := manager.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	if persisted.AccessToken != "oauth:new-access" || persisted.RefreshToken != "refresh" || persisted.RefreshTokenUpdated {
		t.Errorf("persisted tokens = access %t refresh kept %t updated %t; want the IRC-form access token and the kept refresh token",
			persisted.AccessToken == "oauth:new-access", persisted.RefreshToken == "refresh", persisted.RefreshTokenUpdated)
	}
	if persisted.TokenType != "bearer" || !slices.Equal(persisted.Scopes, []auth.Scope{auth.ScopeChatRead}) {
		t.Errorf("persisted token type %q scopes %v, want bearer [chat:read]", persisted.TokenType, persisted.Scopes)
	}
	if persisted.ExpiresAt.Before(before.Add(59*time.Minute)) || persisted.RefreshedAt.Before(before) {
		t.Errorf("persisted expiry %v refreshed at %v, want an hour from %v", persisted.ExpiresAt, persisted.RefreshedAt, before)
	}
}

func TestConfigNowDrivesValidateIfDueAndRefreshedAt(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	now := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	var validations int
	manager := New(Config{
		Credentials: refreshCredentials(),
		Required:    []auth.Scope{auth.ScopeChatRead},
		Now:         func() time.Time { return now },
		Validator: validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			validations++
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
		}),
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: "rotated", RefreshToken: "refresh-2"}, nil
		},
	})

	if err := manager.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Minute)
	if err := manager.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if validations != 1 {
		t.Fatalf("validations before 1h = %d, want 1", validations)
	}
	now = now.Add(time.Minute)
	if err := manager.ValidateIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if validations != 2 {
		t.Fatalf("validations at 1h = %d, want 2", validations)
	}

	outcome, err := manager.RefreshDetail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Result.RefreshedAt.Equal(now) {
		t.Fatalf("RefreshedAt = %v, want %v", outcome.Result.RefreshedAt, now)
	}
}

func TestRefreshDetailReportsRotationAndPersistWarning(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	step := 0
	persistErr := errors.New("disk full")
	var failPersist bool
	manager := New(Config{
		Credentials: refreshCredentials(),
		Required:    []auth.Scope{auth.ScopeChatRead},
		Validator: validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
			return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
		}),
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			step++
			switch step {
			case 1:
				return auth.RefreshResult{AccessToken: "t1", RefreshToken: "r1"}, nil
			case 2:
				return auth.RefreshResult{AccessToken: "t2"}, nil
			default:
				return auth.RefreshResult{AccessToken: "t3", RefreshToken: "r1"}, nil
			}
		},
		Persist: func(context.Context, secret.Secret, auth.RefreshResult) error {
			if failPersist {
				return persistErr
			}
			return nil
		},
	})

	first, err := manager.RefreshDetail(context.Background())
	if err != nil || !first.Result.RefreshTokenUpdated || first.Result.AccessToken != "oauth:t1" || first.Result.RefreshToken != "r1" || first.PersistWarning != nil {
		t.Fatalf("first RefreshDetail = %+v, %v; want rotated oauth:t1/r1", first, err)
	}
	failPersist = true
	second, err := manager.RefreshDetail(context.Background())
	if err != nil || second.Result.RefreshTokenUpdated || second.Result.AccessToken != "oauth:t2" || second.Result.RefreshToken != "r1" || !errors.Is(second.PersistWarning, persistErr) {
		t.Fatalf("second RefreshDetail = %+v, %v; want unchanged refresh token with persist warning", second, err)
	}
	failPersist = false
	third, err := manager.RefreshDetail(context.Background())
	if err != nil || third.Result.RefreshTokenUpdated || third.Result.AccessToken != "oauth:t3" || third.Result.RefreshToken != "r1" {
		t.Fatalf("third RefreshDetail = %+v, %v; want RefreshTokenUpdated=false when identical refresh token returned", third, err)
	}
}
