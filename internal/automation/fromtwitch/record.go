// Package fromtwitch translates the twitch chat model into the published
// automation record. It is pure: no I/O and no clock, so output, capture and
// history can share one mapping (ADR 0011).
package fromtwitch

import (
	"maps"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// Record maps a chat event to its automation record, omitting raw tags and
// wire frames. received is the local observation time, which stands in for
// the event time when the event carries none. ok is false for event kinds that
// have no record.
func Record(e twitch.Event, received time.Time, transport automation.Transport) (automation.Record, bool) {
	r := automation.Record{SchemaVersion: 1, ReceivedAt: received, EventAt: received, TimeSource: automation.TimeSourceReceived, Transport: transport, Source: automation.SourceLive}
	switch e.Kind {
	case twitch.EventMessage:
		r = withMessage(r, e.Message)
	case twitch.EventNotice:
		r = withNotice(r, e.Notice)
	case twitch.EventUserNotice:
		r = withUserNotice(r, e.UserNotice)
	case twitch.EventModeration:
		r = withModeration(r, e.Moderation)
	default:
		return r, false
	}
	r.Channel.Login = strings.TrimPrefix(strings.ToLower(r.Channel.Login), "#")
	return r, true
}

func withMessage(r automation.Record, m twitch.ChatMessage) automation.Record {
	r.Type = automation.RecordTypeMessage
	r.MessageKind = string(m.Type)
	r.AuthorColor = m.AuthorColor
	r.Badges = publicBadges(m.Badges)
	r.SourceBadges = publicBadges(m.SourceBadges)
	r.Bits = m.Bits
	r.FirstMessage = m.FirstMessage
	r.PlatformMessageType = m.PlatformMessageType
	r.ID = m.ID
	r.DeliveryID = m.DeliveryID
	r.SourceMessageID = m.SourceMessageID
	r.SourceChannel = sourceChannel(m.SourceChannelID, m.SourceChannelLogin)
	r.Channel = automation.Channel{ID: m.ChannelID, Login: m.Channel}
	r.Author = automation.Author{ID: m.AuthorID, Login: m.AuthorLogin, DisplayName: m.DisplayName}
	r.Text = m.Text
	r.Deleted = m.Deleted
	r.EventAt, r.TimeSource = eventTime(m.Timestamp, r.ReceivedAt, r.Transport)
	if m.Reply != nil {
		r.Reply = &automation.Reply{ParentID: m.Reply.ParentMessageID, AuthorLogin: m.Reply.ParentLogin, Text: m.Reply.ParentText}
	}
	r.Fragments = publicFragments(m.Fragments)
	return r
}

func withNotice(r automation.Record, n twitch.Notice) automation.Record {
	r.Type = automation.RecordTypeNotice
	r.Channel.Login = n.Channel
	r.Reason = n.ID
	r.Text = n.Text
	return r
}

func withUserNotice(r automation.Record, n twitch.UserNotice) automation.Record {
	r.Type = automation.RecordTypeUserNotice
	r.Channel = automation.Channel{ID: n.RoomID, Login: n.Channel}
	r.ID = n.ID
	r.Reason = n.MessageID
	r.DeliveryID = n.DeliveryID
	r.SystemText = n.SystemText
	r.Text = n.Text
	if r.Text == "" {
		r.Text = n.SystemText
	}
	r.NoticeParameters = maps.Clone(n.Params)
	r.AuthorColor = n.AuthorColor
	r.Badges = publicBadges(n.Badges)
	r.SourceBadges = publicBadges(n.SourceBadges)
	r.Fragments = publicFragments(n.Fragments)
	r.SourceMessageID = n.SourceMessageID
	r.SourceChannel = sourceChannel(n.SourceChannelID, n.SourceChannelLogin)
	r.Author = automation.Author{ID: n.AuthorID, Login: n.AuthorLogin, DisplayName: n.DisplayName}
	r.EventAt, r.TimeSource = eventTime(n.Timestamp, r.ReceivedAt, r.Transport)
	return r
}

func withModeration(r automation.Record, m twitch.ModerationEvent) automation.Record {
	r.Type = string(m.Type)
	r.Channel = automation.Channel{ID: m.RoomID, Login: m.Channel}
	r.DeliveryID = m.DeliveryID
	r.Action = m.Action
	r.ModerationParameters = maps.Clone(m.Parameters)
	r.BanDurationMS = m.BanDuration.Milliseconds()
	if !m.ExpiresAt.IsZero() {
		expires := m.ExpiresAt
		r.TimeoutExpiresAt = &expires
	}
	r.SourceChannel = sourceChannel(m.SourceChannelID, m.SourceChannelLogin)
	r.Reason = m.Reason
	if m.ModeratorID != "" || m.ModeratorLogin != "" {
		r.Moderator = &automation.Author{ID: m.ModeratorID, Login: m.ModeratorLogin, DisplayName: m.ModeratorName}
	}
	r.TargetMessageID = m.TargetMessageID
	r.TargetUserID = m.TargetUserID
	r.Author.Login = m.TargetLogin
	r.Author.DisplayName = m.TargetName
	r.EventAt, r.TimeSource = eventTime(m.Timestamp, r.ReceivedAt, r.Transport)
	return r
}

// eventTime returns the event time and its source: the platform timestamp
// when the event carries one, else the local receive time.
func eventTime(timestamp, received time.Time, transport automation.Transport) (time.Time, string) {
	switch {
	case timestamp.IsZero():
		return received, automation.TimeSourceReceived
	case transport == automation.TransportEventSub:
		return timestamp, automation.TimeSourceEventSubEnvelope
	default:
		return timestamp, automation.TimeSourceIRCServer
	}
}

// sourceChannel names the shared-chat source room, or nil for ordinary chat.
func sourceChannel(id, login string) *automation.Channel {
	if id == "" && login == "" {
		return nil
	}
	return &automation.Channel{ID: id, Login: login}
}

func publicBadges(values []twitch.Badge) []automation.Badge {
	if len(values) == 0 {
		return nil
	}
	badges := make([]automation.Badge, len(values))
	for i, badge := range values {
		badges[i] = automation.Badge{SetID: badge.SetID, ID: badge.ID, Info: badge.Info}
	}
	return badges
}

func publicFragments(values []twitch.MessageFragment) []automation.Fragment {
	if len(values) == 0 {
		return nil
	}
	fragments := make([]automation.Fragment, len(values))
	for i, fragment := range values {
		fragments[i] = automation.Fragment{Type: string(fragment.Type), Text: fragment.Text, ID: fragment.Ref.ID, Bits: fragment.Bits, Tier: fragment.Tier}
	}
	return fragments
}
