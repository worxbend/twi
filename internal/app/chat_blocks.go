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
	message    *twitch.ChatMessage
	rows       []render.Row
	groupIndex int // chatGroupCounter number; its parity picks the stripe
	// separatorBefore marks the first message of a group after another
	// group: a blank gap row is drawn above it.
	separatorBefore bool
	// continuesGroup marks a message that follows another from the same
	// author, so Rows can omit the repeated author header or prefix.
	continuesGroup bool
	animating      bool
	// revealed marks a block whose rows are an in-progress animation frame
	// and must not be re-rendered from the message.
	revealed bool
}

// visibleChatRows returns exactly the styled rows the chat pane will draw,
// styling only the window rather than the whole backlog: the rows
// chatViewport.visibleWindow covers, without paying to style rows that are
// scrolled off screen.
func visibleChatRows(m shellModel, layout shellLayout) []string {
	height := layout.chat.contentHeight
	if height <= 0 {
		return nil
	}
	active := activeChannelState(m)
	rowWidth := chatRowWidth(layout)
	if chatContentTooNarrow(layout) {
		return []string{tooNarrowChatRow(m, rowWidth)}
	}
	if m.channels.empty() {
		return visibleRows(noChannelRows(m, rowWidth), height, active.timeline.scrollOffset)
	}

	viewport := active.ensureViewport()
	viewport.ensure(m, active, layout)
	// Mirrors visibleRows: scrollOffset counts rows hidden below the
	// viewport, so the window ends that far from the bottom.
	blocks, rel, total := viewport.visibleWindow(height, active.timeline.scrollOffset)
	if total == 0 && active.messageFilters.Active() {
		return []string{widget.BackgroundStyledLine(emptyFilterRow(m, rowWidth), m.theme.Background)}
	}
	// A backlog shorter than height ends inside the window, so height bounds both.
	return styleChatRowWindow(m, blocks, rowWidth, rel, height)
}

// chatWindowStart returns the first row of the scroll window, given the
// total row count, the height of the visible area, and how many rows are
// scrolled off the bottom. visibleRows windows plain row lists with it, and
// chatViewport.visibleWindow windows the chat backlog. visibleChatRows and
// messageAtVisibleChatRow both read that chat window, so the renderer and
// the mouse hit-tester cannot drift apart.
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
	if chatContentTooNarrow(layout) {
		return 1
	}
	if m.channels.empty() {
		return len(noChannelRows(m, chatRowWidth(layout)))
	}
	active := activeChannelState(m)
	viewport := active.ensureViewport()
	viewport.ensure(m, active, layout)
	count := viewport.TotalRows()
	if count == 0 && active.messageFilters.Active() {
		return 1
	}
	return count
}

func visibleChatRowBlocks(m shellModel, layout shellLayout) []chatRowBlock {
	active := activeChannelState(m)
	rowWidth := chatMessageContentWidth(layout)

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
		opts.Meta = authorMetaAt(active, now, blocks[index].message)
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
		total += blockSpan(chatRowBlockRowCount(block), block.separatorBefore)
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
	opts.DisableHyperlinks = !m.settings.prefs.Hyperlinks
	opts.Emotes = m.emotes.emoteNames[twitch.ChannelKey(activeChannelName(m))]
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
	return authorMetaAt(activeChannelState(m), chatMetaNow(m), &message)
}

// chatMetaNow is shellModel.now truncated to the minute, the clock shared by
// every message in one pass. With no frame tick or injected clock it is the
// last Update's minute, so Update's row count and View's rows agree. Ages
// change at minute granularity at their finest, and the row cache keys on
// the drawn text, not this clock, so a later minute misses only rows it changed.
func chatMetaNow(m shellModel) time.Time {
	return m.now().Truncate(time.Minute)
}

// authorMetaAt is authorMeta for message on state's roster at now. A nil
// message has no author.
func authorMetaAt(state *channelState, now time.Time, message *twitch.ChatMessage) render.AuthorMeta {
	if message == nil {
		return render.AuthorMeta{Now: now}
	}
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
