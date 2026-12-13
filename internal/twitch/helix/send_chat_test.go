package helix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestSendChatAcknowledgement(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       twitch.SendReceipt
		invalid    bool
	}{{"accepted", `{"data":[{"message_id":"42","is_sent":true,"drop_reason":null}]}`, twitch.SendReceipt{MessageID: "42", Sent: true}, false}, {"dropped", `{"data":[{"message_id":"","is_sent":false,"drop_reason":{"code":"blocked","message":"blocked"}}]}`, twitch.SendReceipt{DropCode: "blocked", DropMessage: "blocked"}, false}, {"missing", `{"data":[]}`, twitch.SendReceipt{}, true}, {"empty_id", `{"data":[{"is_sent":true}]}`, twitch.SendReceipt{}, true}} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer secret" {
					t.Error("wrong authenticated request")
				}
				var input SendChatRequest
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
				}
				if input.Message != "  preserved  " || input.ReplyToMessageID != "parent" {
					t.Errorf("request %+v", input)
				}
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			client := NewSendChatClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:secret"})
			receipt, err := client.Send(context.Background(), SendChatRequest{BroadcasterID: "123", SenderID: "456", Message: "  preserved  ", ReplyToMessageID: "parent"})
			if errors.Is(err, twitch.ErrSendOutcomeUnknown) != test.invalid || (err != nil) != test.invalid || receipt != test.want || calls != 1 {
				t.Fatalf("receipt %+v err %v calls %d", receipt, err, calls)
			}
		})
	}
}
func TestSendChatNeverRetriesServerFailure(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(503) }))
	defer server.Close()
	_, err := NewSendChatClient(ClientConfig{Endpoint: server.URL}).Send(context.Background(), SendChatRequest{Message: "hello"})
	if !errors.Is(err, twitch.ErrSendOutcomeUnknown) || calls != 1 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}

// NET-021: a failed send carries its twitch send class instead of an HTTP
// status; the producer turns the class into the receipt status and exit code.
// The error text stays the HTTP error's own, which reaches the send result.
func TestSendChatFailureClassification(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		classes    []error
	}{
		{"bad request", "", 400, []error{twitch.ErrSendRejected}},
		{"unauthorized", "", 401, []error{twitch.ErrSendRejected, twitch.ErrAuthFailed}},
		{"forbidden", "", 403, []error{twitch.ErrSendRejected, twitch.ErrSendForbidden}},
		{"rate limited", "", 429, []error{twitch.ErrSendRejected}},
		{"server error", "", 500, []error{twitch.ErrSendOutcomeUnknown}},
		{"undecodable acknowledgement", "{", 200, []error{twitch.ErrSendOutcomeUnknown}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			client := NewSendChatClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{Wait: false}})

			_, err := client.Send(context.Background(), SendChatRequest{Message: "hello"})

			for _, class := range []error{twitch.ErrSendRejected, twitch.ErrSendForbidden, twitch.ErrAuthFailed, twitch.ErrSendOutcomeUnknown} {
				if want := slices.Contains(test.classes, class); errors.Is(err, class) != want {
					t.Errorf("errors.Is(%v, %v) = %v, want %v", err, class, !want, want)
				}
			}
			var failure *HTTPError
			if test.status != 200 && (!errors.As(err, &failure) || failure.StatusCode != test.status || err.Error() != failure.Error()) {
				t.Errorf("err %v lost its HTTP error", err)
			}
		})
	}
}

func TestSendChatTransportFailureIsAnUnknownOutcome(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := server.URL
	server.Close()

	_, err := NewSendChatClient(ClientConfig{Endpoint: endpoint}).Send(context.Background(), SendChatRequest{Message: "hello"})

	if !errors.Is(err, twitch.ErrSendOutcomeUnknown) || errors.Is(err, twitch.ErrSendRejected) {
		t.Fatalf("err %v", err)
	}
}

func TestSendDropReasonRedactsCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"is_sent":false,"drop_reason":{"code":"blocked","message":"secret OAuth access-token"}}]}`))
	}))
	defer server.Close()
	receipt, err := NewSendChatClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:secret"}).Send(context.Background(), SendChatRequest{Message: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.DropCode != "blocked" || receipt.DropMessage == "" || strings.Contains(receipt.DropMessage, "secret") {
		t.Fatalf("unsafe reason %+v", receipt)
	}
}

func TestSharedChatParameterAbsentForUserAndExplicitForApp(t *testing.T) {
	t.Parallel()
	for _, value := range []*bool{nil, func() *bool { v := true; return &v }(), func() *bool { v := false; return &v }()} {
		payload, err := json.Marshal(SendChatRequest{BroadcasterID: "room", SenderID: "sender", Message: "hi", ForSourceOnly: value})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(payload, &fields); err != nil {
			t.Fatal(err)
		}
		actual, present := fields["for_source_only"]
		if value == nil && present {
			t.Fatal("user-token body includes forbidden source override")
		}
		if value != nil && (!present || actual != *value) {
			t.Fatalf("app isolation flag lost: %s", payload)
		}
	}
}

func TestSendChatRedactsBothRequestAndRotatedLiveToken(t *testing.T) {
	t.Parallel()
	currentToken := "old-inflight-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		currentToken = "new-rotated-token"
		fmt.Fprint(w, `{"data":[{"is_sent":false,"drop_reason":{"code":"code-old-inflight-token","message":"rejected old-inflight-token and new-rotated-token"}}]}`)
	}))
	defer server.Close()

	client := NewSendChatClient(ClientConfig{
		Endpoint:         server.URL,
		ClientID:         "client",
		OAuthTokenSource: func() string { return currentToken },
	})
	receipt, err := client.Send(context.Background(), SendChatRequest{BroadcasterID: "1", SenderID: "2", Message: "hi"})
	if err != nil {
		t.Fatalf("Send error = %v", err)
	}
	for _, leaked := range []string{"old-inflight-token", "new-rotated-token"} {
		if strings.Contains(receipt.DropCode+" "+receipt.DropMessage, leaked) {
			t.Fatalf("receipt leaked %q: %#v", leaked, receipt)
		}
	}
}
