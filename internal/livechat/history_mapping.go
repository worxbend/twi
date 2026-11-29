package livechat

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// Record types the history source maps: the automation.Record Type values
// the recorder writes for chat lines.
const (
	recordTypeMessage    = "message"
	recordTypeNotice     = "notice"
	recordTypeUserNotice = "user_notice"
)

func isModerationRecord(record automation.Record) bool {
	switch twitch.ModerationType(record.Type) {
	case twitch.ModerationAction, twitch.ModerationChatCleared, twitch.ModerationUserMessagesCleared, twitch.ModerationUserBanned, twitch.ModerationUserTimedOut, twitch.ModerationMessageDeleted:
		return true
	}
	return false
}

func historyChatMessage(record automation.Record) twitch.ChatMessage {
	kind := twitch.MessageTypeChat
	switch twitch.MessageType(record.MessageKind) {
	case twitch.MessageTypeAction, twitch.MessageTypeNotice, twitch.MessageTypeSystem:
		kind = twitch.MessageType(record.MessageKind)
	}
	if record.Type == recordTypeNotice {
		kind = twitch.MessageTypeNotice
	}
	if record.Type == recordTypeUserNotice {
		kind = twitch.MessageTypeNotice
		if record.SystemText != "" && record.Text != record.SystemText {
			record.Text = strings.TrimSpace(strings.Join(nonEmptyStrings(record.SystemText, record.Text), " "))
		}
	}
	message := twitch.ChatMessage{
		AuthorColor:         record.AuthorColor,
		Bits:                record.Bits,
		FirstMessage:        record.FirstMessage,
		PlatformMessageType: record.PlatformMessageType,
		ID:                  record.ID,
		Channel:             record.Channel.Login,
		ChannelID:           record.Channel.ID,
		Timestamp:           record.EventAt,
		AuthorID:            record.Author.ID,
		AuthorLogin:         record.Author.Login,
		DisplayName:         record.Author.DisplayName,
		Text:                record.Text,
		Type:                kind,
		Provenance:          twitch.Provenance{DeliveryID: record.DeliveryID, SourceMessageID: record.SourceMessageID},
		SystemEventID:       record.Reason,
	}
	for _, badge := range record.Badges {
		message.Badges = append(message.Badges, twitch.Badge{SetID: badge.SetID, ID: badge.ID, Info: badge.Info})
	}
	for _, badge := range record.SourceBadges {
		message.SourceBadges = append(message.SourceBadges, twitch.Badge{SetID: badge.SetID, ID: badge.ID, Info: badge.Info})
	}
	if record.SourceChannel != nil {
		message.SourceChannelID = record.SourceChannel.ID
		message.SourceChannelLogin = record.SourceChannel.Login
	}
	if record.Reply != nil {
		message.Reply = &twitch.Reply{ParentMessageID: record.Reply.ParentID, ParentLogin: record.Reply.AuthorLogin, ParentText: record.Reply.Text}
	}
	for _, fragment := range record.Fragments {
		message.Fragments = append(message.Fragments, twitch.MessageFragment{
			Type: twitch.FragmentType(fragment.Type),
			Text: fragment.Text,
			Ref:  twitch.AssetRef{ID: fragment.ID},
			Bits: fragment.Bits,
			Tier: fragment.Tier,
		})
	}
	if record.Type == recordTypeUserNotice && record.SystemText != "" && record.SystemText != record.Text {
		message.Fragments = noticeDisplayFragments(record.SystemText, record.Text, message.Fragments)
	}
	return message
}

func historyModerationEvent(record automation.Record) twitch.ModerationEvent {
	event := twitch.ModerationEvent{
		Type:            twitch.ModerationType(record.Type),
		Channel:         record.Channel.Login,
		RoomID:          record.Channel.ID,
		Timestamp:       record.EventAt,
		TargetUserID:    record.TargetUserID,
		TargetLogin:     record.Author.Login,
		TargetMessageID: record.TargetMessageID,
		DeliveryID:      record.DeliveryID,
		Action:          record.Action,
		Reason:          record.Reason,
		Text:            record.Text,
		TargetName:      record.Author.DisplayName,
	}
	if record.Moderator != nil {
		event.ModeratorID = record.Moderator.ID
		event.ModeratorLogin = record.Moderator.Login
		event.ModeratorName = record.Moderator.DisplayName
	}
	event.Parameters = map[string]string{}
	for key, value := range record.ModerationParameters {
		event.Parameters[key] = value
	}
	if record.BanDurationMS > 0 && record.BanDurationMS <= int64((1<<63-1)/time.Millisecond) {
		event.BanDuration = time.Duration(record.BanDurationMS) * time.Millisecond
	}
	if record.TimeoutExpiresAt != nil {
		event.ExpiresAt = *record.TimeoutExpiresAt
	}
	if record.SourceChannel != nil {
		event.SourceChannelID = record.SourceChannel.ID
		event.SourceChannelLogin = record.SourceChannel.Login
	}
	return event
}
