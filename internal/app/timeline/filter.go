package timeline

import (
	"strings"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/twitch"
)

// MentionTarget normalizes login once for a batch of mention checks.
// An empty result matches any @mention.
func MentionTarget(login string) string {
	return normalizeMentionLogin(login)
}

// MessageMentionsLogin reports whether message @mentions mentionLogin, or
// mentions anyone when mentionLogin is empty.
func MessageMentionsLogin(message twitch.ChatMessage, mentionLogin string) bool {
	return MessageMentionsTarget(message, MentionTarget(mentionLogin))
}

// MessageMentionsTarget reports whether message @mentions target.
// target is a MentionTarget result; an empty target matches any mention.
func MessageMentionsTarget(message twitch.ChatMessage, target string) bool {
	for _, fragment := range message.Fragments {
		if fragment.Type == twitch.FragmentMention && mentionTextMatches(fragment.Text, target) {
			return true
		}
		if target != "" && textHasMention(fragment.Text, target) {
			return true
		}
	}
	return textHasMention(message.Text, target)
}

func mentionTextMatches(text, target string) bool {
	mention := normalizeMentionLogin(text)
	if mention == "" {
		return false
	}
	return target == "" || mention == target
}

func textHasMention(text, target string) bool {
	if strings.IndexByte(text, '@') < 0 {
		return false
	}
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '@')
		if at < 0 {
			return false
		}
		start := i + at + 1
		if start >= len(text) {
			return false
		}
		r, size := utf8.DecodeRuneInString(text[start:])
		if !twitch.IsMentionRune(r) {
			i = start
			continue
		}
		end := start + size
		for end < len(text) {
			next, nextSize := utf8.DecodeRuneInString(text[end:])
			if !twitch.IsMentionRune(next) {
				break
			}
			end += nextSize
		}
		if target == "" || strings.EqualFold(text[start:end], target) {
			return true
		}
		// Resume at end so a directly following '@' (as in "@a@b") starts the next check.
		i = end
	}
	return false
}

func normalizeMentionLogin(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "@")
	value = strings.TrimPrefix(value, "#")
	if value == "" {
		return ""
	}
	runes := []rune(value)
	end := 0
	for end < len(runes) && twitch.IsMentionRune(runes[end]) {
		end++
	}
	if end == 0 {
		return ""
	}
	return strings.ToLower(string(runes[:end]))
}

// filteredRoles are the roles the role filter matches. Staff and
// subscriber badges do not count.
const filteredRoles = twitch.RoleBroadcaster | twitch.RoleModerator | twitch.RoleVIP

// MessageHasRoleBadge reports whether message carries a broadcaster,
// moderator or VIP badge.
func MessageHasRoleBadge(message twitch.ChatMessage) bool {
	for _, badge := range message.Badges {
		if twitch.RoleFromBadgeSet(badge.SetID)&filteredRoles != 0 {
			return true
		}
	}
	return false
}

// MessageIsSystemNotice reports whether message is a notice or a system
// message.
func MessageIsSystemNotice(message twitch.ChatMessage) bool {
	return message.Type == twitch.MessageTypeNotice || message.Type == twitch.MessageTypeSystem
}

// MessageIsError reports whether message reports an error, by its raw tags
// or, for a notice or system message, by its ID and text.
func MessageIsError(message twitch.ChatMessage) bool {
	for key, value := range message.RawTags {
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.ToLower(strings.TrimSpace(value))
		// "twi.kind" was also matched here, against a value its only writer
		// never produced. These three remain because a caller can construct a
		// message carrying them, and the filter is meant to honour that.
		if (key == "level" || key == "severity" || key == "twi_type") && value == "error" {
			return true
		}
		if (key == "msg-id" || key == "notice-id" || key == "system-msg") && hasErrorMarker(value) {
			return true
		}
	}
	if message.Type != twitch.MessageTypeNotice && message.Type != twitch.MessageTypeSystem {
		return false
	}
	return hasErrorMarker(strings.ToLower(strings.TrimSpace(message.ID + " " + message.Text)))
}

// errorMarkers are the substrings that mark a notice or system message as an
// error for MessageIsError. Package-level because hasErrorMarker runs
// per message whenever the error filter is active.
var errorMarkers = []string{
	"error",
	"failed",
	"failure",
	"invalid",
	"denied",
	"timeout",
	"timed out",
	"disconnect",
	"connection closed",
}

func hasErrorMarker(value string) bool {
	for _, marker := range errorMarkers {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}
