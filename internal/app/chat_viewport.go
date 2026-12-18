package app

import (
	"slices"
	"time"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/display"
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
	filters    timeline.MessageFilterSet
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
	if v.ready && !v.dirty && v.synced == state.timeline.version {
		if v.key == key {
			return
		}
		same := v.key
		same.metaBucket = key.metaBucket
		if same == key {
			v.refreshMetaBucket(key.metaBucket)
			return
		}
	}
	v.rebuild(m, state, layout, key)
}

// refreshMetaBucket moves the settled projection to the minute newNow
// without a rebuild. A row keeps its count unless the time text it draws
// changes width, so most blocks are ruled out from the timestamp alone or
// from their cached rows, and only the rest render again.
func (v *chatViewport) refreshMetaBucket(newNow time.Time) {
	shift := render.NewMinuteShift(v.metaNow, newNow)
	v.key.metaBucket, v.metaNow = newNow, newNow
	if v.state == nil || len(v.settled) == 0 {
		return
	}
	hasAuthorMeta := v.paneOpts.Settings.RendersAuthorMeta()
	if !hasAuthorMeta && !v.paneOpts.Settings.RendersTimestamp() {
		return
	}
	grouped := display.NormalizeLayoutMode(string(v.paneOpts.Layout)) == display.LayoutGrouped
	cache := v.paneRowCache()
	messages := v.state.timeline.messages
	for i := range v.settled {
		block := &v.settled[i]
		if block.msgIndex < 0 || block.msgIndex >= len(messages) {
			v.dirty = true
			return
		}
		if grouped && block.continuesGroup {
			continue
		}
		message := &messages[block.msgIndex]
		if hasAuthorMeta && v.headerRowCountUnchanged(cache, message, block) {
			continue
		}
		if !hasAuthorMeta && !shift.TimestampWidthChanged(message.Timestamp) {
			continue
		}
		if !hasAuthorMeta && !grouped && inlineRowCountUnchanged(cache, message, block, v.paneOpts.Width, newNow) {
			continue
		}
		_, rowLen := v.renderMessage(message, block.continuesGroup)
		v.settledRows += rowLen - block.rowLen
		block.rowLen = rowLen
	}
}

// paneRowCache is the channel's row cache when its rows were rendered with
// this pane's settings, or nil.
func (v *chatViewport) paneRowCache() *chatRowCache {
	cache := v.state.timeline.rowCache
	if cache == nil || cache.settings != v.paneOpts.Settings {
		return nil
	}
	return cache
}

// cachedBlockEntry is the cached render of block's message when block
// counts its rows: the same group position, deletion, and row count.
func cachedBlockEntry(cache *chatRowCache, msg *twitch.ChatMessage, block *retainedBlock) (chatRowCacheEntry, bool) {
	if cache == nil || msg.ID == "" {
		return chatRowCacheEntry{}, false
	}
	entry, ok := cache.entries[msg.ID]
	if !ok || entry.continuesGroup != block.continuesGroup || entry.deleted != msg.Deleted || len(entry.rows) != block.rowLen {
		return chatRowCacheEntry{}, false
	}
	return entry, true
}

// inlineRowCountUnchanged reports whether an inline block's cached rows
// keep their count with the timestamp drawn at newNow.
func inlineRowCountUnchanged(cache *chatRowCache, msg *twitch.ChatMessage, block *retainedBlock, width int, newNow time.Time) bool {
	entry, ok := cachedBlockEntry(cache, msg, block)
	return ok && render.RowCountUnchangedAcrossMinute(entry.rows, width, msg.Timestamp, newNow)
}

// headerRowCountUnchanged reports whether a grouped header keeps its cached
// row count at v.metaNow. Only the header draws the clock. When its author
// text differs from the cached render only in clock labels of the same
// widths, it wraps the same, and the next View renders it if it shows.
func (v *chatViewport) headerRowCountUnchanged(cache *chatRowCache, msg *twitch.ChatMessage, block *retainedBlock) bool {
	entry, ok := cachedBlockEntry(cache, msg, block)
	if !ok {
		return false
	}
	opts := v.paneOpts
	opts.ContinuesGroup = block.continuesGroup
	opts.Meta = authorMetaAt(v.state, v.metaNow, *msg)
	return entry.meta.sameWidths(authorMetaKeyOf(*msg, opts))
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

// visibleWindow returns the blocks covering the height rows that end
// scrollOffset rows above the bottom (chatWindowStart), the offset of the
// first of those rows inside the returned blocks, and the total row count.
// The reveals in flight are collected once for both the total and the
// blocks. The pointers are valid only until the next mutation.
func (v *chatViewport) visibleWindow(height, scrollOffset int) (blocks []chatRowBlock, rel, total int) {
	if v == nil || !v.ready || v.state == nil {
		return nil, 0, 0
	}
	anim := v.collectAnimating()
	total = v.settledRows + animatingSpan(anim)
	start := chatWindowStart(total, height, scrollOffset)
	if count := min(height, total-start); count > 0 {
		blocks, rel = v.blocksCovering(start, start+count, anim, total)
	}
	return blocks, rel, total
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
	slices.Reverse(hits)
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
