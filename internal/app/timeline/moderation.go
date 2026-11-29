package timeline

import (
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

// ApplyModeration redacts messages a moderator removed, rather than echoing
// the removal as a new chat line.
//
// Twitch's CLEARMSG carries the deleted message's text, and reprinting it
// would put the removed words back on screen - the opposite of what the
// moderator asked for, on a terminal that is often being streamed. The text
// stays in the debug log for after-the-fact review and nowhere else.
func (s *Service) ApplyModeration(t Moderated, event twitch.ModerationEvent) {
	switch event.Type {
	case twitch.ModerationChatCleared:
		t.Clear()
	case twitch.ModerationMessageDeleted:
		t.MarkDeleted(func(msg twitch.ChatMessage) bool {
			return event.TargetMessageID != "" && msg.ID == event.TargetMessageID
		})
	case twitch.ModerationUserBanned, twitch.ModerationUserTimedOut:
		// A ban or timeout retroactively removes everything that user said,
		// which is what Twitch's own clients show and what a moderator means
		// by the action.
		target := strings.ToLower(strings.TrimSpace(event.TargetLogin))
		if target == "" {
			return
		}
		t.MarkDeleted(func(msg twitch.ChatMessage) bool {
			return strings.ToLower(strings.TrimSpace(msg.AuthorLogin)) == target
		})
	}
}
