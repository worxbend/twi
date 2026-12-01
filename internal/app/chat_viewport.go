package app

import (
	"time"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// viewportKey is the pane-wide input behind a retained chat projection.
// Width is the message column. params is the render settings for that width.
// filters and mention decide which messages are visible. metaBucket is the
// minute ages were measured in; a new minute can change a row's height.
type viewportKey struct {
	width      int
	params     render.Settings
	filters    messageFilterSet
	mention    string
	metaBucket time.Time
}

// retainedBlock is one visible settled message inside a chatViewport.
// It stores the message's index, not a pointer: appending to the timeline
// can move the message slice, and a block kept across Updates would dangle.
type retainedBlock struct {
	msgIndex        int
	groupIndex      int
	separatorBefore bool
	continuesGroup  bool
	rowLen          int
}

// chatViewport is one channel's retained chat projection.
//
// Building the projection walks every retained message. Doing that on each
// Update and View makes ingestion slower as the backlog grows. The viewport
// keeps the settled blocks and extends them on append and trim. A width,
// filter, display, or theme change invalidates the whole projection; the
// next read rebuilds it once. Reveal frames are not retained: a queue holds
// few of them, and their rows change on every tick, so each read measures
// them from the queue.
//
// The viewport is a pointer on the channel's timeline, like the row cache.
// Bubble Tea copies shellModel by value and Updates on one goroutine.
type chatViewport struct {
	state       *channelState
	settled     []retainedBlock
	settledRows int
	tailGroup   chatGroupCounter
	key         viewportKey
	paneOpts    render.Options
	metaNow     time.Time
	mention     string
	// synced is the timeline version this settled projection was built at.
	synced uint64
	ready  bool
	dirty  bool
}

func (v *chatViewport) Invalidate() {
	if v == nil {
		return
	}
	v.dirty = true
}

// ensure rebuilds the settled projection when the pane key or the timeline
// version no longer matches. Unchanged history returns the retained count.
func (v *chatViewport) ensure(m shellModel, state *channelState, layout shellLayout) {
	if v == nil {
		return
	}
	v.state = state
	key := viewportKeyFor(m, state, layout)
	if v.ready && !v.dirty && v.key == key && v.synced == state.timeline.version {
		return
	}
	v.rebuild(m, state, layout, key)
}

func viewportKeyFor(m shellModel, state *channelState, layout shellLayout) viewportKey {
	width := chatMessageContentWidth(m, layout)
	opts := renderOptions(m, width)
	return viewportKey{
		width:      width,
		params:     opts.Settings,
		filters:    state.messageFilters,
		mention:    m.settings.identity.Login,
		metaBucket: chatMetaNow(m),
	}
}

func (v *chatViewport) rebuild(m shellModel, state *channelState, layout shellLayout, key viewportKey) {
	v.key = key
	v.paneOpts = renderOptions(m, key.width)
	v.metaNow = key.metaBucket
	v.mention = key.mention
	v.state = state

	blocks := visibleChatRowBlocks(m, layout)
	indexes := messageIndexes(state.timeline.messages)
	settled := make([]retainedBlock, 0, len(state.timeline.messages))
	rows := 0
	for _, block := range blocks {
		if block.animating {
			break
		}
		index, ok := indexes[block.message]
		if !ok {
			v.ready = false
			v.dirty = true
			return
		}
		n := chatRowBlockRowCount(block)
		settled = append(settled, retainedBlock{
			msgIndex:        index,
			groupIndex:      block.groupIndex,
			separatorBefore: block.separatorBefore,
			continuesGroup:  block.continuesGroup,
			rowLen:          n,
		})
		rows += n
		if block.separatorBefore {
			rows++
		}
	}
	v.settled = settled
	v.settledRows = rows
	v.tailGroup = settledGroupCounter(&state.timeline)
	v.synced = state.timeline.version
	v.ready = true
	v.dirty = false
}

func messageIndexes(messages []twitch.ChatMessage) map[*twitch.ChatMessage]int {
	indexes := make(map[*twitch.ChatMessage]int, len(messages))
	for i := range messages {
		indexes[&messages[i]] = i
	}
	return indexes
}

func settledGroupCounter(t *chatTimeline) chatGroupCounter {
	groups := chatGroupCounter{seq: t.headGroupSeq}
	for i := range t.messages {
		groups.next(t.messages[i])
	}
	return groups
}

// TotalRows is the settled row count plus the reveals still in flight.
func (v *chatViewport) TotalRows() int {
	if v == nil || !v.ready {
		return 0
	}
	return v.settledRows + v.animatingRowCount()
}

// Window returns the blocks that cover the row range starting at start, and
// the offset of that range inside the returned blocks. count below zero runs
// through the end. The pointers are valid only until the next mutation.
func (v *chatViewport) Window(start, count int) ([]chatRowBlock, int) {
	if v == nil || !v.ready || v.state == nil {
		return nil, 0
	}
	anim := v.collectAnimating()
	total := v.settledRows + animatingSpan(anim)
	if start < 0 {
		start = 0
	}
	if count < 0 || start+count > total {
		count = total - start
	}
	if count <= 0 {
		return nil, 0
	}
	return v.blocksCovering(start, start+count, anim, total)
}

func (v *chatViewport) blocksCovering(start, end int, anim []animBlock, total int) ([]chatRowBlock, int) {
	nSettled := len(v.settled)
	nBlocks := nSettled + len(anim)
	hits := make([]blockHit, 0, end-start)
	cursor := total
	for i := nBlocks - 1; i >= 0; i-- {
		span := combinedSpan(i, nSettled, v.settled, anim)
		at := cursor - span
		if at >= end {
			cursor = at
			continue
		}
		if at+span <= start {
			break
		}
		hits = append(hits, blockHit{index: i, at: at})
		cursor = at
	}
	if len(hits) == 0 {
		return nil, 0
	}
	reverseHits(hits)
	blocks := make([]chatRowBlock, len(hits))
	for i, hit := range hits {
		blocks[i] = v.materialize(hit.index, nSettled, anim)
	}
	return blocks, start - hits[0].at
}

type blockHit struct {
	index int
	at    int
}

func reverseHits(hits []blockHit) {
	for left, right := 0, len(hits)-1; left < right; left, right = left+1, right-1 {
		hits[left], hits[right] = hits[right], hits[left]
	}
}

func combinedSpan(index, nSettled int, settled []retainedBlock, anim []animBlock) int {
	if index < nSettled {
		return retainedSpan(settled[index])
	}
	return animSpan(anim[index-nSettled])
}

func retainedSpan(block retainedBlock) int {
	span := block.rowLen
	if block.separatorBefore {
		span++
	}
	return span
}

func animSpan(block animBlock) int {
	span := block.rowLen
	if block.separatorBefore {
		span++
	}
	return span
}

func animatingSpan(blocks []animBlock) int {
	total := 0
	for _, block := range blocks {
		total += animSpan(block)
	}
	return total
}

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
	if !v.state.messageFilters.matches(v.state.timeline.traits[len(messages)-1]) {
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

func (v *chatViewport) animatingRowCount() int {
	if v.state == nil || len(v.state.timeline.activeOrder) == 0 {
		return 0
	}
	return animatingSpan(v.collectAnimating())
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
	var blocks []animBlock
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok {
			continue
		}
		groupIndex := groups.next(message)
		if !state.messageFilters.matches(state.timeline.activeTraits[id]) {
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
