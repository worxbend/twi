package eventsub

import (
	"encoding/json"
	"strconv"

	"github.com/worxbend/twi/internal/twitch"
)

type chatNotificationPayload struct {
	chatChatterPayload
	chatSourcePayload
	MessageID  string      `json:"message_id"`
	NoticeType string      `json:"notice_type"`
	System     string      `json:"system_message"`
	Message    chatBody    `json:"message"`
	Badges     []chatBadge `json:"badges"`
	Raid       struct {
		UserID    string `json:"user_id"`
		UserLogin string `json:"user_login"`
		Viewers   int    `json:"viewer_count"`
	} `json:"raid"`
	Sub struct {
		Tier   string `json:"sub_tier"`
		Prime  bool   `json:"is_prime"`
		Months int    `json:"duration_months"`
	} `json:"sub"`
	Resub struct {
		Tier   string `json:"sub_tier"`
		Months int    `json:"cumulative_months"`
	} `json:"resub"`
	Gift struct {
		RecipientID    string `json:"recipient_user_id"`
		RecipientLogin string `json:"recipient_user_login"`
		Tier           string `json:"sub_tier"`
	} `json:"sub_gift"`
}

type heldMessagePayload struct {
	BroadcasterID    string `json:"broadcaster_user_id"`
	BroadcasterLogin string `json:"broadcaster_user_login"`
	UserID           string `json:"user_id"`
	MessageID        string `json:"message_id"`
	Status           string `json:"status"`
}

func normalizeControl(frame envelope) (twitch.Event, bool, error) {
	switch frame.Metadata.Subscription {
	case "channel.chat.notification":
		return normalizeChatNotification(frame)
	case "channel.chat.user_message_hold", "channel.chat.user_message_update":
		return normalizeHeldMessage(frame)
	case "channel.moderate":
		return normalizeModeration(frame)
	}
	return twitch.Event{}, false, nil
}

func normalizeChatNotification(frame envelope) (twitch.Event, bool, error) {
	var data chatNotificationPayload
	if err := json.Unmarshal(frame.Payload.Event, &data); err != nil {
		return twitch.Event{}, true, malformed("invalid EventSub chat notification")
	}
	if data.BroadcasterLogin == "" || data.NoticeType == "" {
		return twitch.Event{}, true, malformed("EventSub notification missing channel or type")
	}
	notice := twitch.UserNotice{
		DeliveryID:         frame.Metadata.ID,
		SourceChannelID:    data.SourceID,
		SourceChannelLogin: data.SourceLogin,
		SourceMessageID:    data.SourceMessageID,
		ID:                 data.MessageID,
		MessageID:          data.NoticeType,
		Channel:            data.BroadcasterLogin,
		RoomID:             data.BroadcasterID,
		Timestamp:          frame.Metadata.At,
		AuthorID:           data.ChatterID,
		AuthorLogin:        data.ChatterLogin,
		DisplayName:        data.ChatterName,
		AuthorColor:        data.Color,
		Text:               data.Message.Text,
		SystemText:         data.System,
		Fragments:          normalizeFragments(data.Message.Fragments),
		Badges:             normalizeBadges(data.Badges),
		Params:             map[string]string{},
		SourceBadges:       normalizeBadges(data.SourceBadges),
	}
	switch data.NoticeType {
	case "raid":
		notice.Params["viewer_count"] = strconv.Itoa(data.Raid.Viewers)
		notice.Params["raider_user_id"] = data.Raid.UserID
		notice.Params["raider_login"] = data.Raid.UserLogin
	case "sub":
		notice.Params["sub_tier"] = data.Sub.Tier
		notice.Params["months"] = strconv.Itoa(data.Sub.Months)
		notice.Params["is_prime"] = strconv.FormatBool(data.Sub.Prime)
	case "resub":
		notice.Params["sub_tier"] = data.Resub.Tier
		notice.Params["months"] = strconv.Itoa(data.Resub.Months)
	case "sub_gift":
		notice.Params["recipient_user_id"] = data.Gift.RecipientID
		notice.Params["recipient_login"] = data.Gift.RecipientLogin
		notice.Params["sub_tier"] = data.Gift.Tier
	}
	return twitch.Event{Kind: twitch.EventUserNotice, UserNotice: sanitizeUserNotice(notice)}, true, nil
}

func normalizeHeldMessage(frame envelope) (twitch.Event, bool, error) {
	var data heldMessagePayload
	if err := json.Unmarshal(frame.Payload.Event, &data); err != nil {
		return twitch.Event{}, true, malformed("invalid EventSub held-message notification")
	}
	if data.MessageID == "" || data.BroadcasterLogin == "" {
		return twitch.Event{}, true, malformed("held-message notification missing identity")
	}
	action := "message_held"
	kind := twitch.ModerationAction
	if frame.Metadata.Subscription == "channel.chat.user_message_update" {
		action = "message_" + data.Status
		if data.Status == "denied" {
			kind = twitch.ModerationMessageDeleted
		}
	}
	return twitch.Event{
		Kind: twitch.EventModeration,
		Moderation: sanitizeModeration(twitch.ModerationEvent{
			Type:            kind,
			Action:          action,
			DeliveryID:      frame.Metadata.ID,
			Channel:         data.BroadcasterLogin,
			RoomID:          data.BroadcasterID,
			TargetUserID:    data.UserID,
			TargetMessageID: data.MessageID,
			Timestamp:       frame.Metadata.At,
		}),
	}, true, nil
}
