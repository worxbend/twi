package app

import (
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// chatGroupCounter numbers author groups in arrival order: a message starts a
// new group unless chatGroupIdentityEqual matches it to the message before.
// A group's number, and so its stripe, then depends only on the messages
// that arrived before it, not on how many of them are still retained or
// visible (PERF-013).
type chatGroupCounter struct {
	seq      int
	previous chatGroupIdentity
	started  bool
}

// next returns the group number of message, which must be the message that
// arrived right after the one passed to the previous call.
func (c *chatGroupCounter) next(message twitch.ChatMessage) int {
	identity := chatGroupIdentityOf(message)
	if c.started && !chatGroupIdentityEqual(identity, c.previous) {
		c.seq++
	}
	c.started = true
	c.previous = identity
	return c.seq
}

// visibleMessageBlocks lists the messages that pass the channel's filters,
// settled history first and then the reveals still animating in, each
// numbered by chatGroupCounter. Hidden messages are numbered too, so
// turning a filter on does not renumber the groups that stay visible.
func (s *channelState) visibleMessageBlocks(mentionLogin string) []chatRowBlock {
	s.timeline.syncMentionLogin(mentionLogin)
	blocks := make([]chatRowBlock, 0, len(s.timeline.messages)+len(s.timeline.activeOrder))
	groups := chatGroupCounter{seq: s.timeline.headGroupSeq}
	for index := range s.timeline.messages {
		message := &s.timeline.messages[index]
		groupIndex := groups.next(*message)
		if s.messageFilters.Matches(s.timeline.traits[index]) {
			blocks = append(blocks, chatRowBlock{message: message, groupIndex: groupIndex})
		}
	}
	return appendAnimatingBlocks(blocks, &groups, s)
}

// animatingCopy is the addressable copy of one reveal. Map values are not
// addressable, so the copies live in one slice and the blocks point into it.
type animatingCopy struct {
	message    twitch.ChatMessage
	rows       []render.Row
	groupIndex int
}

func appendAnimatingBlocks(blocks []chatRowBlock, groups *chatGroupCounter, state *channelState) []chatRowBlock {
	if len(state.timeline.activeOrder) == 0 {
		return blocks
	}
	pending := make([]animatingCopy, 0, len(state.timeline.activeOrder))
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok {
			continue
		}
		groupIndex := groups.next(message)
		if !state.messageFilters.Matches(state.timeline.activeTraits[id]) {
			continue
		}
		// A state built without newState has no queue; the viewport's own
		// walks (collectAnimating, animatingRowCount) treat that as no frame.
		var rows []render.Row
		if state.timeline.revealQueue != nil {
			rows, _ = state.timeline.revealQueue.FrameOf(id)
		}
		pending = append(pending, animatingCopy{message: message, rows: rows, groupIndex: groupIndex})
	}
	for index := range pending {
		blocks = append(blocks, chatRowBlock{
			message:    &pending[index].message,
			rows:       pending[index].rows,
			groupIndex: pending[index].groupIndex,
			animating:  true,
			revealed:   true,
		})
	}
	return blocks
}
