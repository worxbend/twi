package irc

import (
	"strings"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func NormalizeNoticeMessage(message gempir.NoticeMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventNotice,
		Notice: twitch.Notice{
			Channel:    message.Channel,
			ID:         message.MsgID,
			Text:       textsafe.Display(message.Message),
			AuthFailed: isAuthNoticeText(message.Message),
			RawTags:    cloneNonEmpty(message.Tags),
		},
	}
}

func NormalizeRoomStateMessage(message gempir.RoomStateMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventRoomState,
		RoomState: twitch.RoomState{
			Channel: message.Channel,
			RoomID:  message.RoomID,
			State:   cloneNonEmpty(message.State),
			RawTags: cloneNonEmpty(message.Tags),
		},
	}
}

func NormalizeUserStateMessage(message gempir.UserStateMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventUserState,
		UserState: twitch.UserState{
			Channel:     message.Channel,
			AuthorLogin: textsafe.Display(message.User.Name),
			AuthorID:    message.User.ID,
			DisplayName: textsafe.Display(message.User.DisplayName),
			AuthorColor: message.User.Color,
			Badges:      normalizeBadges(message.User.Badges, message.Tags),
			EmoteSets:   cloneNonEmptySlice(message.EmoteSets),
			RawTags:     cloneNonEmpty(message.Tags),
		},
	}
}

// NormalizeUserJoinMessage converts a membership JOIN into a normalized
// event. JOIN/PART carry no IRC tags, so at is supplied by the caller rather
// than read from the message.
func NormalizeUserJoinMessage(message gempir.UserJoinMessage, at time.Time) twitch.Event {
	return membershipEvent(twitch.MembershipJoin, message.Channel, message.User, at)
}

// NormalizeUserPartMessage converts a membership PART into a normalized
// event.
func NormalizeUserPartMessage(message gempir.UserPartMessage, at time.Time) twitch.Event {
	return membershipEvent(twitch.MembershipPart, message.Channel, message.User, at)
}

func membershipEvent(membership twitch.MembershipType, channel, login string, at time.Time) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventMembership,
		Membership: twitch.MembershipEvent{
			Type:    membership,
			Channel: strings.TrimPrefix(strings.TrimSpace(channel), "#"),
			Login:   strings.ToLower(strings.TrimSpace(textsafe.Display(login))),
			At:      at,
		},
	}
}

func NormalizeReconnectMessage(message gempir.ReconnectMessage, at time.Time) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventConnection,
		Connection: twitch.ConnectionEvent{
			Type:   twitch.ConnectionEventReconnect,
			At:     at,
			Reason: strings.TrimSpace(textsafe.Display(message.Raw)),
		},
	}
}

func NormalizeConnect(at time.Time) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventConnection,
		Connection: twitch.ConnectionEvent{
			Type: twitch.ConnectionEventConnect,
			At:   at,
		},
	}
}

func NormalizeDisconnect(err error, at time.Time) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventConnection,
		Err:  err,
		Connection: twitch.ConnectionEvent{
			Type: twitch.ConnectionEventDisconnect,
			At:   at,
			Err:  err,
		},
	}
}

func NormalizeRawMessage(message gempir.RawMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventRaw,
		Raw: twitch.RawEvent{
			RawType: message.RawType,
			Text:    textsafe.Display(message.Message),
			Raw:     message.Raw,
			RawTags: cloneNonEmpty(message.Tags),
		},
	}
}
