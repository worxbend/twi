package history

import (
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// recordKind is a record's type as history persists it, in events.kind and
// in the payload's "type". Stores on disk hold these strings and SQL filters
// on them, so a kind's value never changes.
type recordKind string

const (
	kindMessage    recordKind = "message"
	kindUserNotice recordKind = "user_notice"
	kindSendResult recordKind = "send_result"
)

// The moderation kinds history applies. output.FromEvent copies a record's
// type from the twitch moderation type, so these are the same strings.
const (
	kindMessageDeleted      = recordKind(twitch.ModerationMessageDeleted)
	kindChatCleared         = recordKind(twitch.ModerationChatCleared)
	kindUserBanned          = recordKind(twitch.ModerationUserBanned)
	kindUserTimedOut        = recordKind(twitch.ModerationUserTimedOut)
	kindUserMessagesCleared = recordKind(twitch.ModerationUserMessagesCleared)
)

// Legacy kinds no producer emits. EventSub's "delete" and "clear" actions map
// to kindMessageDeleted and kindChatCleared before they reach a record.
const (
	legacyKindDelete recordKind = "delete"
	legacyKindClear  recordKind = "clear"
)

func kindOf(r automation.Record) recordKind { return recordKind(r.Type) }

// isRedactableKind reports whether records of kind k carry chat text that
// moderation redacts.
func isRedactableKind(k recordKind) bool {
	return k == kindMessage || k == kindUserNotice
}

// isModerationKind reports whether a record of kind k redacts stored rows.
func isModerationKind(k recordKind) bool {
	return isMessageDeletion(k) || k == legacyKindClear || k == kindChatCleared || isUserScopedModeration(k)
}

// isMessageDeletion reports whether kind k removes one message by its id.
func isMessageDeletion(k recordKind) bool {
	return k == legacyKindDelete || k == kindMessageDeleted
}

// isUserScopedModeration reports whether kind k removes one user's messages.
func isUserScopedModeration(k recordKind) bool {
	return k == kindUserBanned || k == kindUserTimedOut || k == kindUserMessagesCleared
}
