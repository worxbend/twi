// Package automation defines versioned public records shared by CLI adapters.
package automation

import "time"

// Record and send-result discriminators. They are wire strings: consumers
// match on them and history persists and filters on them, so a value never
// changes.
const (
	// RecordTypeMessage is the type of a chat message.
	RecordTypeMessage = "message"
	// RecordTypeNotice is the type of a Twitch NOTICE.
	RecordTypeNotice = "notice"
	// RecordTypeUserNotice is the type of a Twitch USERNOTICE, such as a
	// sub or a raid.
	RecordTypeUserNotice = "user_notice"
	// RecordTypeSendResult is the type of a producer's send receipt.
	RecordTypeSendResult = "send_result"
	// SourceLive marks a record read from a live chat reader.
	SourceLive = "live"
	// SourceHistory marks a record read back from recorded history.
	SourceHistory = "history"
	// SourceLocal marks a record that never came from Twitch; history
	// refuses to store it.
	SourceLocal = "local"
	// TimeSourceReceived marks an event time copied from the local receive
	// time because the platform supplied none.
	TimeSourceReceived = "received"
	// TimeSourceIRCServer marks an event time from the IRC server's
	// tmi-sent-ts tag.
	TimeSourceIRCServer = "irc_server"
	// TimeSourceEventSubEnvelope marks an event time from the EventSub
	// message envelope.
	TimeSourceEventSubEnvelope = "eventsub_envelope"
)

type Channel struct {
	ID    string `json:"id"`
	Login string `json:"login"`
}
type Author struct {
	ID          string `json:"id"`
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
}
type Reply struct {
	ParentID    string `json:"parent_id"`
	AuthorLogin string `json:"author_login,omitempty"`
	Text        string `json:"text,omitempty"`
}
type Fragment struct {
	Bits int    `json:"bits,omitempty"`
	Tier int    `json:"tier,omitempty"`
	Type string `json:"type"`
	Text string `json:"text"`
	ID   string `json:"id,omitempty"`
}
type Badge struct {
	SetID string `json:"set_id"`
	ID    string `json:"id"`
	Info  string `json:"info,omitempty"`
}
type Record struct {
	AuthorColor          string            `json:"author_color,omitempty"`
	Badges               []Badge           `json:"badges,omitempty"`
	SourceBadges         []Badge           `json:"source_badges,omitempty"`
	Bits                 int               `json:"bits,omitempty"`
	FirstMessage         bool              `json:"first_message,omitempty"`
	PlatformMessageType  string            `json:"platform_message_type,omitempty"`
	ModerationParameters map[string]string `json:"moderation_parameters,omitempty"`
	MessageKind          string            `json:"message_kind,omitempty"`
	BanDurationMS        int64             `json:"ban_duration_ms,omitempty"`
	TimeoutExpiresAt     *time.Time        `json:"timeout_expires_at,omitempty"`
	Action               string            `json:"action,omitempty"`
	Moderator            *Author           `json:"moderator,omitempty"`
	SystemText           string            `json:"system_text,omitempty"`
	NoticeParameters     map[string]string `json:"notice_parameters,omitempty"`
	SchemaVersion        int               `json:"schema_version"`
	Type                 string            `json:"type"`
	ID                   string            `json:"id"`
	Channel              Channel           `json:"channel"`
	Author               Author            `json:"author"`
	Text                 string            `json:"text"`
	EventAt              time.Time         `json:"event_at"`
	ReceivedAt           time.Time         `json:"received_at"`
	TimeSource           string            `json:"time_source"`
	Transport            Transport         `json:"transport"`
	Source               string            `json:"source"`
	Cursor               *string           `json:"cursor"`
	Reply                *Reply            `json:"reply"`
	Deleted              bool              `json:"deleted"`
	DeliveryID           string            `json:"delivery_id,omitempty"`
	SourceChannel        *Channel          `json:"source_channel,omitempty"`
	SourceMessageID      string            `json:"source_message_id,omitempty"`
	Fragments            []Fragment        `json:"fragments,omitempty"`
	TargetMessageID      string            `json:"target_message_id,omitempty"`
	TargetUserID         string            `json:"target_user_id,omitempty"`
	Reason               string            `json:"reason,omitempty"`
}
