package chatservice

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// TestReadinessTimeoutNamesTheUnreadyChannels pins that a failed readiness
// deadline says which channels never became ready, sorted, so record and
// consume without --allow-partial point at the channel to fix. Ready and
// excluded channels are not named.
func TestReadinessTimeoutNamesTheUnreadyChannels(t *testing.T) {
	tests := []struct {
		name        string
		channels    []string
		partial     bool
		unavailable []string
		ready       []string
		want        string
	}{
		{
			name:     "full capture names every channel still waiting",
			channels: []string{"zeta", "alpha", "beta"},
			ready:    []string{"beta"},
			want:     "chat channel readiness timed out after 1s: alpha, zeta",
		},
		{
			name:        "partial capture with nothing ready leaves out excluded channels",
			channels:    []string{"alpha", "missing", "typoo"},
			partial:     true,
			unavailable: []string{"missing"},
			want:        "chat channel readiness timed out after 1s: alpha, typoo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &partiallyResolvedReader{fakeClient: &fakeClient{events: make(chan twitch.Event, 8)}, unavailable: tt.unavailable}
				service, err := New(Config{
					Factory:        func(context.Context) (Reader, error) { return client, nil },
					Channels:       twitchtest.MustChannels(tt.channels...),
					AllowPartial:   tt.partial,
					ConnectTimeout: time.Second,
				})
				if err != nil {
					t.Fatal(err)
				}
				events, err := service.Run(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				for _, channel := range tt.ready {
					client.events <- upRoomState(channel)
				}
				synctest.Sleep(2 * time.Second)

				var failure error
				for e := range events {
					if e.Kind == EventFailed {
						failure = e.Err
					}
				}
				if failure == nil || failure.Error() != tt.want {
					t.Fatalf("readiness failure = %v, want %q", failure, tt.want)
				}
			})
		})
	}
}
