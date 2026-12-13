package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

// recordedForm starts a token endpoint that answers body and records the
// form of the last request.
func recordedForm(t *testing.T, body string) (*httptest.Server, *url.Values) {
	t.Helper()
	form := &url.Values{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		*form = r.PostForm
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server, form
}

func TestTokenEndpointSendsEachGrantsFormFields(t *testing.T) {
	const okBody = `{"access_token":"access","refresh_token":"refresh","token_type":"bearer","expires_in":3600}`
	grants := []struct {
		name string
		call func(TokenEndpoint, ClientApp) error
		want url.Values
	}{
		{
			name: "authorization_code",
			call: func(e TokenEndpoint, app ClientApp) error {
				_, err := e.ExchangeCode(context.Background(), app, secret.NewSecret("auth-code"), "http://127.0.0.1/callback")
				return err
			},
			want: url.Values{"grant_type": {"authorization_code"}, "code": {"auth-code"}, "redirect_uri": {"http://127.0.0.1/callback"}},
		},
		{
			name: "device_code",
			call: func(e TokenEndpoint, app ClientApp) error {
				_, err := e.PollDevice(context.Background(), app, secret.NewSecret("device-code"), []Scope{ScopeChatRead, ScopeChatEdit})
				return err
			},
			want: url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {"device-code"}, "scopes": {"chat:read chat:edit"}},
		},
		{
			name: "refresh_token",
			call: func(e TokenEndpoint, app ClientApp) error {
				_, err := e.Refresh(context.Background(), app, secret.NewSecret("refresh-token"))
				return err
			},
			want: url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"refresh-token"}},
		},
	}
	for _, grant := range grants {
		for _, clientSecret := range []secret.Secret{"client-secret", "", "  "} {
			t.Run(fmt.Sprintf("%s secret=%t", grant.name, clientSecret.Present()), func(t *testing.T) {
				server, form := recordedForm(t, okBody)
				if err := grant.call(TokenEndpoint{URL: server.URL}, ClientApp{ID: "client-id", Secret: clientSecret}); err != nil {
					t.Fatalf("grant error = %v", err)
				}
				want := url.Values{"client_id": {"client-id"}}
				for key, values := range grant.want {
					want[key] = values
				}
				if clientSecret.Present() {
					want.Set("client_secret", clientSecret.Reveal())
				}
				if !reflect.DeepEqual(*form, want) {
					t.Fatalf("form = %v, want %v", *form, want)
				}
			})
		}
	}
}

func TestTokenEndpointDecodesTokenSet(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	server, _ := recordedForm(t, `{"access_token":" access ","refresh_token":"refresh","token_type":"bearer","expires_in":3600,"scope":["chat:read"]}`)
	endpoint := TokenEndpoint{URL: server.URL, Now: func() time.Time { return now }}

	got, err := endpoint.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	if err != nil {
		t.Fatalf("Refresh error = %v", err)
	}
	want := TokenSet{AccessToken: "access", RefreshToken: "refresh", TokenType: "bearer", ExpiresAt: now.Add(time.Hour), Scopes: []Scope{ScopeChatRead}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("token set = %#v, want %#v", got, want)
	}
}

func TestTokenEndpointLeavesExpiryZeroWithoutLifetime(t *testing.T) {
	server, _ := recordedForm(t, `{"access_token":"access"}`)

	got, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	if err != nil || !got.ExpiresAt.IsZero() {
		t.Fatalf("Refresh = (%v, %v), want zero expiry", got.ExpiresAt, err)
	}
}

func TestTokenEndpointRejectsOversizedBody(t *testing.T) {
	for _, size := range []int{maxOAuthResponseBodySize, maxOAuthResponseBodySize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			prefix := `{"access_token":"access","pad":"`
			body := prefix + strings.Repeat("x", size-len(prefix)-2) + `"}`
			server, _ := recordedForm(t, body)

			_, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
			if oversized := size > maxOAuthResponseBodySize; errors.Is(err, ErrTokenResponseUnreadable) != oversized {
				t.Fatalf("%d-byte body error = %v, want rejected=%t", len(body), err, oversized)
			}
		})
	}
}

func TestTokenEndpointKeepsStatusOfOversizedRefusal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, strings.Repeat("x", 2*maxOAuthResponseBodySize))
	}))
	defer server.Close()

	_, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	var status *TokenStatusError
	if !errors.As(err, &status) || status.Status != http.StatusBadRequest || len(status.Detail) != maxOAuthResponseBodySize {
		t.Fatalf("Refresh error = %v, want a 400 with the detail cut to %d bytes", err, maxOAuthResponseBodySize)
	}
}

func TestTokenEndpointDoesNotFollowRedirects(t *testing.T) {
	forwarded := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	_, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id", Secret: "client-secret"}, secret.NewSecret("refresh"))
	var status *TokenStatusError
	if !errors.As(err, &status) || status.Status != http.StatusTemporaryRedirect || forwarded {
		t.Fatalf("Refresh error = %v forwarded = %t, want the 307 itself and no forwarded form", err, forwarded)
	}
}

func TestTokenEndpointTimesOutAStalledServer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	_, err := TokenEndpoint{URL: server.URL, Timeout: 20 * time.Millisecond}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Refresh error = %v, want deadline exceeded", err)
	}
}

func TestTokenEndpointReportsRefusalsAsStatusErrors(t *testing.T) {
	for _, tt := range []struct {
		name       string
		body       string
		wantCode   string
		wantDetail string
	}{
		{name: "oauth error", body: `{"error":"invalid_grant","error_description":"Invalid refresh token"}`, wantCode: "invalid_grant", wantDetail: "Invalid refresh token"},
		{name: "twitch message", body: `{"status":400,"message":"authorization_pending"}`, wantCode: "authorization_pending", wantDetail: "authorization_pending"},
		{name: "not json", body: " upstream down ", wantDetail: "upstream down"},
		{name: "empty", body: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, tt.body)
			}))
			defer server.Close()

			_, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
			var status *TokenStatusError
			if !errors.As(err, &status) {
				t.Fatalf("Refresh error = %v, want *TokenStatusError", err)
			}
			want := TokenStatusError{Status: http.StatusBadRequest, Code: tt.wantCode, Detail: tt.wantDetail}
			if *status != want {
				t.Fatalf("status error = %#v, want %#v", *status, want)
			}
			if err.Error() != "Twitch returned HTTP 400" {
				t.Fatalf("Error() = %q, want only the status", err.Error())
			}
		})
	}
}

func TestTokenEndpointKeepsDecodeCause(t *testing.T) {
	server, _ := recordedForm(t, `{"access_token":"access",}`)

	_, err := TokenEndpoint{URL: server.URL}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	if !errors.Is(err, ErrTokenResponseInvalid) {
		t.Fatalf("Refresh error = %v, want ErrTokenResponseInvalid", err)
	}
}

func TestTokenEndpointClampsExpiresInOverflow(t *testing.T) {
	now := time.Date(2026, 7, 2, 14, 0, 0, 0, time.UTC)
	server, _ := recordedForm(t, `{"access_token":"access","expires_in":9223372036854775807}`)

	tokens, err := TokenEndpoint{URL: server.URL, Now: func() time.Time { return now }}.Refresh(context.Background(), ClientApp{ID: "client-id"}, secret.NewSecret("refresh"))
	if err != nil {
		t.Fatalf("Refresh error = %v", err)
	}
	if !tokens.ExpiresAt.After(now) {
		t.Fatalf("ExpiresAt = %v, want clamped future time after %v", tokens.ExpiresAt, now)
	}
}
