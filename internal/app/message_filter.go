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

func (s messageFilterSet) matches(traits messageTraits) bool {
	if !s.active() {
		return true
	}
	return traits&messageTraits(s) != 0
}

// messageTraits is the filter-relevant shape of one message, classified once
// at ingest. The bits match messageFilter so a filter set is one mask.
type messageTraits uint8

const (
	traitMentionsSelf messageTraits = 1 << iota
	traitHasRole
	traitIsNotice
	traitIsError
)

// classifyMessage reads the traits of msg. mentionTarget is a
// timeline.MentionTarget result, so a channel walk normalizes the login once.
func classifyMessage(msg twitch.ChatMessage, mentionTarget string) messageTraits {
	var traits messageTraits
	if timeline.MessageMentionsTarget(msg, mentionTarget) {
		traits |= traitMentionsSelf
	}
	if timeline.MessageHasRoleBadge(msg) {
		traits |= traitHasRole
	}
	if timeline.MessageIsSystemNotice(msg) {
		traits |= traitIsNotice
	}
	if timeline.MessageIsError(msg) {
		traits |= traitIsError
	}
	return traits
}

// noteMentionLogin classifies state against the signed-in login. A login
// change drops the retained row projection; the same login does not.
func noteMentionLogin(m *shellModel, state *channelState) {
	if state == nil {
		return
	}
	if state.timeline.syncMentionLogin(m.settings.identity.Login) {
		state.timeline.viewport.Invalidate()
	}
}
