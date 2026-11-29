package app

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

type chatRowBlock struct {
	message         twitch.ChatMessage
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
func (m shellModel) visibleChatRows(layout shellLayout) []string {
	height := layout.chat.contentHeight
	if height <= 0 {
		return nil
	}
	active := m.activeChannelState()
	rowWidth := m.chatRowWidth(layout)
	if m.channels.empty() {
		return visibleRows(m.noChannelRows(rowWidth), height, active.timeline.scrollOffset)
	}

	blocks := m.visibleChatRowBlocks(layout)
	total := chatRowBlockCount(blocks)
	if total == 0 && active.messageFilters.active() {
		return []string{backgroundStyledLine(m.emptyFilterRow(rowWidth), m.theme.Background)}
	}
	if total <= height {
		return m.styleChatRowWindow(blocks, rowWidth, 0, -1)
	}

	// Mirrors visibleRows: scrollOffset counts rows hidden below the
	// viewport, so the window ends that far from the bottom.
	start := chatWindowStart(total, height, active.timeline.scrollOffset)
	return m.styleChatRowWindow(blocks, rowWidth, start, height)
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
	offset := min(clampMin(scrollOffset, 0), total-height)
	return clampMin(total-offset-height, 0)
}

// chatRowCount reports how many rows chatRows would produce, without paying
// for the string styling of every row. Scroll clamping needs only the count,
// and it runs from several Update paths per arriving message.
func (m shellModel) chatRowCount(layout shellLayout) int {
	if m.channels.empty() {
		return len(m.noChannelRows(m.chatRowWidth(layout)))
	}
	blocks := m.visibleChatRowBlocks(layout)
	count := chatRowBlockCount(blocks)
	if count == 0 && m.activeChannelState().messageFilters.active() {
		return 1
	}
	return count
}

func (m shellModel) visibleChatRowBlocks(layout shellLayout) []chatRowBlock {
	active := m.activeChannelState()
	rowWidth := m.chatMessageContentWidth(layout)

	blocks := active.visibleMessageBlocks(m.settings.identity.Login)
	assignChatAuthorGroups(blocks)
	// Rendering happens after grouping because LayoutGrouped needs to know
	// whether a message continues the previous author's block. Reveal frames
	// are already-rendered partial rows, so they are left as-is.
	params := m.chatRenderParams(rowWidth)
	for index := range blocks {
		if blocks[index].revealed {
			continue
		}
		message := blocks[index].message
		continuesGroup := blocks[index].continuesGroup
		meta := m.authorMeta(message)
		blocks[index].rows = m.rowCache.rows(message, continuesGroup, meta, params, func() []render.Row {
			opts := m.renderOptions(rowWidth)
			opts.ContinuesGroup = continuesGroup
			opts.Meta = meta
			return render.Rows(message, opts)
		})
	}
	return blocks
}

// chatRenderParams mirrors the non-message inputs of renderOptions so the row
// cache can detect a change that invalidates every cached message.
func (m shellModel) chatRenderParams(width int) chatRenderParams {
	opts := m.renderOptions(width)
	return chatRenderParams{
		width:        opts.Width,
		layout:       opts.Layout,
		badges:       opts.Badges,
		highlight:    opts.HighlightEmotes,
		fullUsername: opts.FullUsername,
		showAvatars:  opts.Assets.ShowAvatars,
		palette:      opts.Palette,
	}
}

func (m shellModel) messageVisibleForState(state *channelState, message twitch.ChatMessage) bool {
	if state == nil {
		return true
	}
	return state.messageFilters.matches(message, m.settings.identity.Login)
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

func (m shellModel) renderOptions(width int) render.Options {
	opts := render.DefaultOptions(width)
	opts.Palette = m.theme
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
func (m shellModel) messageRenderOptions(width int, message twitch.ChatMessage, continuesGroup bool) render.Options {
	opts := m.renderOptions(width)
	opts.ContinuesGroup = continuesGroup
	opts.Meta = m.authorMeta(message)
	return opts
}

// authorMeta resolves roster context for a message's author. An author twi
// has never recorded yields an AuthorMeta with no claims - Now is still set,
// since render.timestampText needs it for every message's relative/absolute
// timestamp decision, not just ones with roster context to show.
func (m shellModel) authorMeta(message twitch.ChatMessage) render.AuthorMeta {
	// Truncated to the minute because render.humanizeDuration is
	// minute-granular at its finest: a raw clock would produce identical
	// output while changing on every frame, which defeats row caching for
	// every message twi renders.
	now := m.metricsNow().Truncate(time.Minute)
	state := m.activeChannelState()
	if state == nil {
		return render.AuthorMeta{Now: now}
	}
	login := message.AuthorLogin
	if strings.TrimSpace(login) == "" {
		login = message.DisplayName
	}
	entry, ok := state.roster.lookup(login)
	if !ok {
		return render.AuthorMeta{Now: now}
	}
	return render.AuthorMeta{
		Role:             entry.roleLabel(),
		SubscribedMonths: entry.SubscribedMonths,
		FollowsSince:     entry.FollowsSince,
		FollowKnown:      entry.FollowKnown,
		FirstSeen:        entry.FirstSeen,
		Now:              now,
	}
}
