package app

import "github.com/worxbend/twi/internal/twitch"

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
	blocks := make([]chatRowBlock, 0, len(s.timeline.messages)+len(s.timeline.activeOrder))
	groups := chatGroupCounter{seq: s.timeline.headGroupSeq}
	for _, message := range s.timeline.messages {
		groupIndex := groups.next(message)
		if s.messageFilters.matches(message, mentionLogin) {
			blocks = append(blocks, chatRowBlock{message: message, groupIndex: groupIndex})
		}
	}
	for _, id := range s.timeline.activeOrder {
		message, ok := s.timeline.activeMessages[id]
		if !ok {
			continue
		}
		groupIndex := groups.next(message)
		if s.messageFilters.matches(message, mentionLogin) {
			rows, _ := s.timeline.revealQueue.FrameOf(id)
			blocks = append(blocks, chatRowBlock{
				message:    message,
				rows:       rows,
				groupIndex: groupIndex,
				animating:  true,
				revealed:   true,
			})
		}
	}
	return blocks
}
