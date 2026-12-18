package chrome

import (
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// themeSwatchCell is one swatch column. Every entry draws the same number of
// cells so the color columns line up row-for-row down the page.
const (
	themeSwatchCell      = "██"
	themeSwatchEmptyCell = "··"
)

// themePickerSelectedPrefix marks the highlighted theme.
const themePickerSelectedPrefix = "❯ "

// The theme page body drops its key-hint footer below
// themePickerFooterMinHeight rows, and the blank row under its header below
// themePickerGapMinHeight.
const (
	themePickerFooterMinHeight = 4
	themePickerGapMinHeight    = 7
)

const (
	themePickerHeader      = "Select a theme — the preview applies live"
	themePickerSplitHeader = "Select a theme"
	themeActiveSuffix      = " (active)"
)

// themePickerHelp is the page's key-hint footer, drawn as keycaps the way
// the help bar draws its hints: a narrow page leaves out the lowest
// priority hints whole.
var themePickerHelp = HelpRow{Entries: []widget.HelpEntry{
	{Keys: "↑/↓", Label: "move", Priority: 2},
	{Keys: "home/end", Label: "jump", Priority: 1},
	{Keys: "enter", Label: "save", Priority: 4},
	{Keys: "esc", Label: "cancel", Priority: 3},
}}

// The page puts the preview card beside the list from themeSplitMinWidth
// body cells, a 90-column terminal less the pane frame, as long as the card
// keeps themePreviewMinWidth; the list gives up its swatches first.
const (
	themeSplitMinWidth   = 86
	themePreviewMinWidth = 40
	themeColumnGap       = 2
	themeToneWidth       = 5
)

// ThemePicker is what the theme page draws: the selectable themes, the
// highlighted and the saved one, and the live theme the page is drawn in.
type ThemePicker struct {
	// Names lists the selectable themes in display order.
	Names []string
	// Selected is the highlighted entry; it is clamped into Names.
	Selected int
	// ActiveName is the saved theme, labelled "(active)".
	ActiveName string
	// Custom is the configured palette the "custom" entry previews.
	Custom theme.Palette
	// Palette and Tokens are the live theme the page is drawn in.
	Palette theme.Palette
	Tokens  theme.Tokens
}

// themeColumns is how a page body splits: the list's width, the preview
// card's (0 for none), and whether list rows carry swatches.
type themeColumns struct {
	list, preview int
	swatches      bool
}

// ThemePageLines lays out the page body width cells wide and height rows
// tall: a header with the list position, the windowed entry list, the
// highlighted theme's preview card beside the list when the page is wide
// enough, and a key-hint footer. Lines are pre-styled against background
// because the swatches need per-segment color, which the pane body style
// cannot apply on its own.
func ThemePageLines(picker ThemePicker, width, height int, background string) []string {
	if height <= 0 || width <= 0 {
		return nil
	}
	body := height
	if height >= themePickerFooterMinHeight {
		body--
	}
	columns := picker.columns(width)
	lines := picker.listLines(columns, height, body, background)
	if columns.preview > 0 {
		gap := widget.BackgroundSpaces(themeColumnGap, background)
		for i, row := range picker.previewLines(columns.preview, body, background) {
			lines[i] += gap + row
		}
	}
	if height >= themePickerFooterMinHeight {
		hints := fitWhole(helpSegments(themePickerHelp, picker.Tokens), width)
		lines = append(lines, RenderStrip(hints, width, StripStyle{Background: background, Separator: picker.Tokens.Faint}))
	}
	return lines
}

// ThemePickerListHeight is how many entries a theme page body height rows
// tall shows: what the header, the blank row and the footer leave.
func ThemePickerListHeight(height int) int {
	rows := height - 1
	if height >= themePickerFooterMinHeight {
		rows--
	}
	if height >= themePickerGapMinHeight {
		rows--
	}
	return max(rows, 0)
}

// columns splits a page body width cells wide.
func (p ThemePicker) columns(width int) themeColumns {
	if width >= themeSplitMinWidth {
		for _, swatches := range []bool{true, false} {
			list := p.entryWidth(swatches)
			if preview := width - list - themeColumnGap; preview >= themePreviewMinWidth {
				return themeColumns{list: list, preview: preview, swatches: swatches}
			}
		}
	}
	return themeColumns{list: width, swatches: true}
}

// entryWidth is the cells a list entry takes: marker, padded name, tone
// tag and, with swatches, the swatch strip.
func (p ThemePicker) entryWidth(swatches bool) int {
	width := termtext.Width(themePickerSelectedPrefix) + p.labelWidth() + 2 + themeToneWidth
	if swatches {
		width += 2 + themeSwatchWidth()
	}
	return width
}

// listLines is the list column, body rows of columns.list cells: the header
// with the position counter, the blank row on a tall page, the window of
// entries around the selection, then blank rows. height is the whole
// page's, which decides the blank row as ThemePickerListHeight does.
func (p ThemePicker) listLines(columns themeColumns, height, body int, background string) []string {
	width := columns.list
	selected := widget.DrawnSelection(p.Selected, len(p.Names))
	header := themePickerHeader
	if columns.preview > 0 {
		header = themePickerSplitHeader
	}
	counter := strconv.Itoa(selected+1) + "/" + strconv.Itoa(len(p.Names))
	lines := make([]string, 0, body+1)
	lines = append(lines, p.headerLine(header, counter, width, background))
	blank := widget.BackgroundSpaces(width, background)
	if height >= themePickerGapMinHeight && len(lines) < body {
		lines = append(lines, blank)
	}
	listHeight := ThemePickerListHeight(height)
	row := themePickerRow{width: width, labelWidth: p.labelWidth(), background: background, swatches: columns.swatches}
	for i := widget.ListWindowStart(selected, len(p.Names), listHeight); i < len(p.Names) && listHeight > 0; i++ {
		lines = append(lines, p.entryLine(p.Names[i], i == selected, row))
		listHeight--
	}
	for len(lines) < body {
		lines = append(lines, blank)
	}
	return lines[:body]
}

// headerLine is the page's header: text muted on the left, cut with
// Ellipsis when short of room, and the list position flush right.
func (p ThemePicker) headerLine(text, counter string, width int, background string) string {
	line := widget.StyledLine{Width: width, Background: background}
	room := width
	if termtext.Width(counter) <= width {
		room -= termtext.Width(counter) + 2
	} else {
		counter = ""
	}
	line.Write(widget.Cut(text, room), p.Tokens.MutedText, false)
	line.Write(widget.BlankCells(width-line.Used-termtext.Width(counter)), "", false)
	line.Write(counter, p.Tokens.Text, true)
	return line.String()
}

type themePickerRow struct {
	width, labelWidth int
	background        string
	swatches          bool
}

// entryLine draws one row: selection marker, theme name, its dark or light
// tone, and a swatch strip rendered in that preset's own colors so the list
// doubles as a palette comparison without having to select each entry in
// turn. A row short of room cuts the name with Ellipsis and drops the
// swatches, then the tone, whole.
func (p ThemePicker) entryLine(name string, selected bool, row themePickerRow) string {
	// The highlighted row lifts onto the Selection token so the live preview
	// reads as "this is the one you are about to keep" before Enter lands.
	// Its text uses SelectionText; body text can miss 4.5:1 on that wash.
	rowBackground, labelColor, toneColor := row.background, p.Palette.Foreground, p.Tokens.MutedText
	prefix, prefixColor := "  ", p.Palette.Muted
	if selected {
		rowBackground, labelColor, toneColor = p.Tokens.Selection, p.Tokens.SelectionText, p.Tokens.SelectionText
		prefix, prefixColor = themePickerSelectedPrefix, p.Palette.Accent
	}
	label := name
	if strings.EqualFold(name, p.ActiveName) {
		label += themeActiveSuffix
	}
	palette := theme.Resolve(name, p.Custom)

	line := widget.StyledLine{Width: row.width, Background: rowBackground}
	line.Write(prefix, prefixColor, selected)
	line.Write(termtext.Fit(widget.Cut(label, row.width-line.Used), min(row.labelWidth, row.width-line.Used)), labelColor, selected)
	if row.width-line.Used >= 2+themeToneWidth {
		line.Write("  "+termtext.Fit(themeTone(palette), themeToneWidth), toneColor, false)
	}
	if row.swatches && row.width-line.Used >= themeSwatchWidth()+2 {
		line.Write("  ", p.Palette.Muted, false)
		for _, color := range themeSwatchColors(palette) {
			// An unset slot (an empty "custom" palette) would otherwise paint a
			// solid block in the terminal's default foreground and read as a
			// real color; dots make "nothing configured here" legible instead.
			if strings.TrimSpace(color) == "" {
				line.Write(themeSwatchEmptyCell, p.Palette.Muted, false)
				continue
			}
			line.Write(themeSwatchCell, color, false)
		}
	}
	line.WriteStyled(widget.BackgroundSpaces(row.width-line.Used, rowBackground))
	return line.String()
}

// themeTone tags a palette "dark" or "light" by which of its background and
// foreground is brighter; "" when they do not parse.
func themeTone(palette theme.Palette) string {
	light, ok := palette.Light()
	switch {
	case !ok:
		return ""
	case light:
		return "light"
	}
	return "dark"
}

// themeSwatchColors samples each palette in a fixed order so the swatch
// columns mean the same thing on every row.
func themeSwatchColors(palette theme.Palette) []string {
	return []string{
		palette.Accent,
		palette.Foreground,
		palette.Muted,
		palette.Success,
		palette.Warning,
		palette.Error,
		palette.Border,
	}
}

func themeSwatchWidth() int {
	return len(themeSwatchColors(theme.Palette{})) * termtext.Width(themeSwatchCell)
}

// labelWidth pads every name to a shared column so the swatch strips start at
// the same offset regardless of name length.
func (p ThemePicker) labelWidth() int {
	widest := 0
	for _, name := range p.Names {
		width := termtext.Width(name)
		if strings.EqualFold(name, p.ActiveName) {
			width += termtext.Width(themeActiveSuffix)
		}
		widest = max(widest, width)
	}
	return widest
}
