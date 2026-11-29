package irc

import (
	"slices"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
)

// TestDispatchEmitsOnlyMessagesTwiModels pins NET-007's move of the drop
// decision from the session's type switch to Client.dispatch: the session now
// forwards every message, and WHISPER, NAMES and GLOBALUSERSTATE must still
// never reach the event stream, while the rest are normalized.
func TestDispatchEmitsOnlyMessagesTwiModels(t *testing.T) {
	now := time.Date(2026, 7, 2, 10, 30, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		raw  string
		want []twitch.EventKind
	}{
		{"whisper", "@user-id=2 :person!person@person.tmi.twitch.tv WHISPER viewer :hi", nil},
		{"names", ":viewer.tmi.twitch.tv 353 viewer = #alpha :person", nil},
		{"global user state", "@user-id=1 :tmi.twitch.tv GLOBALUSERSTATE", nil},
		{"private", "@id=m1;user-id=2;room-id=1 :person!person@person.tmi.twitch.tv PRIVMSG #alpha :hello", []twitch.EventKind{twitch.EventMessage}},
		{"join", ":person!person@person.tmi.twitch.tv JOIN #alpha", []twitch.EventKind{twitch.EventMembership}},
		{"raw", ":tmi.twitch.tv 372 viewer :motd", []twitch.EventKind{twitch.EventRaw}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{now: func() time.Time { return now }}
			var got []twitch.EventKind
			client.dispatch(nil, func(event twitch.Event) { got = append(got, event.Kind) }, gempir.ParseMessage(tt.raw))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("emitted %v, want %v", got, tt.want)
			}
		})
	}
}
