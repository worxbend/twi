package eventsub

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// slowSubscriber answers each create after latency and records the most
// creates it saw in flight at once.
type slowSubscriber struct {
	latency  time.Duration
	created  atomic.Int32
	mu       sync.Mutex
	inFlight int
	peak     int
}

func (s *slowSubscriber) Create(ctx context.Context, _ Subscription) (Cost, error) {
	s.mu.Lock()
	s.inFlight++
	s.peak = max(s.peak, s.inFlight)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.inFlight--; s.mu.Unlock() }()
	select {
	case <-time.After(s.latency):
		s.created.Add(1)
		return Cost{Max: 300}, nil
	case <-ctx.Done():
		return Cost{}, ctx.Err()
	}
}

// TestSubscribeAllFitsConnectTimeoutAtMaxChannels pins NET-026: 42 channels
// need 294 creates. One at a time at 150ms each they outlast the default 30s
// ConnectTimeout; four workers finish inside it, and each channel still takes
// exactly one join permit.
func TestSubscribeAllFitsConnectTimeoutAtMaxChannels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channels := make([]Channel, twitch.MaxEventSubReadChannels)
		for i := range channels {
			channels[i] = Channel{Login: fmt.Sprintf("channel%d", i), ID: fmt.Sprint(i + 1)}
		}
		subscriber := &slowSubscriber{latency: 150 * time.Millisecond}
		client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: channels})
		if err != nil {
			t.Fatal(err)
		}
		var permits atomic.Int32
		client.acquirePermit = func(context.Context, string, sendquota.ConnectionKind, int) error {
			permits.Add(1)
			return nil
		}
		if err := client.subscribeAll(t.Context(), "session"); err != nil {
			t.Fatalf("subscribeAll = %v, want nil within ConnectTimeout", err)
		}
		want := int32(twitch.MaxEventSubReadChannels * len(readSubscriptions()))
		if subscriber.created.Load() != want || permits.Load() != twitch.MaxEventSubReadChannels {
			t.Fatalf("created %d subscriptions with %d permits, want %d with %d", subscriber.created.Load(), permits.Load(), want, twitch.MaxEventSubReadChannels)
		}
		if subscriber.peak > subscribeWorkers {
			t.Fatalf("peak concurrent creates = %d, want at most %d", subscriber.peak, subscribeWorkers)
		}
	})
}

// failingSubscriber fails the create numbered failAt and counts every call.
type failingSubscriber struct {
	calls  atomic.Int32
	failAt int32
}

func (s *failingSubscriber) Create(context.Context, Subscription) (Cost, error) {
	if s.calls.Add(1) == s.failAt {
		return Cost{}, errTransportSentinel
	}
	return Cost{Max: 300}, nil
}

// TestSubscribeAllStopsOnFirstFailure pins that a failed create is returned
// and stops further creates, whether it is the first one or a later one.
func TestSubscribeAllStopsOnFirstFailure(t *testing.T) {
	for _, failAt := range []int32{1, 20} {
		t.Run(fmt.Sprint("create ", failAt), func(t *testing.T) {
			channels := make([]Channel, 10)
			for i := range channels {
				channels[i] = Channel{Login: fmt.Sprintf("channel%d", i), ID: fmt.Sprint(i + 1)}
			}
			subscriber := &failingSubscriber{failAt: failAt}
			client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: channels})
			if err != nil {
				t.Fatal(err)
			}
			client.acquirePermit = func(context.Context, string, sendquota.ConnectionKind, int) error { return nil }
			if err := client.subscribeAll(t.Context(), "session"); err != errTransportSentinel {
				t.Fatalf("subscribeAll = %v, want the create failure", err)
			}
			if total := int32(len(channels) * len(readSubscriptions())); subscriber.calls.Load() >= total {
				t.Fatalf("made all %d creates after a failure, want fewer", total)
			}
		})
	}
}
