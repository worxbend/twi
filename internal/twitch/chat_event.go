package twitch

import "time"

// Event is one normalized chat event, the port type of ChatClient. Kind
// names the one payload field that is set: Message, Notice, UserNotice,
// RoomState (also for EventChannelReady), Moderation, UserState, Membership,
// Connection, Raw, or Err for EventError.
type Event struct {
	Kind       EventKind
	Message    ChatMessage
	Notice     Notice
	UserNotice UserNotice
	RoomState  RoomState
	Moderation ModerationEvent
	UserState  UserState
	Membership MembershipEvent
	Connection ConnectionEvent
	Raw        RawEvent
	Err        error
}

// EventKind names which payload of an Event is set.
type EventKind string

// The kinds a transport may report. EventError is deliberately kept even
// though the IRC adapter never sets it: Event is the port type of ChatClient,
// not an adapter's private enum, and a future transport's failures reaching
// the user as silence is a worse outcome than one unused constant.
const (
	EventChannelReady EventKind = "channel_ready"
	EventMessage      EventKind = "message"
	EventNotice       EventKind = "notice"
	EventUserNotice   EventKind = "user_notice"
	EventRoomState    EventKind = "room_state"
	EventModeration   EventKind = "moderation"
	EventUserState    EventKind = "user_state"
	EventMembership   EventKind = "membership"
	EventConnection   EventKind = "connection"
	EventRaw          EventKind = "raw"
	EventError        EventKind = "error"
)

// Notice is a server notice about channel or account state, or a rejected
// login (AuthFailed).
type Notice struct {
	Channel string
	ID      string
	Text    string
	// AuthFailed marks a notice that means Twitch rejected the credentials,
	// as opposed to one describing channel or account state on a connection
	// that authenticated fine.
	//
	// The transport sets it, because recognising it requires knowing what
	// Twitch's login failures look like on the wire -- these arrive before
	// registration completes, on the "*" channel, with no msg-id, so the
	// message text is the only signal. Consumers act on the flag rather than
	// re-deriving it, which is the same rule ErrAuthFailed follows for
	// connection errors.
	AuthFailed bool
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}

// UserNotice is a Twitch user notice such as a sub, raid or announcement.
// MessageID names its kind, SystemText is Twitch's description of it, Text
// is the user's own message if any, and Params holds kind-specific values.
type UserNotice struct {
	Provenance
	ID          string
	Channel     string
	RoomID      string
	Timestamp   time.Time
	AuthorLogin string
	AuthorID    string
	DisplayName string
	AuthorColor string
	Badges      []Badge
	Text        string
	SystemText  string
	MessageID   string
	Params      map[string]string
	Emotes      []Emote
	Fragments   []MessageFragment
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}

// RoomState identifies a room and, when Twitch reported them, its chat-mode
// settings in State.
type RoomState struct {
	Channel string
	RoomID  string
	State   map[string]int
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}

// ModerationEvent is a moderation action or chat clear.
//
// It does not embed Provenance. A moderation event has no message of its own
// in a source room and carries no author badges, so SourceMessageID and
// SourceBadges would always be blank; it keeps only the delivery ID and the
// source channel of a shared-chat action.
//
// Identity follows ChatMessage: ModeratorLogin and TargetLogin are the keys
// (compare and look up by them), while ModeratorName and TargetName are the
// display names, matching ChatMessage.AuthorLogin and DisplayName.
type ModerationEvent struct {
	// Parameters contains only curated action-specific settings, never raw payloads or deleted bodies.
	Parameters         map[string]string
	ModeratorName      string
	TargetName         string
	ExpiresAt          time.Time
	SourceChannelID    string
	SourceChannelLogin string
	Action             string
	ModeratorID        string
	ModeratorLogin     string
	Reason             string
	DeliveryID         string
	Type               ModerationType
	Channel            string
	RoomID             string
	Timestamp          time.Time
	TargetUserID       string
	TargetLogin        string
	TargetMessageID    string
	BanDuration        time.Duration
	Text               string
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}

// ModerationType classifies a ModerationEvent.
type ModerationType string

const (
	ModerationAction              ModerationType = "moderation_action"
	ModerationChatCleared         ModerationType = "chat_cleared"
	ModerationUserMessagesCleared ModerationType = "user_messages_cleared"
	ModerationUserBanned          ModerationType = "user_banned"
	ModerationUserTimedOut        ModerationType = "user_timed_out"
	ModerationMessageDeleted      ModerationType = "message_deleted"
)

// UserState is the authenticated user's own identity, badges and emote sets
// in a channel.
type UserState struct {
	Channel     string
	AuthorLogin string
	AuthorID    string
	DisplayName string
	AuthorColor string
	Badges      []Badge
	EmoteSets   []string
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}

// MembershipEvent reports a user joining or leaving a channel's chat.
//
// Twitch delivers these through the twitch.tv/membership IRC capability as
// plain JOIN/PART lines with no tags, so a login is the only identity
// available - there is no user ID, display name, or badge information. Twitch
// also batches and delays membership for large channels and omits it entirely
// past a viewer threshold, so treat the resulting roster as a best-effort
// view of chat presence rather than an authoritative viewer list.
type MembershipEvent struct {
	Type    MembershipType
	Channel string
	Login   string
	At      time.Time
}

// MembershipType says whether a MembershipEvent is a join or a part.
type MembershipType string

const (
	MembershipJoin MembershipType = "join"
	MembershipPart MembershipType = "part"
)

// ConnectionEvent is a change of the transport connection. Reason describes
// it; Err, when set, is the failure behind a disconnect.
type ConnectionEvent struct {
	Type   ConnectionEventType
	At     time.Time
	Reason string
	Err    error
}

// ConnectionEventType is the kind of a ConnectionEvent.
type ConnectionEventType string

const (
	ConnectionEventConnect    ConnectionEventType = "connect"
	ConnectionEventReconnect  ConnectionEventType = "reconnect"
	ConnectionEventDisconnect ConnectionEventType = "disconnect"
)

// RawEvent carries a transport message no other kind models, kept for
// diagnostics. Text is display-safe; Raw and RawTags are not.
type RawEvent struct {
	RawType string
	Text    string
	Raw     string
	// RawTags is retained only for diagnostics/debug views.
	RawTags map[string]string
}
