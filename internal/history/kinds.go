package history

import (
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// RecordKind is a record's type as history persists it, in events.kind and
// in the payload's "type". Stores on disk hold these strings and SQL filters
// on them, so a kind's value never changes.
type RecordKind string

const (
	KindMessage    RecordKind = automation.RecordTypeMessage
	KindUserNotice RecordKind = automation.RecordTypeUserNotice
	KindSendResult RecordKind = automation.RecordTypeSendResult
)

// The moderation kinds history applies. fromtwitch.Record copies a record's
// type from the twitch moderation type, so these are the same strings.
const (
	KindMessageDeleted      = RecordKind(twitch.ModerationMessageDeleted)
	KindChatCleared         = RecordKind(twitch.ModerationChatCleared)
	KindUserBanned          = RecordKind(twitch.ModerationUserBanned)
	KindUserTimedOut        = RecordKind(twitch.ModerationUserTimedOut)
	KindUserMessagesCleared = RecordKind(twitch.ModerationUserMessagesCleared)
)

// KindOf is the persisted kind of r.
func KindOf(r automation.Record) RecordKind { return RecordKind(r.Type) }

// IsRedactableKind reports whether records of kind k carry chat text that
// moderation redacts.
func IsRedactableKind(k RecordKind) bool {
	return k == KindMessage || k == KindUserNotice
}

// IsModerationKind reports whether a record of kind k redacts stored rows.
func IsModerationKind(k RecordKind) bool {
	return IsMessageDeletion(k) || k == KindChatCleared || IsUserScopedModeration(k)
}

// IsMessageDeletion reports whether kind k removes one message by its id.
func IsMessageDeletion(k RecordKind) bool {
	return k == KindMessageDeleted
}

// IsUserScopedModeration reports whether kind k removes one user's messages.
func IsUserScopedModeration(k RecordKind) bool {
	return k == KindUserBanned || k == KindUserTimedOut || k == KindUserMessagesCleared
}
