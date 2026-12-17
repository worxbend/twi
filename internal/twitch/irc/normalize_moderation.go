package irc

import (
	"math"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const maxBanDurationSeconds = math.MaxInt64 / int64(time.Second)

func clampBanDuration(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	if int64(seconds) >= maxBanDurationSeconds {
		return time.Duration(maxBanDurationSeconds) * time.Second
	}
	return time.Duration(seconds) * time.Second
}

func NormalizeClearChatMessage(message gempir.ClearChatMessage) twitch.Event {
	eventType := twitch.ModerationChatCleared
	if message.TargetUsername != "" {
		eventType = twitch.ModerationUserBanned
	}
	if message.BanDuration > 0 {
		eventType = twitch.ModerationUserTimedOut
	}

	return twitch.Event{
		Kind: twitch.EventModeration,
		Moderation: twitch.ModerationEvent{
			Type:         eventType,
			Channel:      message.Channel,
			RoomID:       message.RoomID,
			Timestamp:    message.Time,
			TargetUserID: message.TargetUserID,
			TargetLogin:  textsafe.Display(message.TargetUsername),
			BanDuration:  clampBanDuration(message.BanDuration),
			Text:         textsafe.Display(message.Message),
			RawTags:      cloneNonEmpty(message.Tags),
		},
	}
}

func NormalizeClearMessage(message gempir.ClearMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventModeration,
		Moderation: twitch.ModerationEvent{
			Type:            twitch.ModerationMessageDeleted,
			Channel:         message.Channel,
			TargetLogin:     textsafe.Display(message.Login),
			TargetMessageID: message.TargetMsgID,
			Text:            textsafe.Display(message.Message),
			RawTags:         cloneNonEmpty(message.Tags),
		},
	}
}
