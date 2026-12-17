package app

import (
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

func (v *chatViewport) materialize(index, nSettled int, anim []animBlock) chatRowBlock {
	groupEnd := v.groupEnds(index, nSettled, anim)
	if index < nSettled {
		return v.materializeSettled(v.settled[index], groupEnd)
	}
	return materializeAnimating(&anim[index-nSettled], groupEnd)
}

func (v *chatViewport) groupEnds(index, nSettled int, anim []animBlock) bool {
	next := index + 1
	if next >= nSettled+len(anim) {
		return true
	}
	if next < nSettled {
		return v.settled[next].separatorBefore
	}
	return anim[next-nSettled].separatorBefore
}

func (v *chatViewport) materializeSettled(block retainedBlock, groupEnd bool) chatRowBlock {
	message := &v.state.timeline.messages[block.msgIndex]
	rows, _ := v.renderMessage(message, block.continuesGroup)
	return chatRowBlock{
		message:         message,
		rows:            rows,
		groupIndex:      block.groupIndex,
		separatorBefore: block.separatorBefore,
		continuesGroup:  block.continuesGroup,
		groupEnd:        groupEnd,
	}
}

func materializeAnimating(block *animBlock, groupEnd bool) chatRowBlock {
	return chatRowBlock{
		message:         &block.message,
		rows:            block.rows,
		groupIndex:      block.groupIndex,
		separatorBefore: block.separatorBefore,
		continuesGroup:  block.continuesGroup,
		groupEnd:        groupEnd,
		animating:       true,
		revealed:        true,
	}
}

// Append extends the settled projection by the message just appended to the
// timeline. The message must be the current tail. A hidden message still
// advances the group counter, matching visibleMessageBlocks.
func (v *chatViewport) Append(message *twitch.ChatMessage) {
	if v == nil || message == nil || !v.ready || v.dirty || v.state == nil {
		return
	}
	messages := v.state.timeline.messages
	if len(messages) == 0 || &messages[len(messages)-1] != message {
		v.dirty = true
		return
	}
	groupIndex := v.tailGroup.next(*message)
	if !v.state.messageFilters.Matches(v.state.timeline.traits[len(messages)-1]) {
		return
	}
	separator := false
	continues := false
	if n := len(v.settled); n > 0 {
		previous := messages[v.settled[n-1].msgIndex]
		separator, continues = visibleGroupLink(n, chatGroupIdentityOf(*message), chatGroupIdentityOf(previous))
		if separator {
			v.settledRows++
		}
	}
	_, rowLen := v.renderMessage(message, continues)
	v.settled = append(v.settled, retainedBlock{
		msgIndex:        len(messages) - 1,
		groupIndex:      groupIndex,
		separatorBefore: separator,
		continuesGroup:  continues,
		rowLen:          rowLen,
	})
	v.settledRows += rowLen
}

// TrimHead drops settled blocks for the n oldest timeline messages and fixes
// the new head. A message that continued a dropped group becomes a group
// start, which can add its author header back.
func (v *chatViewport) TrimHead(n int) {
	if v == nil || n <= 0 {
		return
	}
	if !v.ready || v.dirty || v.state == nil {
		v.dirty = true
		return
	}
	kept := v.settled[:0]
	for _, block := range v.settled {
		if block.msgIndex < n {
			v.settledRows -= retainedSpan(block)
			continue
		}
		block.msgIndex -= n
		kept = append(kept, block)
	}
	v.settled = kept
	if len(v.settled) == 0 {
		return
	}
	v.fixNewHead()
}

func (v *chatViewport) fixNewHead() {
	head := &v.settled[0]
	messages := v.state.timeline.messages
	if head.msgIndex < 0 || head.msgIndex >= len(messages) {
		v.dirty = true
		return
	}
	if head.separatorBefore {
		head.separatorBefore = false
		v.settledRows--
	}
	if !head.continuesGroup {
		return
	}
	head.continuesGroup = false
	_, rowLen := v.renderMessage(&messages[head.msgIndex], false)
	v.settledRows += rowLen - head.rowLen
	head.rowLen = rowLen
}

// MarkChanged re-renders the settled messages whose ids changed in place,
// such as a moderator delete. Ids the projection does not hold are reveals
// still in flight; those rows come from the queue.
func (v *chatViewport) MarkChanged(ids ...string) {
	if v == nil || !v.ready || v.dirty || v.state == nil || len(ids) == 0 {
		return
	}
	want := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id != "" {
			want[id] = struct{}{}
		}
	}
	messages := v.state.timeline.messages
	for i := range v.settled {
		block := &v.settled[i]
		if block.msgIndex < 0 || block.msgIndex >= len(messages) {
			v.dirty = true
			return
		}
		message := &messages[block.msgIndex]
		if _, ok := want[message.ID]; !ok {
			continue
		}
		_, rowLen := v.renderMessage(message, block.continuesGroup)
		v.settledRows += rowLen - block.rowLen
		block.rowLen = rowLen
	}
}

func (v *chatViewport) renderMessage(message *twitch.ChatMessage, continues bool) ([]render.Row, int) {
	opts := v.paneOpts
	opts.ContinuesGroup = continues
	opts.Meta = authorMetaAt(v.state, v.metaNow, *message)
	rows := cachedMessageRows(v.state.timeline.rowCache, message, opts)
	if len(rows) == 0 {
		return rows, 1
	}
	return rows, len(rows)
}

// animatingRowCount is animatingSpan(v.collectAnimating()) without building
// the blocks: it walks the reveals for their separators and frame heights.
func (v *chatViewport) animatingRowCount() int {
	state := v.state
	if state == nil || len(state.timeline.activeOrder) == 0 {
		return 0
	}
	previous, havePrevious := v.lastSettledIdentity()
	total := 0
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok || !state.messageFilters.Matches(state.timeline.activeTraits[id]) {
			continue
		}
		identity := chatGroupIdentityOf(message)
		if separator, _ := visibleGroupLink(1, identity, previous); havePrevious && separator {
			total++
		}
		var rows []render.Row
		if state.timeline.revealQueue != nil {
			rows, _ = state.timeline.revealQueue.FrameOf(id)
		}
		total += max(len(rows), 1)
		previous, havePrevious = identity, true
	}
	return total
}

type animBlock struct {
	message         twitch.ChatMessage
	rows            []render.Row
	groupIndex      int
	separatorBefore bool
	continuesGroup  bool
	rowLen          int
}

func (v *chatViewport) collectAnimating() []animBlock {
	state := v.state
	if state == nil || len(state.timeline.activeOrder) == 0 {
		return nil
	}
	groups := v.tailGroup
	previous, havePrevious := v.lastSettledIdentity()
	blocks := make([]animBlock, 0, len(state.timeline.activeOrder))
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok {
			continue
		}
		groupIndex := groups.next(message)
		if !state.messageFilters.Matches(state.timeline.activeTraits[id]) {
			continue
		}
		identity := chatGroupIdentityOf(message)
		separator := false
		continues := false
		if havePrevious {
			separator, continues = visibleGroupLink(1, identity, previous)
		}
		var rows []render.Row
		if state.timeline.revealQueue != nil {
			rows, _ = state.timeline.revealQueue.FrameOf(id)
		}
		rowLen := len(rows)
		if rowLen == 0 {
			rowLen = 1
		}
		blocks = append(blocks, animBlock{
			message:         message,
			rows:            rows,
			groupIndex:      groupIndex,
			separatorBefore: separator,
			continuesGroup:  continues,
			rowLen:          rowLen,
		})
		previous = identity
		havePrevious = true
	}
	return blocks
}

func (v *chatViewport) lastSettledIdentity() (chatGroupIdentity, bool) {
	if len(v.settled) == 0 || v.state == nil {
		return chatGroupIdentity{}, false
	}
	index := v.settled[len(v.settled)-1].msgIndex
	messages := v.state.timeline.messages
	if index < 0 || index >= len(messages) {
		return chatGroupIdentity{}, false
	}
	return chatGroupIdentityOf(messages[index]), true
}

func (v *chatViewport) cleared(t *chatTimeline) {
	v.settled = nil
	v.settledRows = 0
	v.tailGroup = chatGroupCounter{seq: t.headGroupSeq}
	if !v.ready {
		v.dirty = true
		return
	}
	v.dirty = false
	v.synced = t.version
}

func (v *chatViewport) noteSynced(version uint64) {
	if v == nil || !v.ready || v.dirty {
		return
	}
	v.synced = version
}

func invalidateChatViewports(m *shellModel) {
	if m == nil || m.channels == nil {
		return
	}
	for _, state := range m.channels.states {
		state.timeline.viewport.Invalidate()
	}
	if m.channels.placeholder != nil {
		m.channels.placeholder.timeline.viewport.Invalidate()
	}
}
