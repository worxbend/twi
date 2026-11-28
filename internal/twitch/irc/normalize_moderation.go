package irc

import (
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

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
			BanDuration:  time.Duration(message.BanDuration) * time.Second,
			Text:         textsafe.Display(message.Message),
			RawTags:      cloneStringMap(message.Tags),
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
			RawTags:         cloneStringMap(message.Tags),
		},
	}
}
