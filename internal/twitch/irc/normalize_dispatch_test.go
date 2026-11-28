package irc

import (
	"maps"
	"slices"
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

// TestNormalizersKeepEmptyCollectionsNil pins nil-for-empty: an event built
// from an empty tag map, state map or emote-set list carries nil, not an
// empty allocation.
func TestNormalizersKeepEmptyCollectionsNil(t *testing.T) {
	userState := NormalizeUserStateMessage(gempir.UserStateMessage{Tags: map[string]string{}, EmoteSets: []string{}}).UserState
	roomState := NormalizeRoomStateMessage(gempir.RoomStateMessage{Tags: map[string]string{}, State: map[string]int{}}).RoomState
	if userState.RawTags != nil || userState.EmoteSets != nil || roomState.RawTags != nil || roomState.State != nil {
		t.Fatalf("empty collections not nil: user state %#v, room state %#v", userState, roomState)
	}
}

// TestNormalizersCopyCollections pins that events own their collections: a
// later change to the gempir message does not reach the normalized event.
func TestNormalizersCopyCollections(t *testing.T) {
	tags := map[string]string{"room-id": "1"}
	state := map[string]int{"slow": 10}
	sets := []string{"0"}
	userState := NormalizeUserStateMessage(gempir.UserStateMessage{Tags: tags, EmoteSets: sets}).UserState
	roomState := NormalizeRoomStateMessage(gempir.RoomStateMessage{Tags: tags, State: state}).RoomState

	tags["room-id"] = "2"
	state["slow"] = 0
	sets[0] = "1"

	wantTags := map[string]string{"room-id": "1"}
	if !maps.Equal(userState.RawTags, wantTags) || !maps.Equal(roomState.RawTags, wantTags) {
		t.Fatalf("raw tags alias the message: user %v, room %v", userState.RawTags, roomState.RawTags)
	}
	if !maps.Equal(roomState.State, map[string]int{"slow": 10}) {
		t.Fatalf("room state aliases the message: %v", roomState.State)
	}
	if !slices.Equal(userState.EmoteSets, []string{"0"}) {
		t.Fatalf("emote sets alias the message: %v", userState.EmoteSets)
	}
}
