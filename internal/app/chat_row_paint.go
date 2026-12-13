package app

import (
	"strings"

	"charm.land/lipgloss/v2"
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

// walkStyledBlocks styles only the rows inside [start, start+count).
// Colors are derived on the first kept row of a block and reused for the
// rest of that block. Off-screen blocks do not derive them.
func walkStyledBlocks(m shellModel, blocks []chatRowBlock, rowWidth, start, count int) []string {
	capacity := count
	if capacity < 0 {
		capacity = chatRowBlockCount(blocks)
	}
	rows := make([]string, 0, clampMin(capacity, 0))
	index := 0
	phase := gradientPhase(m, railGradientSteps)
	muted := m.theme.Muted
	for _, block := range blocks {
		var colors blockColors
		ready := false
		if block.separatorBefore {
			keep, done := rowInWindow(index, start, count, len(rows))
			if done {
				return rows
			}
			if keep {
				if !ready {
					colors = paintBlock(m, block, block.groupIndex, phase)
					ready = true
				}
				rows = append(rows, messageGroupSeparatorColored(m, block, colors, rowWidth))
			}
			index++
		}
		if len(block.rows) == 0 {
			keep, done := rowInWindow(index, start, count, len(rows))
			if done {
				return rows
			}
			if keep {
				if !ready {
					colors = paintBlock(m, block, block.groupIndex, phase)
					ready = true
				}
				rows = append(rows, styledChatLine(m, block, 0, render.Row{},
					chatLineStyle{rowWidth: rowWidth, colors: colors, muted: muted}))
			}
			index++
			continue
		}
		for rowIndex, row := range block.rows {
			keep, done := rowInWindow(index, start, count, len(rows))
			if done {
				return rows
			}
			if keep {
				if !ready {
					colors = paintBlock(m, block, block.groupIndex, phase)
					ready = true
				}
				rows = append(rows, styledChatLine(m, block, rowIndex, row,
					chatLineStyle{rowWidth: rowWidth, colors: colors, muted: muted}))
			}
			index++
		}
	}
	return rows
}

// rowInWindow reports whether the row at index is inside the requested
// window, and whether the walk is already past the end of that window.
func rowInWindow(index, start, count, nRows int) (keep, done bool) {
	if index < start {
		return false, false
	}
	if count >= 0 && nRows >= count {
		return false, true
	}
	return true, false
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
	return blockColors{
		background:  groupBackground(m, blockIndex, authorColor),
		rail:        railColor(m, block, blockIndex, authorColor, phase),
		authorColor: authorColor,
	}
}

// tooNarrowChatText is what the chat pane shows when the content column is
// narrower than render.MinimumWidth. Rows will not lay out below that, and
// painting them anyway drops every colour.
const tooNarrowChatText = "too narrow"

func tooNarrowChatRow(m shellModel, width int) string {
	return backgroundStyledLine(termtext.Fit(tooNarrowChatText, width), m.theme.Background)
}

// terminalRowString renders row to an exact-width terminal line. background
// (the active theme's background) is applied explicitly to every fragment
// and to the trailing width-padding, rather than relying on an outer
// lipgloss wrap: fragments each end in their own ANSI reset, so an outer
// Background() applied after the fact only colors text up to the row's
// first reset (see Row.TerminalStringWithBackground) — real terminals then
// show their own default background, which some render as transparent, for
// everything after that.
func terminalRowString(row render.Row, width int, background string) string {
	if width <= 0 {
		return ""
	}
	cells := row.Width()
	if cells > width {
		return backgroundStyledLine(termtext.Fit(row.Plain(), width), background)
	}
	out := row.TerminalStringWithBackground(background)
	if padding := width - cells; padding > 0 {
		out += backgroundStyledLine(strings.Repeat(" ", padding), background)
	}
	return out
}

// backgroundStyledLine wraps plain (non-ANSI) text in an explicit background
// style so it renders opaque instead of falling through to the terminal's
// own default/transparent background. Safe to call with already-plain text
// only (never pre-styled ANSI content — see terminalRowString's doc comment
// for why wrapping already-styled content doesn't work).
func backgroundStyledLine(text string, background string) string {
	if text == "" || strings.TrimSpace(background) == "" {
		return text
	}
	return lipgloss.NewStyle().Background(lipgloss.Color(background)).Render(text)
}

func (m shellModel) messageRowString(block chatRowBlock, blockIndex, rowIndex int, row render.Row, rowWidth int) string {
	colors := paintBlock(m, block, blockIndex, gradientPhase(m, railGradientSteps))
	colors.muted = m.theme.Muted
	return messageRowColored(block, rowIndex, row, rowWidth, colors)
}

func messageRowColored(block chatRowBlock, rowIndex int, row render.Row, rowWidth int, colors blockColors) string {
	gutterWidth := messageGutterWidth(rowWidth)
	background := colors.background
	contentWidth := clampMin(rowWidth-gutterWidth, 1)
	content := terminalRowString(row, contentWidth, background)
	if gutterWidth == 0 {
		return content
	}

	glyph := railGlyph(block, rowIndex, chatRowBlockRowCount(block))
	rail := lipgloss.NewStyle().
		Foreground(lipgloss.Color(colors.rail)).
		Background(lipgloss.Color(background)).
		Bold(block.animating).
		Render(glyph + " ")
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
	return rail + lipgloss.NewStyle().
		Foreground(lipgloss.Color(iconColor)).
		Background(lipgloss.Color(background)).
		Bold(block.animating).
		Render(icon) + content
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
	line := messageGroupPlainRuleString(m, rowWidth)
	if label != "" {
		line = m.messageGroupHeaderString(label, colors.authorColor, colors.background, rowWidth)
	}
	cache.storeSeparator(key, line)
	return line
}

// messageGroupPlainRuleString is the bare horizontal rule drawn when a group
// has no real author to name, or the pane is too narrow for a titled header.
func messageGroupPlainRuleString(m shellModel, rowWidth int) string {
	line := strings.Repeat("─", rowWidth)
	if rowWidth >= 5 {
		line = "  " + strings.Repeat("─", rowWidth-4) + "  "
	}
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.Border)).
		Background(lipgloss.Color(m.theme.Surface)).
		Render(line)
}

// messageGroupHeaderString draws the rounded top border that opens a message
// group: a corner cap aligned with railGlyph's rail below it, the author's
// name in their identity color, and a rule filling the rest of the width.
//
// leftWidth mirrors messageGutterWidth exactly, so the corner cap lands on
// the same column the rail draws its own glyph in; below messageGutterWidth's
// narrowest breakpoint there is no rail to cap, so this falls back to the
// plain rule instead of drawing a corner that floats over nothing.
func (m shellModel) messageGroupHeaderString(label, color, background string, rowWidth int) string {
	leftWidth := messageGutterWidth(rowWidth)
	if leftWidth < 2 {
		return messageGroupPlainRuleString(m, rowWidth)
	}
	left := "╭" + strings.Repeat("─", leftWidth-1)
	const rightCap = "╮"
	// Fixed cost of everything but the name and the fill: the left cap, a
	// space before the name, a space before the right cap, and the right
	// cap itself.
	fixed := leftWidth + 3
	if rowWidth < fixed {
		return messageGroupPlainRuleString(m, rowWidth)
	}

	name := termtext.Fit(label, rowWidth-fixed)
	fillWidth := rowWidth - fixed - termtext.Width(name)

	rule := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.Border)).Background(lipgloss.Color(background))
	title := lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Background(lipgloss.Color(background)).Bold(true)
	right := " " + rightCap
	if fillWidth > 0 {
		right = strings.Repeat("─", fillWidth) + right
	}
	return rule.Render(left+" ") + title.Render(name) + rule.Render(right)
}
