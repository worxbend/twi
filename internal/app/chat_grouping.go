package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/timeline"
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
		identity := chatGroupIdentityOf(blockMessage(blocks[index]))
		separator, continues := visibleGroupLink(index, identity, previous)
		blocks[index].separatorBefore = separator
		blocks[index].continuesGroup = continues
		if separator && index > 0 {
			blocks[index-1].groupEnd = true
		}
		previous = identity
	}
	if len(blocks) > 0 {
		blocks[len(blocks)-1].groupEnd = true
	}
}

// visibleGroupLink is how the visible message at index joins the previous
// visible message. The first message neither continues nor opens a separator.
// chatRowCount and assignChatAuthorGroups both use it, so a separator cannot
// be counted in one path and drawn in the other.
func visibleGroupLink(index int, identity, previous chatGroupIdentity) (separatorBefore, continuesGroup bool) {
	if index == 0 || !chatGroupIdentityEqual(identity, previous) {
		return index > 0, false
	}
	return false, true
}

// chatGroupIdentity is who a message is grouped by: its AuthorKey, else the
// message ID, else nobody. It is compared with chatGroupIdentityEqual,
// without building a key string, so walking a large scrollback does not
// allocate per message.
type chatGroupIdentity struct {
	kind  byte // 'a' = author identity, 'm' = message ID, 0 = anonymous
	value string
}

func chatGroupIdentityOf(message twitch.ChatMessage) chatGroupIdentity {
	if key := message.AuthorKey(); key != "" {
		return chatGroupIdentity{kind: 'a', value: key}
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
func continuesActiveGroup(m shellModel, message twitch.ChatMessage) bool {
	state := activeChannelState(m)
	state.timeline.syncMentionLogin(m.settings.identity.Login)
	previous, ok := state.timeline.last(func(_ twitch.ChatMessage, traits timeline.MessageTraits) bool {
		return state.messageFilters.Matches(traits)
	})
	if !ok {
		return false
	}
	return chatGroupIdentityEqual(chatGroupIdentityOf(previous), chatGroupIdentityOf(message))
}
