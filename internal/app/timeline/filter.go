package timeline

import (
	"strings"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/twitch"
)

// MessageFilter identifies one local chat visibility filter bit.
type MessageFilter uint8

const (
	MessageFilterMentions MessageFilter = 1 << iota
	MessageFilterRoles
	MessageFilterNotices
	MessageFilterErrors
)

// MessageFilterSet is a bitmask of enabled MessageFilter values.
type MessageFilterSet uint8

// Active reports whether at least one filter bit is enabled.
func (s *MessageFilterSet) Active() bool {
	return s != nil && *s != 0
}

// Enabled reports whether filter is enabled in the set.
func (s *MessageFilterSet) Enabled(filter MessageFilter) bool {
	return s != nil && *s&MessageFilterSet(filter) != 0
}

// Toggle flips filter on or off in the set.
func (s *MessageFilterSet) Toggle(filter MessageFilter) {
	if s == nil {
		return
	}
	if s.Enabled(filter) {
		*s &^= MessageFilterSet(filter)
		return
	}
	*s |= MessageFilterSet(filter)
}

// Reset clears every filter bit in the set.
func (s *MessageFilterSet) Reset() {
	if s == nil {
		return
	}
	*s = 0
}

// Matches reports whether a message with traits passes the enabled filters.
// An empty filter set matches every message; multiple enabled filters match
// any message carrying at least one matching trait (OR semantics).
func (s *MessageFilterSet) Matches(traits MessageTraits) bool {
	if !s.Active() {
		return true
	}
	return traits&MessageTraits(*s) != 0
}

// Summary returns a comma-separated list of enabled filter labels in canonical
// order, or "" when no filter is active.
func (s *MessageFilterSet) Summary() string {
	if !s.Active() {
		return ""
	}
	labels := make([]string, 0, len(MessageFilterDefinitions))
	for _, def := range MessageFilterDefinitions {
		if s.Enabled(def.Filter) {
			labels = append(labels, def.Label)
		}
	}
	return strings.Join(labels, ",")
}

// MessageTraits is the filter-relevant shape of one message, classified once
// at ingest. The bits match MessageFilter so a filter set is one mask.
type MessageTraits uint8

const (
	TraitMentionsSelf MessageTraits = 1 << iota
	TraitHasRole
	TraitIsNotice
	TraitIsError
)

// ClassifyMessage reads the traits of msg. mentionTarget is a MentionTarget
// result, so a channel walk normalizes the login once.
func ClassifyMessage(msg twitch.ChatMessage, mentionTarget string) MessageTraits {
	var traits MessageTraits
	if MessageMentionsTarget(msg, mentionTarget) {
		traits |= TraitMentionsSelf
	}
	if MessageHasRoleBadge(msg) {
		traits |= TraitHasRole
	}
	if MessageIsSystemNotice(msg) {
		traits |= TraitIsNotice
	}
	if MessageIsError(msg) {
		traits |= TraitIsError
	}
	return traits
}

// MessageFilterDefinition describes one user-facing message filter for
// shortcut dispatch, status summaries, and palette entries.
type MessageFilterDefinition struct {
	Filter   MessageFilter
	Label    string
	Shortcut string
	Keywords []string
}

// MessageFilterDefinitions lists the supported message filters in display and
// shortcut order.
var MessageFilterDefinitions = []MessageFilterDefinition{
	{
		Filter:   MessageFilterMentions,
		Label:    "mentions",
		Shortcut: "1",
		Keywords: []string{"mention", "mentions", "at"},
	},
	{
		Filter:   MessageFilterRoles,
		Label:    "roles",
		Shortcut: "2",
		Keywords: []string{"broadcaster", "moderator", "mod", "vip", "role", "roles"},
	},
	{
		Filter:   MessageFilterNotices,
		Label:    "notices",
		Shortcut: "3",
		Keywords: []string{"notice", "notices", "system", "moderation"},
	},
	{
		Filter:   MessageFilterErrors,
		Label:    "errors",
		Shortcut: "4",
		Keywords: []string{"error", "errors", "failed", "failure", "disconnect"},
	},
}

// MessageFilterForShortcutRune maps a single-key filter shortcut rune to its
// MessageFilter bit.
func MessageFilterForShortcutRune(r rune) (MessageFilter, bool) {
	for _, def := range MessageFilterDefinitions {
		if def.Shortcut == string(r) {
			return def.Filter, true
		}
	}
	return 0, false
}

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
		// Keys and values are matched case-insensitively. Only a value whose
		// key names a marker is lowercased, so the other tags of every
		// message cost no copy.
		key = strings.TrimSpace(key)
		// "twi.kind" was also matched here, against a value its only writer
		// never produced. These three remain because a caller can construct a
		// message carrying them, and the filter is meant to honour that.
		if tagKeyIs(key, "level", "severity", "twi_type") && strings.EqualFold(strings.TrimSpace(value), "error") {
			return true
		}
		if tagKeyIs(key, "msg-id", "notice-id", "system-msg") && hasErrorMarker(strings.ToLower(strings.TrimSpace(value))) {
			return true
		}
	}
	if message.Type != twitch.MessageTypeNotice && message.Type != twitch.MessageTypeSystem {
		return false
	}
	return hasErrorMarker(strings.ToLower(strings.TrimSpace(message.ID + " " + message.Text)))
}

// tagKeyIs reports whether key equals one of names, ignoring case.
func tagKeyIs(key string, names ...string) bool {
	for _, name := range names {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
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
