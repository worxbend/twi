package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

// assignChatAuthorGroups joins adjacent visible messages from the same author
// into one visual group. Filters are applied before this pass, so grouping
// reflects exactly what the user can see rather than hidden history. It
// leaves groupIndex, the arrival-order number that picks the stripe, alone.
//
// This walks the whole visible backlog on every call, so it compares
// identities directly with chatGroupIdentityEqual rather than going through
// chatAuthorGroupKey: building that key allocates a lowercased, prefixed
// string per message, which added up across a large scrollback.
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

// chatGroupIdentity is the allocation-free counterpart of chatAuthorGroupKey:
// same precedence and grouping semantics, but comparable with
// chatGroupIdentityEqual instead of string equality, so assignChatAuthorGroups
// does not have to build a key string for every message it walks.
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

// chatGroupIdentityEqual mirrors chatAuthorGroupKey equality: anonymous
// identities (blockIndex-qualified in the key form) never match, and the kind
// byte keeps the author and message-ID spaces from colliding the way the
// key's "author:"/"message:" prefixes did.
func chatGroupIdentityEqual(a, b chatGroupIdentity) bool {
	return a.kind != 0 && a.kind == b.kind && strings.EqualFold(a.value, b.value)
}

func chatAuthorGroupKey(message twitch.ChatMessage, blockIndex int) string {
	for _, identity := range []string{message.AuthorLogin, message.AuthorID, message.DisplayName} {
		if identity = strings.TrimSpace(identity); identity != "" {
			return "author:" + strings.ToLower(identity)
		}
	}
	if messageID := strings.TrimSpace(message.ID); messageID != "" {
		return "message:" + strings.ToLower(messageID)
	}
	eventID := strings.ToLower(strings.TrimSpace(message.SystemEventID))
	return fmt.Sprintf("anonymous:%s:%d", eventID, blockIndex)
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
	// The block indices only matter for anonymous messages, which never
	// group; any distinct pair of indices gives the same answer here.
	return chatAuthorGroupKey(previous, 0) == chatAuthorGroupKey(message, 1)
}
