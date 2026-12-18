package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// appSend is the Send Chat Message request the fake Helix received.
type appSend struct {
	authorization string
	body          struct {
		BroadcasterID string `json:"broadcaster_id"`
		SenderID      string `json:"sender_id"`
		Message       string `json:"message"`
		ForSourceOnly *bool  `json:"for_source_only"`
	}
}

// fakeAppTwitch answers every call an app-token delivery makes: the app
// token grant and validation, the sender and channel lookups, the grant
// check and Send Chat Message. sends receives each send.
func fakeAppTwitch(t *testing.T, sends chan<- appSend) twitchEndpoints {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"access_token":"app-token","expires_in":3600,"token_type":"bearer"}`)
	})
	mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"client_id":"client","expires_in":3600}`)
	})
	mux.HandleFunc("GET /helix", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case query.Get("login") == "bot":
			fmt.Fprint(w, `{"data":[{"id":"sender","login":"bot"}]}`)
		case query.Get("login") == "alpha":
			fmt.Fprint(w, `{"data":[{"id":"room","login":"alpha"}]}`)
		case query.Has("user_id"):
			fmt.Fprint(w, `{"data":[{"user_id":"sender","scopes":["user:write:chat","user:bot"],"has_authorized":true},{"user_id":"room","scopes":["channel:bot"],"has_authorized":true}]}`)
		default:
			t.Errorf("unexpected Helix lookup %s", r.URL)
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	})
	mux.HandleFunc("POST /helix", func(w http.ResponseWriter, r *http.Request) {
		send := appSend{authorization: r.Header.Get("Authorization")}
		if err := json.NewDecoder(r.Body).Decode(&send.body); err != nil {
			t.Errorf("send body: %v", err)
		}
		sends <- send
		fmt.Fprint(w, `{"data":[{"message_id":"m1","is_sent":true}]}`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return twitchEndpoints{oauthToken: server.URL + "/token", oauthValidate: server.URL + "/validate", helix: server.URL + "/helix"}
}

// T-109/T-132: an app-token delivery, end to end against a fake Twitch. It
// acquires and validates the app token, resolves the explicit sender and
// the channel, checks both grants and sends as the sender with the app
// token, isolated to the source chat by default.
func TestNewAppProducerDeliverySendsEndToEnd(t *testing.T) {
	t.Parallel()
	sends := make(chan appSend, 1)
	w := testState(t)
	w.endpoints = fakeAppTwitch(t, sends)
	cfg := config.Default()
	cfg.Twitch.ClientID, cfg.Twitch.ClientSecret = "client", secret.NewSecret("app-secret")
	settings := cli.DeliverySettings{Transport: automation.TransportHelix, Auth: "app", SenderLogin: "bot", Rate: "wait", ConnectTimeout: 5 * time.Second, RequestTimeout: 5 * time.Second}

	delivery, err := w.newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)
	if err != nil {
		t.Fatalf("newProducerDelivery(app) = %v", err)
	}
	t.Cleanup(func() { _ = delivery.Close() })
	receipt, outcome := delivery.Deliver(context.Background(), producer.Message{Channel: "alpha", Text: "hi"})

	if outcome != producer.OutcomeSent || receipt.MessageID != "m1" {
		t.Fatalf("Deliver = %+v, outcome %d; want sent as m1", receipt, outcome)
	}
	send := <-sends
	if send.authorization != "Bearer app-token" || send.body.BroadcasterID != "room" || send.body.SenderID != "sender" || send.body.Message != "hi" {
		t.Fatalf("send = %+v, want the app token sending hi as sender into room", send)
	}
	if send.body.ForSourceOnly == nil || !*send.body.ForSourceOnly {
		t.Fatal("app send was not isolated to the source chat")
	}
}

func TestNewAppProducerDeliveryClassifiesSenderLookupAuthFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status   int
		wantAuth bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusBadRequest, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"access_token":"app-token","expires_in":3600,"token_type":"bearer"}`)
			})
			mux.HandleFunc("GET /validate", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"client_id":"client","expires_in":3600}`)
			})
			mux.HandleFunc("GET /helix", func(w http.ResponseWriter, _ *http.Request) {
				writeHelixError(w, tc.status)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			w := testState(t)
			w.endpoints = twitchEndpoints{oauthToken: server.URL + "/token", oauthValidate: server.URL + "/validate", helix: server.URL + "/helix"}
			cfg := config.Default()
			cfg.Twitch.ClientID, cfg.Twitch.ClientSecret = "client", secret.NewSecret("app-secret")
			settings := cli.DeliverySettings{Transport: automation.TransportHelix, Auth: "app", SenderLogin: "bot", Rate: "wait", ConnectTimeout: 5 * time.Second, RequestTimeout: 5 * time.Second}

			_, err := w.newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)
			httpErr, ok := errors.AsType[*helix.HTTPError](err)
			if !ok || httpErr.StatusCode != tc.status {
				t.Fatalf("newProducerDelivery error = %v, want *helix.HTTPError with status %d", err, tc.status)
			}
			if errors.Is(err, twitch.ErrAuthFailed) != tc.wantAuth {
				t.Fatalf("errors.Is(%v, twitch.ErrAuthFailed) = %v, want %v", err, !tc.wantAuth, tc.wantAuth)
			}
		})
	}
}
