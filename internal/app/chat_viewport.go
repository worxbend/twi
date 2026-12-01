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
