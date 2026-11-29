package app

import (
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/twitch"
)

type messageFilter uint8

const (
	messageFilterMentions messageFilter = 1 << iota
	messageFilterRoles
	messageFilterNotices
	messageFilterErrors
)

type messageFilterSet uint8

func (s messageFilterSet) active() bool {
	return s != 0
}

func (s messageFilterSet) enabled(filter messageFilter) bool {
	return s&messageFilterSet(filter) != 0
}

func (s *messageFilterSet) toggle(filter messageFilter) {
	if s.enabled(filter) {
		*s &^= messageFilterSet(filter)
		return
	}
	*s |= messageFilterSet(filter)
}

func (s *messageFilterSet) reset() {
	*s = 0
}

func (s messageFilterSet) matches(message twitch.ChatMessage, mentionLogin string) bool {
	if !s.active() {
		return true
	}
	for _, def := range messageFilterDefinitions {
		if s.enabled(def.filter) && messageMatchesFilter(message, def.filter, mentionLogin) {
			return true
		}
	}
	return false
}

func messageMatchesFilter(message twitch.ChatMessage, filter messageFilter, mentionLogin string) bool {
	switch filter {
	case messageFilterMentions:
		return timeline.MessageMentionsLogin(message, mentionLogin)
	case messageFilterRoles:
		return timeline.MessageHasRoleBadge(message)
	case messageFilterNotices:
		return timeline.MessageIsSystemNotice(message)
	case messageFilterErrors:
		return timeline.MessageIsError(message)
	default:
		return false
	}
}
