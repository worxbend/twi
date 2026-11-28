package irc

import (
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
)

func TestNormalizeMessageStampsUntimedEventsWithNow(t *testing.T) {
	now := time.Date(2026, 7, 2, 10, 30, 0, 0, time.UTC)
	membershipAt := func(event twitch.Event) time.Time { return event.Membership.At }
	connectionAt := func(event twitch.Event) time.Time { return event.Connection.At }
	for _, tt := range []struct {
		name    string
		raw     string
		stamped func(twitch.Event) time.Time
	}{
		{"join", ":viewer!viewer@viewer.tmi.twitch.tv JOIN #pajlada", membershipAt},
		{"part", ":viewer!viewer@viewer.tmi.twitch.tv PART #pajlada", membershipAt},
		{"reconnect", ":tmi.twitch.tv RECONNECT", connectionAt},
	} {
		t.Run(tt.name, func(t *testing.T) {
			event := normalizeMessage(gempir.ParseMessage(tt.raw), now)
			if got := tt.stamped(event); !got.Equal(now) {
				t.Fatalf("stamped at %v, want %v (event %#v)", got, now, event)
			}
		})
	}
}
