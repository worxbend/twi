package eventsub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

var errTransportSentinel = errors.New("transport sentinel")

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestDialErrorKeepsCauseWithoutSecrets pins NET-009 for the WebSocket dial:
// the failure keeps its fixed message and its cause, and never prints the
// token. Subscription errors are the helix adapter's and are pinned there.
func TestDialErrorKeepsCauseWithoutSecrets(t *testing.T) {
	const token = "s3cr3t-eventsub-token"
	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", token, errTransportSentinel)
	})}
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: "wss://eventsub.invalid/ws", HTTPClient: failing})
	if err != nil {
		t.Fatal(err)
	}
	_, _, dialErr := client.welcome(context.Background(), "wss://eventsub.invalid/ws")
	if dialErr == nil || !errors.Is(dialErr, errTransportSentinel) {
		t.Fatalf("dial error = %v, want errors.Is to reach the transport sentinel", dialErr)
	}
	if strings.Contains(fmt.Sprintf("%+v", dialErr), token) {
		t.Errorf("dial error text leaked the token: %v", dialErr)
	}
}

type stubSubscriber struct {
	cost Cost
	err  error
	got  []Subscription
}

func (s *stubSubscriber) Create(_ context.Context, sub Subscription) (Cost, error) {
	s.got = append(s.got, sub)
	return s.cost, s.err
}

// TestSubscribeThroughSubscriber pins NET-010: subscribe builds the request
// for the Subscriber port, returns its error unchanged, and still refuses a
// cost above Twitch's maximum.
func TestSubscribeThroughSubscriber(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cases := []struct {
		name    string
		stub    *stubSubscriber
		wantErr string
	}{
		{"created", &stubSubscriber{cost: Cost{Total: 1, Max: 10}}, ""},
		{"no maximum reported", &stubSubscriber{cost: Cost{Total: 5}}, ""},
		{"quota exhausted", &stubSubscriber{cost: Cost{Total: 11, Max: 10}}, "quota exhausted"},
		{"creator failure", &stubSubscriber{err: errTransportSentinel}, errTransportSentinel.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: tc.stub, Channels: []Channel{{"alpha", "1"}}})
			if err != nil {
				t.Fatal(err)
			}
			err = client.subscribe(context.Background(), "session", Channel{"alpha", "1"}, "channel.moderate")
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("subscribe error = %v, want %q", err, tc.wantErr)
			}
			want := Subscription{Type: "channel.moderate", Version: "2", Condition: map[string]string{"broadcaster_user_id": "1", "moderator_user_id": "user"}, SessionID: "session"}
			if len(tc.stub.got) != 1 || fmt.Sprint(tc.stub.got[0]) != fmt.Sprint(want) {
				t.Fatalf("subscriptions = %+v, want [%+v]", tc.stub.got, want)
			}
		})
	}
}
