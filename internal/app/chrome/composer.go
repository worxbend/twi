package chrome

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// ComposerCard is the composer's rounded input card. Rows are its inner
// rows, top to bottom, drawn on Surface; Footer is set into the bottom
// border as a pane's title is set into its top one. A card without Top is
// the compact form: the rows over the bottom border.
type ComposerCard struct {
	Rows    [][]widget.Run
	Footer  []widget.Run
	Width   int
	Top     bool
	Focused bool
	// Frame colors the border, Canvas is behind it and Surface inside it.
	Frame, Canvas, Surface string
}

// Card geometry: a border column and a blank cell at each side of a row,
// and "─ " before and " " after the footer.
const (
	cardInset       = 4
	cardFooterInset = 5
	// cardFocusEdge is a focused card's left edge. It is heavier than the
	// "│" of an idle card, so focus reads without color.
	cardFocusEdge    = "┃"
	frameBottomLeft  = "╰"
	frameBottomRight = "╯"
)

// CardContentWidth is the cells a row of a card width cells wide holds.
func CardContentWidth(width int) int {
	return max(width-cardInset, 0)
}

// CardFooterRoom is the cells the bottom border of a card width cells wide
// holds for its footer.
func CardFooterRoom(width int) int {
	return max(width-cardFooterInset, 0)
}

// RenderComposerCard draws card, every line exactly card.Width cells. A
// card too narrow for a row's content draws blank canvas instead.
func RenderComposerCard(card ComposerCard) string {
	lines := make([]string, 0, len(card.Rows)+2)
	if card.Width <= cardInset {
		blank := widget.BackgroundSpaces(card.Width, card.Canvas)
		for range len(card.Rows) + 1 {
			lines = append(lines, blank)
		}
		if card.Top {
			lines = append(lines, blank)
		}
		return strings.Join(lines, "\n")
	}
	inner := strings.Repeat(frameHorizontal, card.Width-2)
	if card.Top {
		lines = append(lines, widget.StyledText(frameTopLeft+inner+frameTopRight, card.Frame, card.Canvas, false))
	}
	edge := frameVertical
	if card.Focused {
		edge = cardFocusEdge
	}
	left := widget.StyledText(edge, card.Frame, card.Canvas, card.Focused)
	right := widget.StyledText(frameVertical, card.Frame, card.Canvas, false)
	for _, row := range card.Rows {
		lines = append(lines, left+drawRuns(row, card.Width-2, card.Surface, 1)+right)
	}
	return strings.Join(append(lines, cardFooterLine(card, inner)), "\n")
}

// cardFooterLine is the bottom border with the footer set into it as a
// chip on the surface, "╰─ footer ───╯", or a plain border when there is no
// footer or no room for one. The chip keeps text on the surface its colors
// are made to read on.
func cardFooterLine(card ComposerCard, inner string) string {
	room := CardFooterRoom(card.Width)
	if len(card.Footer) == 0 || room <= 0 {
		return widget.StyledText(frameBottomLeft+inner+frameBottomRight, card.Frame, card.Canvas, false)
	}
	footer := fitRuns(card.Footer, room)
	rest := strings.Repeat(frameHorizontal, card.Width-cardFooterInset-runsWidth(footer))
	return widget.StyledText(frameBottomLeft+frameHorizontal, card.Frame, card.Canvas, false) +
		drawRuns(footer, runsWidth(footer)+2, card.Surface, 1) +
		widget.StyledText(rest+frameBottomRight, card.Frame, card.Canvas, false)
}

// drawRuns draws runs exactly cells wide on background after pad blank
// cells, and pads the end: cut with Ellipsis when they run over.
func drawRuns(runs []widget.Run, cells int, background string, pad int) string {
	runs = fitRuns(runs, cells-2*pad)
	var b strings.Builder
	b.Grow(cells + len(runs)*48)
	b.WriteString(widget.BackgroundSpaces(pad, background))
	for _, run := range runs {
		if run.Text != "" {
			b.WriteString(drawRun(run, background))
		}
	}
	b.WriteString(widget.BackgroundSpaces(cells-pad-runsWidth(runs), background))
	return b.String()
}

// fitRuns returns runs if they fit cells, else their cut ending in Ellipsis.
func fitRuns(runs []widget.Run, cells int) []widget.Run {
	if cells <= 0 {
		return nil
	}
	if runsWidth(runs) <= cells {
		return runs
	}
	return cutRuns(runs, cells, false)
}

// replyChipMinCells is the least a reply chip keeps before it gives up its
// esc keycap for the room.
const replyChipMinCells = 12

// ReplyChip is the composer's reply line for a row room cells wide:
// " ↩ Replying to @author · excerpt " on the selection fill, cut with
// Ellipsis to leave room for an esc keycap. author and excerpt must be
// display-safe already.
func ReplyChip(author, excerpt string, room int, tokens theme.Tokens) []widget.Run {
	chip := []widget.Run{
		{Text: " ↩ Replying to ", Foreground: tokens.SelectionText, Background: tokens.Selection},
		{Text: "@" + author, Foreground: tokens.SelectionText, Background: tokens.Selection, Bold: true},
	}
	if excerpt != "" {
		chip = append(chip, widget.Run{Text: " · " + excerpt, Foreground: tokens.SelectionText, Background: tokens.Selection, Italic: true})
	}
	chip = append(chip, widget.Run{Text: " ", Background: tokens.Selection})
	hint := []widget.Run{{Text: "  "}, widget.Keycap("esc", tokens)}
	cells := room - runsWidth(hint)
	if cells < replyChipMinCells {
		cells, hint = room, nil
	}
	if runsWidth(chip) > cells {
		chip = cutRuns(chip, max(cells, 2), true)
	}
	return append(chip, hint...)
}

// ComposerInput describes the editable text line drawn inside a composer card
// or narrow plain fallback. Before and After split the line at the cursor.
type ComposerInput struct {
	Before        string
	After         string
	Placeholder   string
	Focused       bool
	CursorVisible bool
	Foreground    string
	Muted         string
	Surface       string
}

// ComposerInputRuns lays out an input line width cells wide, keeping the
// cursor visible and highlighting the exact grapheme cluster under the cursor
// (1 cell for ASCII, 2 cells for wide CJK/emoji/ZWJ) when the cursor is inside
// the text, or drawing a trailing block cursor at the end.
func ComposerInputRuns(in ComposerInput, width int) []widget.Run {
	if width <= 0 {
		return nil
	}
	if !in.Focused {
		text, fg := in.Before+in.After, in.Foreground
		if text == "" && in.Placeholder != "" {
			text, fg = in.Placeholder, in.Muted
		}
		return []widget.Run{{Text: termtext.Take(text, width), Foreground: fg}}
	}
	visBefore, cursor, visTail, atEnd := composerWindow(in.Before, in.After, width)
	if cursor == "" {
		return []widget.Run{{Text: termtext.Take(in.Before+in.After, width), Foreground: in.Foreground}}
	}
	runs := make([]widget.Run, 0, 3)
	if visBefore != "" {
		runs = append(runs, widget.Run{Text: visBefore, Foreground: in.Foreground})
	}
	runs = append(runs, composerCursorRun(in, cursor, atEnd))
	if visTail != "" {
		runs = append(runs, widget.Run{Text: visTail, Foreground: in.Foreground})
	}
	return runs
}

// PlainComposerInput renders the single-line plain fallback used when the
// terminal is too narrow for the framed composer card.
func PlainComposerInput(in ComposerInput, width int) string {
	if width <= 0 {
		return ""
	}
	if !in.Focused {
		text := in.Before + in.After
		if text == "" {
			text = in.Placeholder
		}
		return termtext.Take(text, width)
	}
	if width < 2 {
		return termtext.TakeTail(in.Before, width)
	}
	visBefore, cursor, visTail, atEnd := composerWindow(in.Before, in.After, width)
	if cursor == "" {
		return termtext.Take(in.Before+in.After, width)
	}
	if atEnd {
		if !in.CursorVisible {
			cursor = " "
		}
		return visBefore + cursor
	}
	if in.CursorVisible {
		cursor = widget.StyledText(cursor, in.Surface, in.Foreground, true)
	}
	return visBefore + cursor + visTail
}

func composerCursorRun(in ComposerInput, cursor string, atEnd bool) widget.Run {
	if atEnd {
		if !in.CursorVisible {
			cursor = " "
		}
		return widget.Run{Text: cursor, Foreground: in.Foreground, Bold: true}
	}
	if in.CursorVisible {
		return widget.Run{Text: cursor, Foreground: in.Surface, Background: in.Foreground, Bold: true}
	}
	return widget.Run{Text: cursor, Foreground: in.Foreground}
}

// composerWindow fits Before, the grapheme cluster under the cursor, and a
// lookahead of After into at most width cells without splitting a cluster.
func composerWindow(before, after string, width int) (visBefore, cursor, visTail string, atEnd bool) {
	if after == "" {
		return termtext.TakeTail(before, max(width-1, 0)), "█", "", true
	}
	cursorWidth := 0
	for cluster, cw := range termtext.Clusters(after) {
		cursor, cursorWidth = cluster, cw
		break
	}
	if cursorWidth > width {
		return "", "", "", false
	}
	tail := after[len(cursor):]
	remaining := width - cursorWidth
	beforeWidth := termtext.Width(before)
	if beforeWidth <= remaining {
		return before, cursor, termtext.Take(tail, remaining-beforeWidth), false
	}
	tailBudget := 0
	if tail != "" && remaining >= 4 {
		tailBudget = min(termtext.Width(tail), max(remaining/4, 2))
		tailBudget = min(tailBudget, remaining)
	}
	visTail, usedTail := termtext.TakeWithWidth(tail, tailBudget)
	return termtext.TakeTail(before, remaining-usedTail), cursor, visTail, false
}
