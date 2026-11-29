package irc

import (
	"maps"
	"slices"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
)

// normalizeMessage converts one parsed message into the internal event model
// used by the rest of twi. It is the single normalization entry point:
// Client.dispatch hands it each forwarded message twi has an event for.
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

// cloneNonEmpty copies m and returns nil for an empty map, which maps.Clone
// alone does not: a normalized event carries nil, not an empty allocation.
func cloneNonEmpty[M ~map[K]V, K comparable, V any](m M) M {
	if len(m) == 0 {
		return nil
	}
	return maps.Clone(m)
}

// cloneNonEmptySlice is the slice twin of cloneNonEmpty.
func cloneNonEmptySlice[S ~[]E, E any](s S) S {
	if len(s) == 0 {
		return nil
	}
	return slices.Clone(s)
}
