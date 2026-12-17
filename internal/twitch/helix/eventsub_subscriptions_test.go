package helix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

const eventSubTestToken = "s3cr3t-eventsub-token"

func newEventSubTestClient(endpoint string, httpClient *http.Client) *EventSubSubscriptionsClient {
	return NewEventSubSubscriptionsClient(ClientConfig{Endpoint: endpoint, HTTPClient: httpClient, ClientID: "client-id", OAuthToken: "OAuth:" + eventSubTestToken})
}

func moderateSubscription() EventSubSubscription {
	return EventSubSubscription{Type: "channel.moderate", Version: "2", Condition: map[string]string{"broadcaster_user_id": "1", "moderator_user_id": "9"}, SessionID: "session"}
}

func TestEventSubSubscriptionsClientCreate(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Client-Id") != "client-id" || r.Header.Get("Authorization") != "Bearer "+eventSubTestToken {
			t.Errorf("request = %s Client-Id=%q Authorization=%q", r.Method, r.Header.Get("Client-Id"), r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"total_cost":3,"max_total_cost":10}`)
	}))
	defer server.Close()
	cost, err := newEventSubTestClient(server.URL, server.Client()).Create(context.Background(), moderateSubscription())
	if err != nil || cost != (EventSubCost{Total: 3, Max: 10}) {
		t.Fatalf("Create = %+v, %v; want {3 10}, nil", cost, err)
	}
	want := map[string]any{
		"type": "channel.moderate", "version": "2",
		"condition": map[string]any{"broadcaster_user_id": "1", "moderator_user_id": "9"},
		"transport": map[string]any{"method": "websocket", "session_id": "session"},
	}
	if !reflect.DeepEqual(gotBody, want) {
		t.Fatalf("request body = %#v, want %#v", gotBody, want)
	}
}

// TestEventSubSubscriptionsClientStatusFailures pins NET-010: a rejected
// subscription is an *HTTPError with Twitch's rate-limit details, 401 and 403
// also match ErrAuthFailed, and only 202 counts as created.
func TestEventSubSubscriptionsClientStatusFailures(t *testing.T) {
	cases := []struct {
		status   int
		auth     bool
		retryFor time.Duration
	}{
		{http.StatusUnauthorized, true, 0},
		{http.StatusForbidden, true, 0},
		{http.StatusTooManyRequests, false, 7 * time.Second},
		{http.StatusOK, false, 0},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"total_cost":0,"max_total_cost":10}`)
			}))
			defer server.Close()
			_, err := newEventSubTestClient(server.URL, server.Client()).Create(context.Background(), moderateSubscription())
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != tc.status {
				t.Fatalf("Create error = %v, want *HTTPError with status %d", err, tc.status)
			}
			if twitch.IsAuthError(err) != tc.auth {
				t.Fatalf("IsAuthError(%v) = %v, want %v", err, !tc.auth, tc.auth)
			}
			if tc.retryFor != 0 && httpErr.RetryAfter != tc.retryFor {
				t.Fatalf("RetryAfter = %v, want %v", httpErr.RetryAfter, tc.retryFor)
			}
		})
	}
}

var errEventSubTransportSentinel = errors.New("transport sentinel")

type eventSubRoundTripFunc func(*http.Request) (*http.Response, error)

func (f eventSubRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestEventSubSubscriptionsClientErrorsKeepCauseWithoutSecrets pins NET-009
// for subscriptions: each failure keeps its cause and never prints the token.
func TestEventSubSubscriptionsClientErrorsKeepCauseWithoutSecrets(t *testing.T) {
	failing := &http.Client{Transport: eventSubRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", eventSubTestToken, errEventSubTransportSentinel)
	})}
	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, "not json")
	}))
	defer garbage.Close()
	create := func(endpoint string, httpClient *http.Client) error {
		_, err := newEventSubTestClient(endpoint, httpClient).Create(context.Background(), moderateSubscription())
		return err
	}
	cases := []struct {
		name             string
		err              error
		sentinel, urlErr bool
	}{
		{"request", create("https://api.invalid/subscriptions", failing), true, true},
		{"endpoint", create("://bad", failing), false, true},
		{"response", create(garbage.URL, garbage.Client()), false, false},
	}
	for _, tc := range cases {
		if tc.err == nil || errors.Unwrap(tc.err) == nil {
			t.Fatalf("%s: error = %v, want a wrapped cause", tc.name, tc.err)
		}
		if tc.sentinel && !errors.Is(tc.err, errEventSubTransportSentinel) {
			t.Errorf("%s: error = %v, want errors.Is to reach the transport sentinel", tc.name, tc.err)
		}
		var urlErr *url.Error
		if tc.urlErr && !errors.As(tc.err, &urlErr) {
			t.Errorf("%s: error = %v, want errors.As to reach *url.Error", tc.name, tc.err)
		}
		if strings.Contains(fmt.Sprintf("%+v", tc.err), eventSubTestToken) {
			t.Errorf("%s: error text leaked the token: %v", tc.name, tc.err)
		}
	}
}

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (e errReadCloser) Close() error             { return nil }

func TestEventSubSubscriptionsClientCreateRedactsRotatedTokenOnDecodeError(t *testing.T) {
	var token atomic.Value
	token.Store("oauth:OLD_EVENTSUB_SECRET")
	httpClient := &http.Client{Transport: eventSubRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		token.Store("oauth:NEW_EVENTSUB_SECRET")
		return &http.Response{
			StatusCode: http.StatusAccepted,
			Header:     http.Header{},
			Body:       errReadCloser{err: fmt.Errorf("read failed: OLD_EVENTSUB_SECRET NEW_EVENTSUB_SECRET")},
			Request:    req,
		}, nil
	})}
	client := NewEventSubSubscriptionsClient(ClientConfig{
		Endpoint:         "https://api.example/helix/eventsub/subscriptions",
		HTTPClient:       httpClient,
		ClientID:         "client-id",
		OAuthTokenSource: func() string { return token.Load().(string) },
	})
	_, err := client.Create(context.Background(), moderateSubscription())
	if err == nil {
		t.Fatal("Create error = nil, want decode error")
	}
	for _, leaked := range []string{"OLD_EVENTSUB_SECRET", "NEW_EVENTSUB_SECRET"} {
		if strings.Contains(err.Error(), leaked) {
			t.Fatalf("Create decode error leaked %q: %q", leaked, err.Error())
		}
	}
}
