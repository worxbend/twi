package helix

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

func TestHTTPErrorPreservesQuotaAndRedactsOldRotatedToken(t *testing.T) {
	now := time.Unix(2000000000, 0)
	var token atomic.Value
	token.Store("oauth:OLD_FIXTURE_SECRET")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token.Store("oauth:NEW_FIXTURE_SECRET")
		w.Header().Set("Retry-After", "3")
		w.Header().Set("Ratelimit-Reset", fmt.Sprint(now.Add(5*time.Second).Unix()))
		w.Header().Set("Ratelimit-Remaining", "0")
		w.Header().Set("Ratelimit-Limit", "800")
		w.WriteHeader(403)
		fmt.Fprint(w, `{"message":"OLD_FIXTURE_SECRET NEW_FIXTURE_SECRET"}`)
	}))
	defer server.Close()
	client := NewUsersClient(ClientConfig{Endpoint: server.URL, OAuthTokenSource: func() string { return token.Load().(string) }, RetryPolicy: &RetryPolicy{Now: func() time.Time { return now }}})
	_, err := client.GetUsers(context.Background(), broadcast.UserLookupRequest{UserLogins: []string{"alpha"}})
	var failure *HTTPError
	if !errors.As(err, &failure) || failure.StatusCode != 403 || failure.RetryAfter != 3*time.Second || failure.RateLimitRemaining != 0 || failure.RateLimitLimit != 800 || !failure.RateLimitReset.Equal(now.Add(5*time.Second)) {
		t.Fatalf("typed HTTP error lost facts: %v", err)
	}
	if strings.Contains(err.Error(), "FIXTURE_SECRET") {
		t.Fatalf("error exposes credentials: %v", err)
	}
}

func TestHTTPErrorSanitizesBeforeRedactingControlSplitTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "bad SPLIT_\x1bTOKEN_VALUE and access_\x1btoken=leaked-val")
	}))
	defer server.Close()
	client := NewUsersClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:SPLIT_TOKEN_VALUE"})
	_, err := client.GetUsers(context.Background(), broadcast.UserLookupRequest{UserLogins: []string{"alpha"}})
	var failure *HTTPError
	if !errors.As(err, &failure) || failure.StatusCode != http.StatusForbidden {
		t.Fatalf("err = %v, want 403 *HTTPError", err)
	}
	for _, leaked := range []string{"SPLIT_TOKEN_VALUE", "leaked-val", "\x1b"} {
		if strings.Contains(err.Error(), leaked) {
			t.Fatalf("error leaked %q: %q", leaked, err.Error())
		}
	}
}

func TestHTTPErrorRedactsCaseInsensitivePaddedBearerAndRotatedOAuthToken(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://api.example/helix/users", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "  bEaReR   OLD_PADDED_SECRET  ")
	resp := &http.Response{
		StatusCode: http.StatusUnauthorized,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("echo OLD_PADDED_SECRET NEW_ROTATED_SECRET")),
		Request:    req,
	}
	tr := newTransport(ClientConfig{OAuthToken: "oauth:NEW_ROTATED_SECRET"})
	got := tr.httpError(resp, errorLabels{action: "lookup Twitch users", endpoint: "Get Users"})
	for _, leaked := range []string{"OLD_PADDED_SECRET", "NEW_ROTATED_SECRET"} {
		if strings.Contains(got.Error(), leaked) {
			t.Fatalf("httpError leaked %q: %q", leaked, got.Error())
		}
	}
}
func TestExplicit429WaitsForHeadersAndRetriesAcceptedSend(t *testing.T) {
	now := time.Unix(2000000000, 0)
	calls := 0
	waits := []time.Duration{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "2")
			w.Header().Set("Ratelimit-Reset", fmt.Sprint(now.Add(4*time.Second).Unix()))
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, `{"data":[{"is_sent":true,"message_id":"accepted"}]}`)
	}))
	defer server.Close()
	client := NewSendChatClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{Wait: true, MaxRetries: 2, Now: func() time.Time { return now }, WaitFunc: func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		now = now.Add(d)
		return nil
	}}})
	receipt, err := client.Send(context.Background(), SendChatRequest{Message: "hello"})
	if err != nil || !receipt.Sent || calls != 2 || len(waits) != 1 || waits[0] != 4*time.Second {
		t.Fatal(receipt, err, calls, waits)
	}
}
func Test429FailPolicyDoesNotWaitOrRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(429) }))
	defer server.Close()
	client := NewSendChatClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{Wait: false, MaxRetries: 2}})
	_, err := client.Send(context.Background(), SendChatRequest{})
	var failure *HTTPError
	if !errors.As(err, &failure) || failure.StatusCode != 429 || !errors.Is(err, twitch.ErrSendRejected) || calls != 1 {
		t.Fatal(err, calls)
	}
}
func Test429WaitCancellationCannotResend(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	client := NewSendChatClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{Wait: true, MaxRetries: 2, WaitFunc: func(context.Context, time.Duration) error { cancel(); return ctx.Err() }}})
	_, err := client.Send(ctx, SendChatRequest{})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, twitch.ErrSendRejected) || calls != 1 {
		t.Fatal(err, calls)
	}
}
func TestReadRetriesExplicit503ButWriteNeverDoes(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(503)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"1","login":"alpha"}]}`)
	}))
	defer server.Close()
	client := NewUsersClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{Wait: true, MaxRetries: 1, WaitFunc: func(context.Context, time.Duration) error { return nil }}})
	users, err := client.GetUsers(context.Background(), broadcast.UserLookupRequest{UserLogins: []string{"alpha"}})
	if err != nil || calls != 2 || len(users) != 1 {
		t.Fatal(users, err, calls)
	}
}

// rateLimitCall drives one rate-limited Helix path: a read through getJSON or
// a chat send through SendChatClient.Send.
type rateLimitCall struct {
	name string
	call func(context.Context, ClientConfig) error
}

var rateLimitCalls = []rateLimitCall{
	{"read", func(ctx context.Context, cfg ClientConfig) error {
		_, err := NewUsersClient(cfg).GetUsers(ctx, broadcast.UserLookupRequest{UserIDs: []string{"42"}})
		return err
	}},
	{"send", func(ctx context.Context, cfg ClientConfig) error {
		_, err := NewSendChatClient(cfg).Send(ctx, SendChatRequest{Message: "hello"})
		return err
	}},
}

// rateLimitedHTTPClient answers every request with HTTP 429 and a
// Ratelimit-Reset 30 seconds after the current time, counting the requests.
func rateLimitedHTTPClient(calls *int) *http.Client {
	return &http.Client{Transport: oauthValidatorRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		*calls++
		header := http.Header{}
		header.Set("Ratelimit-Reset", strconv.FormatInt(time.Now().Add(30*time.Second).Unix(), 10))
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}
}

// TestRateLimitPastDeadlineFailsFastWithHTTPError pins NET-020: a 429 whose
// reset lies beyond the caller's deadline fails at once with the HTTP cause,
// instead of sleeping until the deadline and returning a bare context error.
func TestRateLimitPastDeadlineFailsFastWithHTTPError(t *testing.T) {
	for _, test := range rateLimitCalls {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				start := time.Now()

				err := test.call(ctx, ClientConfig{HTTPClient: rateLimitedHTTPClient(&calls)})

				var failure *HTTPError
				if !errors.As(err, &failure) || failure.StatusCode != http.StatusTooManyRequests {
					t.Fatalf("error = %v, want *HTTPError with status 429", err)
				}
				if elapsed := time.Since(start); elapsed >= 200*time.Millisecond {
					t.Fatalf("returned after %v, want under 200ms", elapsed)
				}
				if calls != 1 {
					t.Fatalf("requests = %d, want 1", calls)
				}
			})
		})
	}
}

// TestRateLimitWaitFailureKeepsHTTPCause pins NET-020: when the wait before a
// retry fails, both the HTTP failure and the wait error stay reachable.
func TestRateLimitWaitFailureKeepsHTTPCause(t *testing.T) {
	for _, test := range rateLimitCalls {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			policy := &RetryPolicy{Wait: true, MaxRetries: 2, WaitFunc: func(context.Context, time.Duration) error { return context.Canceled }}

			err := test.call(context.Background(), ClientConfig{HTTPClient: rateLimitedHTTPClient(&calls), RetryPolicy: policy})

			var failure *HTTPError
			if !errors.As(err, &failure) || failure.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("error = %v, want *HTTPError with status 429", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v, want errors.Is context.Canceled", err)
			}
			if calls != 1 {
				t.Fatalf("requests = %d, want 1", calls)
			}
		})
	}
}
