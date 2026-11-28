package app

import (
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

// assignChatAuthorGroups joins adjacent visible messages from the same author
// into one visual group. Filters are applied before this pass, so grouping
// reflects exactly what the user can see rather than hidden history. It
// leaves groupIndex, the arrival-order number that picks the stripe, alone.
//
// Two messages share a group when chatGroupIdentityEqual matches their
// identities. continuesActiveGroup applies the same rule to predict this for
// a reveal frame.
func assignChatAuthorGroups(blocks []chatRowBlock) {
	var previous chatGroupIdentity
	for index := range blocks {
		identity := chatGroupIdentityOf(blocks[index].message)
		if index == 0 || !chatGroupIdentityEqual(identity, previous) {
			blocks[index].separatorBefore = index > 0
			if index > 0 {
				blocks[index-1].groupEnd = true
			}
		} else {
			blocks[index].continuesGroup = true
		}
		previous = identity
	}
	if len(blocks) > 0 {
		blocks[len(blocks)-1].groupEnd = true
	}
}

// chatGroupIdentity is who a message is grouped by: the first non-blank of
// author login, author ID and display name, else the message ID, else
// nobody. It is compared with chatGroupIdentityEqual, without building a key
// string, so walking a large scrollback does not allocate per message.
type chatGroupIdentity struct {
	kind  byte // 'a' = author identity, 'm' = message ID, 0 = anonymous
	value string
}

func chatGroupIdentityOf(message twitch.ChatMessage) chatGroupIdentity {
	for _, identity := range []string{message.AuthorLogin, message.AuthorID, message.DisplayName} {
		if identity = strings.TrimSpace(identity); identity != "" {
			return chatGroupIdentity{kind: 'a', value: identity}
		}
	}
	if messageID := strings.TrimSpace(message.ID); messageID != "" {
		return chatGroupIdentity{kind: 'm', value: messageID}
	}
	return chatGroupIdentity{}
}

// chatGroupIdentityEqual is the one author-grouping rule. Anonymous
// identities never match, the kind byte keeps author and message-ID values
// from matching each other, and values compare case-insensitively with
// strings.EqualFold.
func chatGroupIdentityEqual(a, b chatGroupIdentity) bool {
	return a.kind != 0 && a.kind == b.kind && strings.EqualFold(a.value, b.value)
}

// continuesActiveGroup reports whether message follows another from the same
// author at the tail of the active channel, matching what
// assignChatAuthorGroups would decide once the message is on screen. Reveal
// rows are rendered before that pass runs, so grouping has to be predicted
// here or an animating message would draw a duplicate author header.
func (m shellModel) continuesActiveGroup(message twitch.ChatMessage) bool {
	state := m.activeChannelState()
	if state == nil {
		return false
	}
	var previous twitch.ChatMessage
	switch {
	case len(state.activeOrder) > 0:
		previous = state.activeMessages[state.activeOrder[len(state.activeOrder)-1]]
	case len(state.messages) > 0:
		previous = state.messages[len(state.messages)-1]
	default:
		return false
	}
	if !m.messageVisibleForState(state, previous) {
		return false
	}
	return chatGroupIdentityEqual(chatGroupIdentityOf(previous), chatGroupIdentityOf(message))
}
