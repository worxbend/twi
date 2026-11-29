package twitchtest

import (
	"fmt"

	"github.com/worxbend/twi/internal/twitch"
)

// MustChannels parses fixture channel names in order, keeping repeats, and
// panics on a name twitch.ParseChannel rejects: that is a broken fixture,
// not a case under test.
func MustChannels(names ...string) []twitch.Channel {
	channels := make([]twitch.Channel, len(names))
	for i, name := range names {
		channel, err := twitch.ParseChannel(name)
		if err != nil {
			panic(fmt.Sprintf("fixture channel %q: %v", name, err))
		}
		channels[i] = channel
	}
	return channels
}
