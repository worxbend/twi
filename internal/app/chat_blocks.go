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
func visibleChatRows(m shellModel, layout shellLayout) []string {
	height := layout.chat.contentHeight
	if height <= 0 {
		return nil
	}
	active := activeChannelState(m)
	rowWidth := chatRowWidth(m, layout)
	if m.channels.empty() {
		return visibleRows(noChannelRows(m, rowWidth), height, active.timeline.scrollOffset)
	}

	blocks := visibleChatRowBlocks(m, layout)
	total := chatRowBlockCount(blocks)
	if total == 0 && active.messageFilters.active() {
		return []string{backgroundStyledLine(emptyFilterRow(m, rowWidth), m.theme.Background)}
	}
	if total <= height {
		return styleChatRowWindow(m, blocks, rowWidth, 0, -1)
	}

	// Mirrors visibleRows: scrollOffset counts rows hidden below the
	// viewport, so the window ends that far from the bottom.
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
	offset := min(clampMin(scrollOffset, 0), total-height)
	return clampMin(total-offset-height, 0)
}

// chatRowCount reports how many rows chatRows would produce, without paying
// for the string styling of every row. Scroll clamping needs only the count,
// and it runs from several Update paths per arriving message.
func chatRowCount(m shellModel, layout shellLayout) int {
	if m.channels.empty() {
		return len(noChannelRows(m, chatRowWidth(m, layout)))
	}
	blocks := visibleChatRowBlocks(m, layout)
	count := chatRowBlockCount(blocks)
	if count == 0 && activeChannelState(m).messageFilters.active() {
		return 1
	}
	return count
}

func visibleChatRowBlocks(m shellModel, layout shellLayout) []chatRowBlock {
	active := activeChannelState(m)
	rowWidth := chatMessageContentWidth(m, layout)

	blocks := active.visibleMessageBlocks(m.settings.identity.Login)
	assignChatAuthorGroups(blocks)
	// Rendering happens after grouping because LayoutGrouped needs to know
	// whether a message continues the previous author's block. Reveal frames
	// are already-rendered partial rows, so they are left as-is.
	paneOpts := renderOptions(m, rowWidth)
	for index := range blocks {
		if blocks[index].revealed {
			continue
		}
		message := blocks[index].message
		opts := paneOpts
		opts.ContinuesGroup = blocks[index].continuesGroup
		opts.Meta = authorMeta(m, message)
		blocks[index].rows = m.rowCache.rows(message, opts, func() []render.Row {
			return render.Rows(message, opts)
		})
	}
	return blocks
}

func messageVisibleForState(m shellModel, state *channelState, message twitch.ChatMessage) bool {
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

func renderOptions(m shellModel, width int) render.Options {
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
func messageRenderOptions(m shellModel, width int, message twitch.ChatMessage, continuesGroup bool) render.Options {
	opts := renderOptions(m, width)
	opts.ContinuesGroup = continuesGroup
	opts.Meta = authorMeta(m, message)
	return opts
}

// authorMeta resolves roster context for a message's author. An author twi
// has never recorded yields an AuthorMeta with no claims - Now is still set,
// since render.timestampText needs it for every message's relative/absolute
// timestamp decision, not just ones with roster context to show.
func authorMeta(m shellModel, message twitch.ChatMessage) render.AuthorMeta {
	// Truncated to the minute because render.humanizeDuration is
	// minute-granular at its finest: a raw clock would produce identical
	// output while changing on every frame, which defeats row caching for
	// every message twi renders.
	now := metricsNow(m)
	if now.IsZero() {
		// The frame clock has not ticked: animation is off, or this is the
		// first frame. Without a time, the cached rows would keep the
		// relative timestamps they were first drawn with.
		now = time.Now()
	}
	now = now.Truncate(time.Minute)
	state := activeChannelState(m)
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
