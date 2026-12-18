package auth

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/secret"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTwitchOAuthLoginFlowBeginBuildsAuthorizationURL(t *testing.T) {
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: "https://id.example/oauth2/authorize",
		Now:               func() time.Time { return now },
		StateGenerator:    func() (secret.Secret, error) { return secret.NewSecret("state-secret"), nil },
	})

	challenge, err := flow.BeginLogin(t.Context(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1:3000/callback",
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}

	authorizationURL, err := url.Parse(challenge.AuthorizationURL.Reveal())
	if err != nil {
		t.Fatalf("authorization URL parse error = %v", err)
	}
	query := authorizationURL.Query()
	if authorizationURL.Scheme != "https" || authorizationURL.Host != "id.example" || authorizationURL.Path != "/oauth2/authorize" {
		t.Fatalf("authorization URL = %q, want configured endpoint", challenge.AuthorizationURL.Reveal())
	}
	if got := query.Get("response_type"); got != "code" {
		t.Fatalf("response_type = %q, want code", got)
	}
	if got := query.Get("client_id"); got != "client-id" {
		t.Fatalf("client_id = %q, want client-id", got)
	}
	if got := query.Get("redirect_uri"); got != "http://127.0.0.1:3000/callback" {
		t.Fatalf("redirect_uri = %q, want callback URI", got)
	}
	if got := query.Get("scope"); got != "chat:read chat:edit" {
		t.Fatalf("scope = %q, want default chat scopes", got)
	}
	if got := query.Get("state"); got != "state-secret" {
		t.Fatalf("state = %q, want generated state", got)
	}
	if !reflect.DeepEqual(challenge.Scopes, RequiredChatScopes()) {
		t.Fatalf("challenge scopes = %#v, want default chat scopes", challenge.Scopes)
	}
	if !challenge.ExpiresAt.Equal(now.Add(defaultOAuthStateTTL)) {
		t.Fatalf("expires at = %s, want default state TTL", challenge.ExpiresAt)
	}

	formatted := fmt.Sprintf("%+v %#v", challenge, challenge)
	assertTextDoesNotLeak(t, formatted, "state-secret", challenge.AuthorizationURL.Reveal())
}

func TestTwitchOAuthLoginFlowCallbackSuccessExchangesValidatesAndCapturesRefreshToken(t *testing.T) {
	now := time.Date(2026, 7, 3, 13, 0, 0, 0, time.UTC)
	var tokenRequests, validateRequests atomic.Int32
	server := newOAuthSuccessServer(t, &tokenRequests, &validateRequests)
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, now)
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	callbackRequest := httptest.NewRequest(http.MethodGet, "/callback?code=callback-code&state=state-secret", nil)
	result, err := flow.CompleteLogin(t.Context(), LoginCallbackFromQuery(callbackRequest.URL.Query(), challenge.State))
	if err != nil {
		t.Fatalf("CompleteLogin error = %v", err)
	}
	assertOAuthSuccessResult(t, result, now)

	_, err = flow.CompleteLogin(t.Context(), LoginCallbackFromQuery(callbackRequest.URL.Query(), challenge.State))
	if err == nil {
		t.Fatal("second CompleteLogin error = nil, want consumed state failure")
	}
	if !strings.Contains(err.Error(), "unknown or expired") {
		t.Fatalf("second CompleteLogin error = %q, want consumed state guidance", err.Error())
	}
	if got := tokenRequests.Load(); got != 1 {
		t.Fatalf("token requests = %d, want no second exchange", got)
	}
	if got := validateRequests.Load(); got != 1 {
		t.Fatalf("validate requests = %d, want no second validation", got)
	}
}

func TestTwitchOAuthLoginFlowRejectsInvalidStateBeforeHTTP(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("unexpected HTTP request for invalid state: %s", r.URL.Path)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	_, err := flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("wrong-state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want invalid state error")
	}
	if !strings.Contains(err.Error(), "invalid OAuth state") {
		t.Fatalf("error = %q, want invalid state guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "state-secret", "wrong-state-secret", "callback-code")
	if got := requests.Load(); got != 0 {
		t.Fatalf("HTTP requests = %d, want none", got)
	}
}

func TestTwitchOAuthLoginFlowRejectsDuplicatePendingState(t *testing.T) {
	now := time.Date(2026, 7, 3, 13, 30, 0, 0, time.UTC)
	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: "https://id.example/oauth2/authorize",
		Now:               func() time.Time { return now },
		StateTTL:          time.Minute,
	})
	request := LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	}

	if _, err := flow.BeginLogin(t.Context(), request); err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}
	_, err := flow.BeginLogin(t.Context(), request)
	if err == nil {
		t.Fatal("second BeginLogin error = nil, want duplicate state rejection")
	}
	if !strings.Contains(err.Error(), "state is already pending") {
		t.Fatalf("second BeginLogin error = %q, want duplicate state guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "state-secret", "client-secret")

	now = now.Add(2 * time.Minute)
	if _, err := flow.BeginLogin(t.Context(), request); err != nil {
		t.Fatalf("BeginLogin after expiry error = %v, want expired pending state replaced", err)
	}
}

func TestTwitchOAuthLoginFlowHandlesDeniedAuthorization(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("unexpected HTTP request for denied authorization: %s", r.URL.Path)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	_, err := flow.CompleteLogin(t.Context(), LoginCallback{
		State:            secret.NewSecret("state-secret"),
		ExpectedState:    challenge.State,
		Error:            "access_denied",
		ErrorDescription: "user denied access for state-secret",
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want denied authorization")
	}
	if !strings.Contains(err.Error(), "authorization denied") || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("error = %q, want denied authorization guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "state-secret")
	if got := requests.Load(); got != 0 {
		t.Fatalf("HTTP requests = %d, want none", got)
	}
}

func TestTwitchOAuthLoginFlowRedactsTwitchTokenErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"code=callback-code client_secret=client-secret state=state-secret refresh_token=refresh-secret"}`)
	}))
	defer server.Close()

	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: server.URL + "/authorize",
		TokenEndpoint:     server.URL,
		ValidateEndpoint:  server.URL + "/validate",
	})
	challenge, err := flow.BeginLogin(t.Context(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}

	_, err = flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want token endpoint error")
	}
	if !strings.Contains(err.Error(), "exchange Twitch OAuth code") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("error = %q, want token exchange guidance", err.Error())
	}
	if !strings.Contains(err.Error(), secret.RedactedSecret) {
		t.Fatalf("error = %q, want redaction marker", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "callback-code", "client-secret", "state-secret", "refresh-secret")
}

func TestTwitchOAuthLoginFlowRedactsValidationErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"status":401,"message":"Bearer access-token refresh_token=refresh-token client_secret=client-secret state=state-secret"}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	_, err := flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want validation endpoint error")
	}
	if !strings.Contains(err.Error(), "validate Twitch OAuth token") || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("error = %q, want validation guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "access-token", "refresh-token", "client-secret", "state-secret")
}

func TestTwitchOAuthLoginFlowRedactsBodyReadCancellation(t *testing.T) {
	tests := []struct {
		name      string
		transport oauthRoundTripFunc
		wantErr   string
		secrets   []string
	}{
		{
			name: "token endpoint error body",
			transport: func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: errReadCloser{err: context.Canceled}, Request: req}, nil
			},
			wantErr: "read Twitch OAuth token response",
			secrets: []string{"callback-code", "client-secret", "state-secret"},
		},
		{
			name: "validation endpoint error body",
			transport: func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/token") {
					body := `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
				}
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: errReadCloser{err: context.Canceled}, Request: req}, nil
			},
			wantErr: "read Twitch OAuth validation response",
			secrets: []string{"access-token", "refresh-token", "callback-code", "client-secret", "state-secret"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
				AuthorizeEndpoint: "https://id.example/oauth2/authorize",
				TokenEndpoint:     "https://id.example/oauth2/token",
				ValidateEndpoint:  "https://id.example/oauth2/validate",
				HTTPClient:        &http.Client{Transport: tt.transport},
			})
			challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

			_, err := flow.CompleteLogin(t.Context(), LoginCallback{
				Code:          secret.NewSecret("callback-code"),
				State:         secret.NewSecret("state-secret"),
				ExpectedState: challenge.State,
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("CompleteLogin error = %v, want context canceled", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want %q", err.Error(), tt.wantErr)
			}
			assertTextDoesNotLeak(t, fmt.Sprintf("%+v %#v", err, err), tt.secrets...)
		})
	}
}

func TestTwitchOAuthLoginFlowAllowsTokenResponseWithoutScopes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"token_type":"bearer"}`)
		case "/validate":
			fmt.Fprint(w, `{"client_id":"client-id","login":"viewer","scopes":["chat:read","chat:edit"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	result, err := flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err != nil {
		t.Fatalf("CompleteLogin error = %v, want validated scope fallback", err)
	}
	if !reflect.DeepEqual(result.Scopes, []Scope{ScopeChatRead, ScopeChatEdit}) {
		t.Fatalf("result scopes = %#v, want validated scopes", result.Scopes)
	}
}

func TestTwitchOAuthLoginFlowRejectsValidationMissingScopes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			fmt.Fprint(w, `{"client_id":"client-id","login":"viewer","scopes":["chat:read"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	_, err := flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want validation missing scope error")
	}
	if !strings.Contains(err.Error(), "chat:edit") || !strings.Contains(err.Error(), "approve") {
		t.Fatalf("error = %q, want missing scope guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "access-token", "refresh-token", "callback-code", "client-secret", "state-secret")
}

func TestTwitchOAuthLoginFlowRejectsValidationClientMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			fmt.Fprint(w, `{"client_id":"other-client","login":"viewer","scopes":["chat:read","chat:edit"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, time.Time{})
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	_, err := flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want validation client mismatch")
	}
	if !strings.Contains(err.Error(), "different Twitch client") {
		t.Fatalf("error = %q, want client mismatch guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "access-token", "refresh-token", "callback-code", "client-secret", "state-secret")
}

func TestTwitchOAuthLoginFlowHonorsTimeoutAndCancellation(t *testing.T) {
	t.Run("request timeout", func(t *testing.T) {
		flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
			AuthorizeEndpoint: "https://id.example/oauth2/authorize",
			TokenEndpoint:     "https://id.example/oauth2/token",
			ValidateEndpoint:  "https://id.example/oauth2/validate",
			HTTPClient: &http.Client{Transport: oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				<-req.Context().Done()
				return nil, req.Context().Err()
			})},
			RequestTimeout: time.Nanosecond,
		})
		challenge, err := flow.BeginLogin(t.Context(), LoginRequest{
			ClientID:     "client-id",
			ClientSecret: secret.NewSecret("client-secret"),
			RedirectURI:  "http://127.0.0.1/callback",
			State:        secret.NewSecret("state-secret"),
		})
		if err != nil {
			t.Fatalf("BeginLogin error = %v", err)
		}

		_, err = flow.CompleteLogin(t.Context(), LoginCallback{
			Code:          secret.NewSecret("callback-code"),
			State:         secret.NewSecret("state-secret"),
			ExpectedState: challenge.State,
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("CompleteLogin error = %v, want context deadline", err)
		}
		if !strings.Contains(err.Error(), "exchange Twitch OAuth code") {
			t.Fatalf("error = %q, want exchange action", err.Error())
		}
		assertTextDoesNotLeak(t, err.Error(), "callback-code", "client-secret", "state-secret")
	})

	t.Run("caller cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{})
		if _, err := flow.BeginLogin(ctx, LoginRequest{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("BeginLogin error = %v, want context canceled", err)
		}
		if _, err := flow.CompleteLogin(ctx, LoginCallback{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("CompleteLogin error = %v, want context canceled", err)
		}
	})
}

func TestTwitchOAuthLoginFlowRejectsExpiredState(t *testing.T) {
	now := time.Date(2026, 7, 3, 14, 0, 0, 0, time.UTC)
	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		Now:      func() time.Time { return now },
		StateTTL: time.Minute,
	})
	challenge, err := flow.BeginLogin(t.Context(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}

	now = now.Add(2 * time.Minute)
	_, err = flow.CompleteLogin(t.Context(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want expired state")
	}
	if !strings.Contains(err.Error(), "state expired") {
		t.Fatalf("error = %q, want expired state guidance", err.Error())
	}
	assertTextDoesNotLeak(t, err.Error(), "state-secret", "callback-code")
}

func checkFormValue(t *testing.T, values url.Values, key, want string) bool {
	t.Helper()
	if got := values.Get(key); got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
		return false
	}
	return true
}

func defaultTestOAuthLoginRequest() LoginRequest {
	return LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		Scopes:       []Scope{ScopeChatRead, ScopeChatEdit},
		State:        secret.NewSecret("state-secret"),
	}
}

func newTestOAuthFlow(baseURL string, now time.Time) *TwitchOAuthLoginFlow {
	cfg := TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: baseURL + "/authorize",
		TokenEndpoint:     baseURL + "/token",
		ValidateEndpoint:  baseURL + "/validate",
	}
	if !now.IsZero() {
		cfg.Now = func() time.Time { return now }
	}
	return NewTwitchOAuthLoginFlow(cfg)
}

func mustBeginOAuthLogin(t *testing.T, flow *TwitchOAuthLoginFlow, req LoginRequest) LoginChallenge {
	t.Helper()
	challenge, err := flow.BeginLogin(t.Context(), req)
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}
	return challenge
}

func newOAuthSuccessServer(t *testing.T, tokenRequests, validateRequests *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenRequests.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("token method = %s, want POST", r.Method)
				http.Error(w, "bad method", http.StatusBadRequest)
				return
			}
			if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
				t.Errorf("token content type = %q, want form", got)
				http.Error(w, "bad content type", http.StatusBadRequest)
				return
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm error = %v", err)
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if !checkFormValue(t, r.Form, "grant_type", "authorization_code") ||
				!checkFormValue(t, r.Form, "client_id", "client-id") ||
				!checkFormValue(t, r.Form, "client_secret", "client-secret") ||
				!checkFormValue(t, r.Form, "code", "callback-code") ||
				!checkFormValue(t, r.Form, "redirect_uri", "http://127.0.0.1/callback") {
				http.Error(w, "bad form values", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			validateRequests.Add(1)
			if r.Method != http.MethodGet {
				t.Errorf("validate method = %s, want GET", r.Method)
				http.Error(w, "bad method", http.StatusBadRequest)
				return
			}
			if got := r.Header.Get("Authorization"); got != "OAuth access-token" {
				t.Errorf("authorization header = %q, want OAuth access-token", got)
				http.Error(w, "bad authorization", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"client_id":"client-id","login":"viewer","scopes":["chat:read","chat:edit"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
}

func assertOAuthSuccessResult(t *testing.T, result LoginResult, now time.Time) {
	t.Helper()
	if result.Identity != (Identity{UserID: "42", Login: "viewer"}) {
		t.Fatalf("identity = %#v, want validated user", result.Identity)
	}
	if result.Tokens.AccessToken.Reveal() != "access-token" {
		t.Fatalf("access token was not captured")
	}
	if result.Tokens.RefreshToken.Reveal() != "refresh-token" {
		t.Fatalf("refresh token = %q, want captured refresh token", result.Tokens.RefreshToken.Reveal())
	}
	if !result.Tokens.RefreshAvailable() {
		t.Fatal("RefreshAvailable = false, want true")
	}
	if result.Tokens.TokenType != "bearer" {
		t.Fatalf("token type = %q, want bearer", result.Tokens.TokenType)
	}
	if !result.Tokens.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("expires at = %s, want token response expiry", result.Tokens.ExpiresAt)
	}
	if !reflect.DeepEqual(result.Scopes, []Scope{ScopeChatRead, ScopeChatEdit}) {
		t.Fatalf("result scopes = %#v, want validated scopes", result.Scopes)
	}
	assertTextDoesNotLeak(t, fmt.Sprintf("%+v %#v", result, result), "access-token", "refresh-token")
}

func assertTextDoesNotLeak(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.TrimSpace(secret) == "" {
			continue
		}
		if strings.Contains(text, secret) {
			t.Fatalf("text leaked %q: %s", secret, text)
		}
	}
}

type oauthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f oauthRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type errReadCloser struct {
	err error
}

func (r errReadCloser) Read([]byte) (int, error) {
	return 0, r.err
}

func (r errReadCloser) Close() error {
	return nil
}

func TestTwitchOAuthLoginFlowTrimsCallerSuppliedState(t *testing.T) {
	now := time.Date(2026, 7, 3, 14, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			fmt.Fprint(w, `{"client_id":"client-id","login":"viewer","scopes":["chat:read","chat:edit"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, now)
	req := defaultTestOAuthLoginRequest()
	req.State = secret.NewSecret("  state-secret  ")
	challenge := mustBeginOAuthLogin(t, flow, req)
	if got := challenge.State.Reveal(); got != "state-secret" {
		t.Fatalf("challenge state = %q, want trimmed state", got)
	}
	if got := mustParseQuery(t, challenge.AuthorizationURL).Get("state"); got != "state-secret" {
		t.Fatalf("authorization URL state = %q, want trimmed state", got)
	}

	callbackRequest := httptest.NewRequest(http.MethodGet, "/callback?code=callback-code&state=state-secret", nil)
	if _, err := flow.CompleteLogin(t.Context(), LoginCallbackFromQuery(callbackRequest.URL.Query(), challenge.State)); err != nil {
		t.Fatalf("CompleteLogin error = %v, want trimmed state to match pending attempt", err)
	}
}

func TestTwitchOAuthLoginFlowTrimsCallbackCodeBeforeExchange(t *testing.T) {
	now := time.Date(2026, 7, 3, 15, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm error = %v", err)
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if !checkFormValue(t, r.Form, "code", "callback-code") {
				http.Error(w, "bad code", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
		case "/validate":
			fmt.Fprint(w, `{"client_id":"client-id","login":"viewer","scopes":["chat:read","chat:edit"],"user_id":"42","expires_in":3590}`)
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
		}
	}))
	defer server.Close()

	flow := newTestOAuthFlow(server.URL, now)
	challenge := mustBeginOAuthLogin(t, flow, defaultTestOAuthLoginRequest())

	callbackRequest := httptest.NewRequest(http.MethodGet, "/callback?code=%20callback-code%20&state=state-secret", nil)
	if _, err := flow.CompleteLogin(t.Context(), LoginCallbackFromQuery(callbackRequest.URL.Query(), challenge.State)); err != nil {
		t.Fatalf("CompleteLogin error = %v", err)
	}
}

func mustParseQuery(t *testing.T, rawURL secret.Secret) url.Values {
	t.Helper()
	parsed, err := url.Parse(rawURL.Reveal())
	if err != nil {
		t.Fatalf("URL parse error = %v", err)
	}
	return parsed.Query()
}
