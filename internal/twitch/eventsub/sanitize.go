package eventsub

import (
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// Normalized text is display-safe (ADR 0012): every display field leaves
// this adapter through textsafe.Display, as it does in the IRC adapter.
// Identifiers, channel logins, colours and type tags are not display fields;
// a badge's set and version are.
//
// Chat messages are sanitized after /me detection, because the CTCP
// delimiter that marks an action is itself a control character.

func sanitizeChatMessage(message twitch.ChatMessage) twitch.ChatMessage {
	message.AuthorLogin = textsafe.Display(message.AuthorLogin)
	message.DisplayName = textsafe.Display(message.DisplayName)
	message.Text = textsafe.Display(message.Text)
	message.Fragments = sanitizeFragments(message.Fragments)
	message.Badges = sanitizeBadges(message.Badges)
	message.SourceBadges = sanitizeBadges(message.SourceBadges)
	if message.Reply != nil {
		reply := *message.Reply
		reply.ParentLogin = textsafe.Display(reply.ParentLogin)
		reply.ParentAuthor = textsafe.Display(reply.ParentAuthor)
		reply.ParentText = textsafe.Display(reply.ParentText)
		message.Reply = &reply
	}
	return message
}

func sanitizeUserNotice(notice twitch.UserNotice) twitch.UserNotice {
	notice.AuthorLogin = textsafe.Display(notice.AuthorLogin)
	notice.DisplayName = textsafe.Display(notice.DisplayName)
	notice.Text = textsafe.Display(notice.Text)
	notice.SystemText = textsafe.Display(notice.SystemText)
	notice.Fragments = sanitizeFragments(notice.Fragments)
	notice.Badges = sanitizeBadges(notice.Badges)
	notice.SourceBadges = sanitizeBadges(notice.SourceBadges)
	notice.Params = sanitizeValues(notice.Params)
	return notice
}

func sanitizeModeration(event twitch.ModerationEvent) twitch.ModerationEvent {
	event.Action = textsafe.Display(event.Action)
	event.ModeratorLogin = textsafe.Display(event.ModeratorLogin)
	event.ModeratorName = textsafe.Display(event.ModeratorName)
	event.TargetLogin = textsafe.Display(event.TargetLogin)
	event.TargetName = textsafe.Display(event.TargetName)
	event.Reason = textsafe.Display(event.Reason)
	event.Text = textsafe.Display(event.Text)
	event.Parameters = sanitizeValues(event.Parameters)
	return event
}

// The helpers below rewrite in place: their arguments are slices and maps
// the normalizers have just built and nothing else holds.

// sanitizeBadges cleans a badge's set and version as well as its info: a
// text badge label shows them ("[subscriber/12]"), and the IRC adapter
// sanitises all three.
func sanitizeBadges(badges []twitch.Badge) []twitch.Badge {
	for i := range badges {
		badges[i].SetID = textsafe.Display(badges[i].SetID)
		badges[i].ID = textsafe.Display(badges[i].ID)
		badges[i].Info = textsafe.Display(badges[i].Info)
	}
	return badges
}

func sanitizeFragments(fragments []twitch.MessageFragment) []twitch.MessageFragment {
	for i := range fragments {
		fragments[i].Text = textsafe.Display(fragments[i].Text)
	}
	return fragments
}

func sanitizeValues(values map[string]string) map[string]string {
	for key, value := range values {
		values[key] = textsafe.Display(value)
	}
	return values
}
