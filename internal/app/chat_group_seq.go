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
	blocks := make([]chatRowBlock, 0, len(s.messages)+len(s.activeOrder))
	groups := chatGroupCounter{seq: s.headGroupSeq}
	for _, message := range s.messages {
		groupIndex := groups.next(message)
		if s.messageFilters.matches(message, mentionLogin) {
			blocks = append(blocks, chatRowBlock{message: message, groupIndex: groupIndex})
		}
	}
	frames := s.revealQueue.Frames()
	for _, id := range s.activeOrder {
		message, ok := s.activeMessages[id]
		if !ok {
			continue
		}
		groupIndex := groups.next(message)
		if s.messageFilters.matches(message, mentionLogin) {
			blocks = append(blocks, chatRowBlock{
				message:    message,
				rows:       frames[id],
				groupIndex: groupIndex,
				animating:  true,
				revealed:   true,
			})
		}
	}
	return blocks
}

// forgetHead drops the per-message bookkeeping of messages[:drop] before the
// caller removes them: their local-echo marks, and the head group number,
// which moves on to the group of messages[drop] so it keeps its stripe.
func (s *channelState) forgetHead(drop int) {
	for _, message := range s.messages[:drop] {
		delete(s.localEchoes, message.ID)
	}
	if drop <= 0 || drop >= len(s.messages) {
		return
	}
	groups := chatGroupCounter{seq: s.headGroupSeq}
	for _, message := range s.messages[:drop+1] {
		s.headGroupSeq = groups.next(message)
	}
}

// removeMessageAt deletes messages[index] in place. Removing the head goes
// through forgetHead, as a trim of one message would.
func (s *channelState) removeMessageAt(index int) {
	if index == 0 {
		s.forgetHead(1)
	}
	copy(s.messages[index:], s.messages[index+1:])
	s.messages = s.messages[:len(s.messages)-1]
}
