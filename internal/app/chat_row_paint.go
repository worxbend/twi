package app

import (
	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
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
	muted                  string
	rows                   []string
	block                  chatRowBlock
	colors                 blockColors
	painted                bool
}

func (w *styledBlockWindow) emit(m shellModel, separator bool, rowIndex int, row render.Row) bool {
	keep, done := widget.RowInWindow(w.index, w.start, w.count, len(w.rows))
	w.index++
	if done || !keep {
		return done
	}
	if !w.painted {
		w.colors, w.painted = paintBlock(m, w.block, w.block.groupIndex, w.phase), true
	}
	if separator {
		w.rows = append(w.rows, messageGroupSeparatorColored(m, w.block, w.colors, w.rowWidth))
	} else {
		w.rows = append(w.rows, styledChatLine(m, w.block, rowIndex, row, chatLineStyle{rowWidth: w.rowWidth, colors: w.colors, muted: w.muted}))
	}
	return false
}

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
		phase: gradientPhase(m, railGradientSteps), muted: m.theme.Muted,
		rows: make([]string, 0, max(capacity, 0)),
	}
	for _, block := range blocks {
		if w.emitBlock(m, block) {
			return w.rows
		}
	}
	return w.rows
}

// blockColors is the author tint for one message group, computed once and
// shared by that group's header and every visible row.
type blockColors struct {
	background  string
	rail        string
	authorColor string
	muted       string
}

func paintBlock(m shellModel, block chatRowBlock, blockIndex, phase int) blockColors {
	authorColor := messageAuthorColor(m, blockMessage(block))
	if authorColor == "" {
		return blockColors{background: groupBackground(m, blockIndex, ""), rail: railColor(m, block, blockIndex, "", phase)}
	}
	mixed := cachedBlockMix(rowCacheOf(m), m.theme.Palette, authorColor, blockIndex%2 == 1)
	rail := mixed.rail
	if block.animating {
		rail = m.theme.rails.seamless[(blockIndex+phase)%railGradientSteps]
	}
	return blockColors{background: mixed.background, rail: rail, authorColor: authorColor}
}

// tooNarrowChatText is what the chat pane shows when the content column is
// narrower than render.MinimumWidth. Rows will not lay out below that, and
// painting them anyway drops every colour.
const tooNarrowChatText = "too narrow"

func tooNarrowChatRow(m shellModel, width int) string {
	return widget.BackgroundStyledLine(termtext.Fit(tooNarrowChatText, width), m.theme.Background)
}

func (m shellModel) messageRowString(block chatRowBlock, blockIndex, rowIndex int, row render.Row, rowWidth int) string {
	colors := paintBlock(m, block, blockIndex, gradientPhase(m, railGradientSteps))
	colors.muted = m.theme.Muted
	return messageRowColored(block, rowIndex, row, rowWidth, colors)
}

func messageRowColored(block chatRowBlock, rowIndex int, row render.Row, rowWidth int, colors blockColors) string {
	gutterWidth := widget.MessageGutterWidth(rowWidth)
	background := colors.background
	contentWidth := max(rowWidth-gutterWidth, 1)
	content := widget.TerminalRowString(row, contentWidth, background)
	if gutterWidth == 0 {
		return content
	}

	glyph := railGlyph(block, rowIndex, chatRowBlockRowCount(block))
	rail := lipgloss.NewStyle().Foreground(lipgloss.Color(colors.rail)).Background(lipgloss.Color(background)).Bold(block.animating).Render(glyph + " ")
	if gutterWidth == 2 {
		return rail + content
	}
	icon := "  "
	if rowIndex == 0 {
		icon = "✉ "
	}
	iconColor := colors.rail
	if !block.animating {
		iconColor = colors.muted
	}
	return rail + lipgloss.NewStyle().Foreground(lipgloss.Color(iconColor)).Background(lipgloss.Color(background)).Bold(block.animating).Render(icon) + content
}

// messageGroupTint is how far a message group's surface is pulled toward its
// author's identity color. It is small on purpose: the tint has to stay a
// background that message text remains readable on, while still making a
// user's block recognizable at a glance.
const messageGroupTint = 0.10

// messageRailTint is stronger than the surface tint because the rail is a
// solid two-cell glyph rather than a text background, so it can carry much
// more of the author's color without hurting legibility.
const messageRailTint = 0.65

// messageGroupBackground returns the surface a message group is drawn on:
// the alternating base/surface stripe, tinted toward the author's stable
// identity color so consecutive messages from one person read as one block.
func messageGroupBackground(m shellModel, block chatRowBlock, blockIndex int) string {
	return groupBackground(m, blockIndex, messageAuthorColor(m, blockMessage(block)))
}

func groupBackground(m shellModel, blockIndex int, authorColor string) string {
	background := m.theme.Background
	if blockIndex%2 == 1 {
		background = m.theme.Surface
	}
	if authorColor == "" {
		return background
	}
	return theme.Mix(background, authorColor, messageGroupTint)
}

// messageRailColor returns the left rail color for a message group. The rail
// carries the author's identity color so the same person is recognizable
// down the gutter; animating messages keep the shared-clock gradient shimmer
// that marks a message as still arriving.
func messageRailColor(m shellModel, block chatRowBlock, blockIndex int) string {
	return railColor(m, block, blockIndex, messageAuthorColor(m, blockMessage(block)), gradientPhase(m, railGradientSteps))
}

func railColor(m shellModel, block chatRowBlock, blockIndex int, authorColor string, phase int) string {
	if block.animating {
		return m.theme.rails.seamless[(blockIndex+phase)%railGradientSteps]
	}
	if authorColor == "" {
		return m.theme.rails.plain[blockIndex%railGradientSteps]
	}
	return theme.Mix(m.theme.Border, authorColor, messageRailTint)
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

// railGlyph picks the left-rail glyph for one content row of a message
// group: a rounded corner where the group's box opens or closes, a plain
// bar everywhere else.
//
// The opening corner is normally drawn on the header row instead (see
// messageGroupHeaderString), so a group's own first content row only draws
// its own "╭" when there is no header above it to draw one -- true only for
// the very first group in the backlog, which predates any separator.
func railGlyph(block chatRowBlock, rowIndex, rowCount int) string {
	if block.groupEnd && rowIndex == rowCount-1 {
		return "╰"
	}
	if !block.continuesGroup && rowIndex == 0 && !block.separatorBefore {
		return "╭"
	}
	return "│"
}

// messageGroupAuthorLabel is the name a group header names its box after, or
// "" for messages with no real author (notices, twi's own status lines) --
// messageGroupSeparatorString falls back to a plain rule for those rather
// than titling a box with nobody's name.
func messageGroupAuthorLabel(message twitch.ChatMessage) string {
	return message.AuthorLabel()
}

// messageGroupSeparatorString draws the rule that opens a message group:
// a titled header naming the author when there is one to name and the pane
// is wide enough, or the bare horizontal rule it has always been otherwise.
//
// LayoutGrouped also gives the author their own header row inside the group
// (see groupedHeaderFragments), so the name appears twice for that layout -
// once on the box's own title, once on the per-message header beneath it,
// which additionally carries role/sub/follow/seen context the box title
// does not. That is the intended box-preview look, not a bug to dodge: the
// box names whose conversation this is at a glance while scrolling past it,
// and the row beneath answers "who are they" once you stop on it.
func messageGroupSeparatorString(m shellModel, block chatRowBlock, blockIndex, rowWidth int) string {
	colors := paintBlock(m, block, blockIndex, gradientPhase(m, railGradientSteps))
	return messageGroupSeparatorColored(m, block, colors, rowWidth)
}

func messageGroupSeparatorColored(m shellModel, block chatRowBlock, colors blockColors, rowWidth int) string {
	if rowWidth <= 0 {
		return ""
	}
	label := messageGroupAuthorLabel(blockMessage(block))
	if label == "" || colors.authorColor == "" {
		label, colors.authorColor, colors.background = "", "", ""
	}
	key := groupSeparatorKey{
		label: label, color: colors.authorColor, background: colors.background,
		border: m.theme.Border, surface: m.theme.Surface, rowWidth: rowWidth,
	}
	cache := rowCacheOf(m)
	if cache != nil {
		if line, ok := cache.separators[key]; ok {
			return line
		}
	}
	line := widget.MessageGroupPlainRule(m.theme.Border, m.theme.Surface, rowWidth)
	if label != "" {
		line = widget.MessageGroupHeader(label, widget.GroupHeaderStyle{
			Color: colors.authorColor, Background: colors.background,
			Border: m.theme.Border, Surface: m.theme.Surface,
		}, rowWidth)
	}
	cache.storeSeparator(key, line)
	return line
}
