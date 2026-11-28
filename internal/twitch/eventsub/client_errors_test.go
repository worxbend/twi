package eventsub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

var errTransportSentinel = errors.New("transport sentinel")

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestTransportErrorsKeepCauseWithoutSecrets pins NET-009 for EventSub: each
// failure keeps its fixed message and its cause, and never prints the token.
func TestTransportErrorsKeepCauseWithoutSecrets(t *testing.T) {
	const token = "s3cr3t-eventsub-token"
	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", token, errTransportSentinel)
	})}
	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "not json")
	}))
	defer garbage.Close()
	newClient := func(apiURL string, httpClient *http.Client) *Client {
		t.Helper()
		client, err := NewClient(Config{AccountLogin: "fixture", ClientID: "client", UserID: "user", Token: func() string { return token }, Channels: []Channel{{"alpha", "1"}}, URL: "wss://eventsub.invalid/ws", APIURL: apiURL, HTTPClient: httpClient})
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	subscribe := func(c *Client) error {
		return c.subscribe(context.Background(), "session", Channel{"alpha", "1"}, "channel.moderate")
	}
	_, _, dialErr := newClient("", failing).welcome(context.Background(), "wss://eventsub.invalid/ws")
	cases := []struct {
		name     string
		err      error
		sentinel bool
		urlErr   bool
	}{
		{"dial", dialErr, true, false},
		{"subscription request", subscribe(newClient("https://api.invalid/subscriptions", failing)), true, true},
		{"subscription endpoint", subscribe(newClient("://bad", failing)), false, true},
		{"subscription response", subscribe(newClient(garbage.URL, garbage.Client())), false, false},
	}
	for _, tc := range cases {
		if tc.err == nil {
			t.Fatalf("%s: error = nil", tc.name)
		}
		if errors.Unwrap(tc.err) == nil {
			t.Errorf("%s: error = %v, want a wrapped cause", tc.name, tc.err)
		}
		if tc.sentinel && !errors.Is(tc.err, errTransportSentinel) {
			t.Errorf("%s: error = %v, want errors.Is to reach the transport sentinel", tc.name, tc.err)
		}
		var urlErr *url.Error
		if tc.urlErr && !errors.As(tc.err, &urlErr) {
			t.Errorf("%s: error = %v, want errors.As to reach *url.Error", tc.name, tc.err)
		}
		if strings.Contains(fmt.Sprintf("%+v", tc.err), token) {
			t.Errorf("%s: error text leaked the token: %v", tc.name, tc.err)
		}
	}
}
