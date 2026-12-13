package app

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

type chatRowBlock struct {
	// message points at a settled timeline entry, or at a copy of an
	// animating map value. Nil is a block with no message. Do not keep a
	// block past the Update or View that built it: a later append can move
	// the settled slice, and the animating copy lives only as long as the
	// block slice that points at it.
	message         *twitch.ChatMessage
	rows            []render.Row
	groupIndex      int // chatGroupCounter number; its parity picks the stripe
	separatorBefore bool
	// continuesGroup marks a message that follows another from the same
	// author, so LayoutGrouped can omit the repeated author header.
	continuesGroup bool
	// groupEnd marks the last block of a group, so its last rendered row
	// draws the rail's closing corner instead of a plain bar.
	groupEnd  bool
	animating bool
	// revealed marks a block whose rows are an in-progress animation frame
	// and must not be re-rendered from the message.
	revealed bool
}

// visibleChatRows returns exactly the styled rows the chat pane will draw,
// styling only the window rather than the whole backlog. It is equivalent to
// visibleRows(chatRows(layout), height, scrollOffset) but does not pay to
// style rows that are scrolled off screen.
func visibleChatRows(m shellModel, layout shellLayout) []string {
	height := layout.chat.contentHeight
	if height <= 0 {
		return nil
	}
	active := activeChannelState(m)
	rowWidth := chatRowWidth(m, layout)
	if chatContentTooNarrow(m, layout) {
		return []string{tooNarrowChatRow(m, rowWidth)}
	}
	if m.channels.empty() {
		return visibleRows(noChannelRows(m, rowWidth), height, active.timeline.scrollOffset)
	}

	viewport := active.ensureViewport()
	if viewport == nil {
		return visibleChatRowsFromBlocks(m, layout, active, rowWidth, height)
	}
	viewport.ensure(m, active, layout)
	total := viewport.TotalRows()
	if total == 0 && active.messageFilters.Active() {
		return []string{widget.BackgroundStyledLine(emptyFilterRow(m, rowWidth), m.theme.Background)}
	}
	if total <= height {
		blocks, rel := viewport.Window(0, total)
		return styleChatRowWindow(m, blocks, rowWidth, rel, -1)
	}

	// Mirrors visibleRows: scrollOffset counts rows hidden below the
	// viewport, so the window ends that far from the bottom.
	start := chatWindowStart(total, height, active.timeline.scrollOffset)
	blocks, rel := viewport.Window(start, height)
	return styleChatRowWindow(m, blocks, rowWidth, rel, height)
}

// visibleChatRowsFromBlocks is the pre-viewport window. A channel built
// without a viewport (a bare test timeline) still has to draw.
func visibleChatRowsFromBlocks(m shellModel, layout shellLayout, active *channelState, rowWidth, height int) []string {
	blocks := visibleChatRowBlocks(m, layout)
	total := chatRowBlockCount(blocks)
	if total == 0 && active.messageFilters.Active() {
		return []string{widget.BackgroundStyledLine(emptyFilterRow(m, rowWidth), m.theme.Background)}
	}
	if total <= height {
		return styleChatRowWindow(m, blocks, rowWidth, 0, -1)
	}
	start := chatWindowStart(total, height, active.timeline.scrollOffset)
	return styleChatRowWindow(m, blocks, rowWidth, start, height)
}

// chatWindowStart returns the first row of the scroll window - the same
// window visibleChatRows styles and messageAtVisibleChatRow hit-tests -
// given the total row count, the height of the visible area, and how many
// rows are scrolled off the bottom. Both callers share it so the renderer
// and the mouse hit-tester cannot drift apart.
func chatWindowStart(total, height, scrollOffset int) int {
	if total <= height {
		return 0
	}
	offset := min(max(scrollOffset, 0), total-height)
	return max(total-offset-height, 0)
}

// chatRowCount reports how many rows chatRows would produce, without paying
// for the string styling of every row. Scroll clamping needs only the count,
// and it runs from several Update paths per arriving message.
func chatRowCount(m shellModel, layout shellLayout) int {
	if chatContentTooNarrow(m, layout) {
		return 1
	}
	if m.channels.empty() {
		return len(noChannelRows(m, chatRowWidth(m, layout)))
	}
	active := activeChannelState(m)
	var count int
	if viewport := active.ensureViewport(); viewport != nil {
		viewport.ensure(m, active, layout)
		count = viewport.TotalRows()
	} else {
		count = countVisibleChatRows(m, active, chatMessageContentWidth(m, layout))
	}
	if count == 0 && active.messageFilters.Active() {
		return 1
	}
	return count
}

// countVisibleChatRows walks the same visible messages and separator rule as
// visibleChatRowBlocks. It reads row lengths from the cache instead of
// building a block per message. TestChatRowCountMatchesChatRows pins the two.
func countVisibleChatRows(m shellModel, active *channelState, contentWidth int) int {
	if active == nil {
		return 0
	}
	counter := chatRowCounter{
		inputs: settledRowInputs{
			cache:    active.timeline.rowCache,
			active:   active,
			now:      chatMetaNow(m),
			paneOpts: renderOptions(m, contentWidth),
		},
	}
	active.timeline.syncMentionLogin(m.settings.identity.Login)
	if len(active.timeline.traits) != len(active.timeline.messages) {
		active.timeline.reclassify()
	}
	for index := range active.timeline.messages {
		message := &active.timeline.messages[index]
		if !active.messageFilters.Matches(active.timeline.traits[index]) {
			continue
		}
		counter.addSettled(message)
	}
	for _, id := range active.timeline.activeOrder {
		message, ok := active.timeline.activeMessages[id]
		if !ok || !active.messageFilters.Matches(active.timeline.activeTraits[id]) {
			continue
		}
		var rows []render.Row
		if active.timeline.revealQueue != nil {
			rows, _ = active.timeline.revealQueue.FrameOf(id)
		}
		counter.addRevealed(&message, rows)
	}
	return counter.total
}

// settledRowInputs is the pane-wide render context shared by every settled
// message in one count. Now and the channel are resolved once, not per row.
type settledRowInputs struct {
	cache    *chatRowCache
	active   *channelState
	now      time.Time
	paneOpts render.Options
}

// chatRowCounter is the separator-and-length walk for one count.
type chatRowCounter struct {
	inputs   settledRowInputs
	total    int
	index    int
	previous chatGroupIdentity
}

func (c *chatRowCounter) addSettled(message *twitch.ChatMessage) {
	identity := chatGroupIdentityOf(*message)
	_, continues := visibleGroupLink(c.index, identity, c.previous)
	c.commit(identity, settledRowLen(c.inputs, message, continues))
}

func (c *chatRowCounter) addRevealed(message *twitch.ChatMessage, rows []render.Row) {
	n := len(rows)
	if n == 0 {
		n = 1
	}
	c.commit(chatGroupIdentityOf(*message), n)
}

func (c *chatRowCounter) commit(identity chatGroupIdentity, rowLen int) {
	if separator, _ := visibleGroupLink(c.index, identity, c.previous); separator {
		c.total++
	}
	c.total += rowLen
	c.previous = identity
	c.index++
}

func settledRowLen(inputs settledRowInputs, message *twitch.ChatMessage, continues bool) int {
	opts := inputs.paneOpts
	opts.ContinuesGroup = continues
	opts.Meta = authorMetaAt(inputs.active, inputs.now, *message)
	n := len(cachedMessageRows(inputs.cache, message, opts))
	if n == 0 {
		return 1
	}
	return n
}

func visibleChatRowBlocks(m shellModel, layout shellLayout) []chatRowBlock {
	active := activeChannelState(m)
	rowWidth := chatMessageContentWidth(m, layout)

	blocks := active.visibleMessageBlocks(m.settings.identity.Login)
	assignChatAuthorGroups(blocks)
	// Rendering happens after grouping because LayoutGrouped needs to know
	// whether a message continues the previous author's block. Reveal frames
	// are already-rendered partial rows, so they are left as-is.
	now := chatMetaNow(m)
	paneOpts := renderOptions(m, rowWidth)
	for index := range blocks {
		if blocks[index].revealed {
			continue
		}
		opts := paneOpts
		opts.ContinuesGroup = blocks[index].continuesGroup
		opts.Meta = authorMetaAt(active, now, blockMessage(blocks[index]))
		blocks[index].rows = cachedMessageRows(active.timeline.rowCache, blocks[index].message, opts)
	}
	return blocks
}

func blockMessage(block chatRowBlock) twitch.ChatMessage {
	if block.message == nil {
		return twitch.ChatMessage{}
	}
	return *block.message
}

// cachedMessageRows returns cached rows, rendering only on a miss so a hit
// does not allocate a closure over the message.
func cachedMessageRows(cache *chatRowCache, message *twitch.ChatMessage, opts render.Options) []render.Row {
	if message == nil {
		message = &twitch.ChatMessage{}
	}
	if rows, ok := cache.lookup(*message, opts); ok {
		return rows
	}
	return cache.rows(*message, opts, func() []render.Row {
		return renderRows(*message, opts)
	})
}

func chatRowBlockCount(blocks []chatRowBlock) int {
	total := 0
	for _, block := range blocks {
		if block.separatorBefore {
			total++
		}
		total += chatRowBlockRowCount(block)
	}
	return total
}

func chatRowBlockRowCount(block chatRowBlock) int {
	if len(block.rows) == 0 {
		return 1
	}
	return len(block.rows)
}

func renderOptions(m shellModel, width int) render.Options {
	opts := render.DefaultOptions(width)
	opts.Palette = m.theme.Palette
	opts.Assets = render.FallbackAssetOptions()
	opts.Assets.ShowAvatars = m.showAvatars
	opts.Layout = m.display.messageLayout
	opts.Badges = m.display.badgeMode
	opts.HighlightEmotes = m.display.highlightEmotes
	opts.FullUsername = m.display.fullUsername
	return opts
}

// messageRenderOptions returns render options for one message, adding the
// per-message context Rows cannot infer: whether it continues the previous
// author's group, and what twi knows about the author.
func messageRenderOptions(m shellModel, width int, message twitch.ChatMessage, continuesGroup bool) render.Options {
	opts := renderOptions(m, width)
	opts.ContinuesGroup = continuesGroup
	opts.Meta = authorMeta(m, message)
	return opts
}

// authorMeta resolves roster context for a message's author. An author twi
// has never recorded yields an AuthorMeta with no claims. Now is still set,
// since render.timestampText needs it for every message's relative/absolute
// timestamp decision, not just ones with roster context to show.
func authorMeta(m shellModel, message twitch.ChatMessage) render.AuthorMeta {
	return authorMetaAt(activeChannelState(m), chatMetaNow(m), message)
}

// chatMetaNow is the clock shared by every message in one pass.
//
// Truncated to the minute because rendered ages change at minute granularity
// at their finest. The row cache keys on that rendered text, not on this
// clock, so a later minute misses only rows whose text changed.
//
// The frame clock has not ticked when the result would otherwise be zero:
// animation is off, or this is the first frame. Use the injected clock, then
// the wall clock, so that window still has a time to measure ages from.
func chatMetaNow(m shellModel) time.Time {
	now := metricsNow(m)
	if now.IsZero() {
		if m.channels != nil && m.channels.clock != nil {
			now = m.channels.clock.Now()
		}
		if now.IsZero() {
			now = time.Now()
		}
	}
	return now.Truncate(time.Minute)
}

func authorMetaAt(state *channelState, now time.Time, message twitch.ChatMessage) render.AuthorMeta {
	login := message.AuthorLogin
	if strings.TrimSpace(login) == "" {
		login = message.DisplayName
	}
	entry, ok := state.roster.Lookup(login)
	if !ok {
		return render.AuthorMeta{Now: now}
	}
	return render.AuthorMeta{
		Role:             entry.RoleLabel(),
		SubscribedMonths: entry.SubscribedMonths,
		FollowsSince:     entry.FollowsSince,
		FollowKnown:      entry.FollowKnown,
		FirstSeen:        entry.FirstSeen,
		Now:              now,
	}
}
