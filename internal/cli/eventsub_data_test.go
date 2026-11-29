package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch/eventsub"
	"github.com/worxbend/twi/internal/twitch/helix"
)

func TestEventSubPartialIdentityResolution(t *testing.T) {
	t.Parallel()
	selected := []string{"alpha", "missing", "beta"}
	users := []broadcast.UserIdentity{{Login: "BETA", UserID: "2"}, {Login: "alpha", UserID: "1"}}
	if _, _, err := resolveEventSubChannels(selected, users, false); err == nil {
		t.Fatal("strict resolution accepted missing channel")
	}
	resolved, excluded, err := resolveEventSubChannels(selected, users, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != 2 || resolved[0].Login != "alpha" || resolved[0].ID != "1" || resolved[1].Login != "beta" || resolved[1].ID != "2" || len(excluded) != 1 || excluded[0] != "missing" {
		t.Fatalf("resolution=%+v exclusions=%v", resolved, excluded)
	}
	if _, _, err := resolveEventSubChannels([]string{"missing"}, users, true); err == nil {
		t.Fatal("partial selection without healthy channels succeeded")
	}
}

// TestEventSubSubscriberAdaptsHelix pins NET-010: the cli adapter hands the
// eventsub port Helix's cost and its typed rate-limit error unchanged.
func TestEventSubSubscriberAdaptsHelix(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	status.Store(http.StatusAccepted)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, `{"total_cost":2,"max_total_cost":10}`)
	}))
	defer server.Close()
	subscriber := eventSubSubscriber{helix.NewEventSubSubscriptionsClient(helix.ClientConfig{Endpoint: server.URL, HTTPClient: server.Client(), ClientID: "client", OAuthToken: "token"})}
	sub := eventsub.Subscription{Type: "channel.chat.message", Version: "1", Condition: map[string]string{"broadcaster_user_id": "1", "user_id": "2"}, SessionID: "session"}
	cost, err := subscriber.Create(context.Background(), sub)
	if err != nil || cost != (eventsub.Cost{Total: 2, Max: 10}) {
		t.Fatalf("Create = %+v, %v; want {2 10}, nil", cost, err)
	}
	status.Store(http.StatusTooManyRequests)
	_, err = subscriber.Create(context.Background(), sub)
	var httpErr *helix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || httpErr.RetryAfter == 0 {
		t.Fatalf("Create error = %v, want *helix.HTTPError 429 with Retry-After", err)
	}
}
