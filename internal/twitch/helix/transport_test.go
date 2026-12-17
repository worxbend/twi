package helix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
)

func TestClampLimit(t *testing.T) {
	tests := []struct {
		name  string
		limit int
		want  int
	}{
		{name: "unset falls back", limit: 0, want: 20},
		{name: "negative falls back", limit: -5, want: 20},
		{name: "in range is kept", limit: 7, want: 7},
		{name: "maximum is kept", limit: 100, want: 100},
		{name: "above maximum is lowered", limit: 4000, want: 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampLimit(tt.limit, 20, 100); got != tt.want {
				t.Fatalf("clampLimit(%d, 20, 100) = %d, want %d", tt.limit, got, tt.want)
			}
		})
	}
}

func TestQueryURLSetsParameters(t *testing.T) {
	got, err := queryURL("https://api.twitch.tv/helix/clips", url.Values{
		"broadcaster_id": {"12345"},
		"first":          {"20"},
	})
	if err != nil {
		t.Fatalf("queryURL returned error: %v", err)
	}
	const want = "https://api.twitch.tv/helix/clips?broadcaster_id=12345&first=20"
	if got != want {
		t.Fatalf("queryURL = %q, want %q", got, want)
	}
}

// A test server's endpoint can already carry a query string, so the values the
// adapter sets have to replace same-named parameters rather than pile up
// beside them.
func TestQueryURLReplacesExistingParameter(t *testing.T) {
	got, err := queryURL("https://example.test/helix?first=1&trace=on", url.Values{
		"first": {"50"},
	})
	if err != nil {
		t.Fatalf("queryURL returned error: %v", err)
	}
	const want = "https://example.test/helix?first=50&trace=on"
	if got != want {
		t.Fatalf("queryURL = %q, want %q", got, want)
	}
}

func TestQueryURLRejectsMalformedEndpoint(t *testing.T) {
	if _, err := queryURL("://nonsense", url.Values{"first": {"1"}}); err == nil {
		t.Fatal("queryURL accepted a malformed endpoint, want an error")
	}
}

func TestTransportDoesNotFollowRedirectsOrMutateClient(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			forwarded := false
			target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded = true }))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL, status)
			}))
			defer server.Close()

			callerClient := &http.Client{}
			client := NewUsersClient(ClientConfig{
				Endpoint:   server.URL,
				HTTPClient: callerClient,
				ClientID:   "client-id",
				OAuthToken: "oauth:access-token",
			})
			_, err := client.GetUsers(context.Background(), broadcast.UserLookupRequest{UserLogins: []string{"alpha"}})
			var failure *HTTPError
			if !errors.As(err, &failure) || failure.StatusCode != status || forwarded {
				t.Fatalf("err = %v forwarded = %t, want HTTP %d without redirect", err, forwarded, status)
			}
			if callerClient.CheckRedirect != nil {
				t.Fatal("caller HTTPClient.CheckRedirect was mutated")
			}
		})
	}
}

type failingCloseBody struct {
	io.Reader
	closeErr error
}

func (b failingCloseBody) Close() error { return b.closeErr }

func TestGetJSONOncePreservesHTTPErrorWhenBodyCloseFails(t *testing.T) {
	tr := newTransport(ClientConfig{
		OAuthToken: "oauth:access-token",
		HTTPClient: &http.Client{Transport: oauthValidatorRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     make(http.Header),
				Body:       failingCloseBody{Reader: strings.NewReader(`{"message":"missing scope"}`), closeErr: errors.New("close failed")},
				Request:    req,
			}, nil
		})},
	})
	labels := errorLabels{
		action:            "lookup Twitch channel",
		subject:           "channel lookup",
		endpoint:          "Get Channels",
		channelAPIReasons: map[int]broadcast.ChannelAPIReason{http.StatusUnauthorized: broadcast.ChannelAPIMissingScope},
	}

	_, err := getJSONOnce[struct{}](context.Background(), tr, "https://api.example/helix", labels)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v, want 401 *HTTPError", err)
	}
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestZeroValueTransportDoesNotPanic(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limited"}`))
	}))
	defer server.Close()

	var zero transport
	labels := errorLabels{action: "lookup Twitch users", subject: "user lookup", endpoint: "Get Users"}
	_, err := getJSON[struct{}](context.Background(), zero, server.URL, labels)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("zero transport getJSON = %v, want 429 *HTTPError without panic", err)
	}
}
