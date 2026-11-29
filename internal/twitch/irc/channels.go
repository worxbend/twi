package irc

import (
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

func normalizeChannels(values []string) []string {
	channels := make([]string, 0, len(values))
	for _, value := range values {
		channel := normalizeChannel(value)
		if channel != "" && !containsChannel(channels, channel) {
			channels = append(channels, channel)
		}
	}
	return channels
}

// normalizeChannel turns a channel name into the form Twitch IRC expects.
// The rule itself lives in internal/twitch, shared with the config loader and
// the UI; see twitch.ChannelKey for why the lower-casing is a wire requirement
// rather than a formatting choice. Control characters are stripped here,
// rather than in the shared rule, because they are a wire-safety concern
// specific to this transport -- the same reason Send sanitizes chat text
// before it reaches gempir.
func normalizeChannel(value string) string {
	return twitch.ChannelKey(stripControlChars(value))
}

// stripControlChars removes CR, LF, and other C0 controls from a value before
// it reaches gempir's raw PASS/NICK/JOIN/PART wire writes, mirroring the
// stripping sanitizeText applies to outbound chat text. Unlike sanitizeText,
// controls are dropped outright rather than turned into spaces: a username,
// OAuth token, or channel name has no visible text to preserve, only wire
// syntax to protect from an embedded CRLF smuggling a second IRC command.
func stripControlChars(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func containsChannel(channels []string, channel string) bool {
	for _, existing := range channels {
		if existing == channel {
			return true
		}
	}
	return false
}
