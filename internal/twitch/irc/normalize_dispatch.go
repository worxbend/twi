package irc

import (
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
)

// normalizeMessage converts a go-twitch-irc callback payload into the
// internal event model used by the rest of twi.
//
// now stamps the events whose wire form carries no time of its own (JOIN,
// PART, RECONNECT). The caller passes its clock in, so the dispatcher reads
// no hidden time.Now() and can serve as the single entry point for every
// message type.
func normalizeMessage(message gempir.Message, now time.Time) twitch.Event {
	switch message := message.(type) {
	case *gempir.PrivateMessage:
		return NormalizePrivateMessage(*message)
	case *gempir.NoticeMessage:
		return NormalizeNoticeMessage(*message)
	case *gempir.UserNoticeMessage:
		return NormalizeUserNoticeMessage(*message)
	case *gempir.RoomStateMessage:
		return NormalizeRoomStateMessage(*message)
	case *gempir.ClearChatMessage:
		return NormalizeClearChatMessage(*message)
	case *gempir.ClearMessage:
		return NormalizeClearMessage(*message)
	case *gempir.UserStateMessage:
		return NormalizeUserStateMessage(*message)
	case *gempir.UserJoinMessage:
		return NormalizeUserJoinMessage(*message, now)
	case *gempir.UserPartMessage:
		return NormalizeUserPartMessage(*message, now)
	case *gempir.ReconnectMessage:
		return NormalizeReconnectMessage(*message, now)
	case *gempir.RawMessage:
		return NormalizeRawMessage(*message)
	default:
		return twitch.Event{Kind: twitch.EventRaw}
	}
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneIntMap(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]int, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
