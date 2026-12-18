package app

import (
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// styleChatRowWindow converts blocks into styled terminal rows, producing
// only the rows in [start, start+count). A negative count means "to the end".
//
// Styling a row is not free, and only a screenful is ever displayed, so the
// viewport path asks for just the window it will draw rather than styling the
// whole backlog and slicing afterwards.
func styleChatRowWindow(m shellModel, blocks []chatRowBlock, rowWidth, start, count int) []string {
	if start < 0 {
		start = 0
	}
	return walkStyledBlocks(m, blocks, rowWidth, start, count)
}

// styledBlockWindow tracks the active viewport slice while walking chat blocks,
// keeping the window check, lazy block painting, and index advance in one place.
type styledBlockWindow struct {
	rowWidth, start, count int
	phase, index           int
	rows                   []string
	block                  chatRowBlock
	colors                 blockColors
	painted                bool
}

func (w *styledBlockWindow) emit(m shellModel, gap bool, rowIndex int, row render.Row) bool {
	keep, done := widget.RowInWindow(w.index, w.start, w.count, len(w.rows))
	w.index++
	if done || !keep {
		return done
	}
	if gap {
		w.rows = append(w.rows, rowCacheOf(m).gapLine(w.rowWidth, m.theme.Surface))
		return false
	}
	if !w.painted {
		w.colors, w.painted = paintBlock(m, w.block, w.block.groupIndex, w.phase), true
	}
	w.rows = append(w.rows, styledChatLine(m, w.block, rowIndex, row, chatLineStyle{rowWidth: w.rowWidth, colors: w.colors}))
	return false
}

// emitBlock emits block's rows, after the blank gap row that separates it
// from the previous author's group when it opens a new one.
func (w *styledBlockWindow) emitBlock(m shellModel, block chatRowBlock) bool {
	w.block, w.painted = block, false
	if block.separatorBefore && w.emit(m, true, 0, render.Row{}) {
		return true
	}
	if len(block.rows) == 0 {
		return w.emit(m, false, 0, render.Row{})
	}
	for rowIndex, row := range block.rows {
		if w.emit(m, false, rowIndex, row) {
			return true
		}
	}
	return false
}

// walkStyledBlocks styles only the rows inside [start, start+count).
// Colors are derived on the first kept row of a block and reused for the
// rest of that block. Off-screen blocks do not derive them.
func walkStyledBlocks(m shellModel, blocks []chatRowBlock, rowWidth, start, count int) []string {
	capacity := count
	if capacity < 0 {
		capacity = chatRowBlockCount(blocks)
	}
	w := styledBlockWindow{
		rowWidth: rowWidth, start: start, count: count,
		phase: gradientPhase(m, railGradientSteps),
		rows:  make([]string, 0, max(capacity, 0)),
	}
	for _, block := range blocks {
		if w.emitBlock(m, block) {
			return w.rows
		}
	}
	return w.rows
}

// blockColors is one message group's card: the surface every row of the
// group is drawn on and its accent bar, computed once per group.
type blockColors struct {
	background string
	rail       string
}

// paintBlock derives the card colors of one block. An authored block's
// surface is the pane surface tinted toward the author's stable identity
// color, and its bar is that color, so one person's consecutive messages
// read as one card (see widget.CardTint). An authorless block (a notice, a system
// line) is drawn on a neutral raised card with the accent gradient bar, not
// tinted by an identity it does not have. Stripe parity alternates both
// cards. The bar of a message still arriving pulses with the shared-clock
// shimmer.
func paintBlock(m shellModel, block chatRowBlock, blockIndex, phase int) blockColors {
	colors := blockColors{background: m.theme.rails.neutralCards[blockIndex%2], rail: m.theme.rails.plain[blockIndex%railGradientSteps]}
	if authorColor := messageAuthorColor(m, blockMessage(block)); authorColor != "" {
		colors.background = cachedBlockMix(rowCacheOf(m), m.theme.Palette, authorColor, blockIndex%2 == 1)
		colors.rail = authorColor
	}
	if block.animating {
		colors.rail = m.theme.rails.seamless[(blockIndex+phase)%railGradientSteps]
	}
	return colors
}

// tooNarrowChatText is what the chat pane shows when the content column is
// narrower than render.MinimumWidth. Rows will not lay out below that, and
// painting them anyway drops every colour.
const tooNarrowChatText = "too narrow"

func tooNarrowChatRow(m shellModel, width int) string {
	return widget.BackgroundStyledLine(termtext.Fit(tooNarrowChatText, width), m.theme.Background)
}

// messageRowColored draws one row of a message on its group's card. The
// bar of a message still arriving is bold as well as pulsing.
func messageRowColored(block chatRowBlock, row render.Row, rowWidth int, colors blockColors) string {
	return widget.MessageCardRow(row, rowWidth, widget.CardColors{Bar: colors.rail, Background: colors.background}, block.animating)
}

// messageAuthorColor returns a message author's stable identity color, or ""
// for rows with no real author (notices, system placeholders) so those keep
// the neutral accent treatment instead of being tinted by a fake identity.
func messageAuthorColor(m shellModel, message twitch.ChatMessage) string {
	if !message.HasAuthor() {
		return ""
	}
	return cachedIdentityColor(rowCacheOf(m), message.AuthorKey(), m.theme.Palette)
}

func rowCacheOf(m shellModel) *chatRowCache {
	if m.channels.empty() {
		return nil
	}
	return activeChannelState(m).timeline.rowCache
}
