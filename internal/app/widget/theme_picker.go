package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// themeSwatchCell is one swatch column. Every entry draws the same number of
// cells so the color columns line up row-for-row down the page.
const (
	themeSwatchCell      = "██"
	themeSwatchEmptyCell = "··"
)

// themePickerSelectedPrefix marks the highlighted theme. The full-page theme
// list draws a chevron where the strip overlays draw PickerSelectedPrefix;
// making the two match would be a deliberate visual change.
const themePickerSelectedPrefix = "❯ "

// The theme page body drops its key-hint footer below
// themePickerFooterMinHeight rows, and the blank row under its header below
// themePickerGapMinHeight.
const (
	themePickerFooterMinHeight = 4
	themePickerGapMinHeight    = 7
)

const (
	themePickerHeader = "Select a theme — the preview applies live"
	themePickerFooter = "↑/↓ move · home/end jump · enter save · esc cancel"
	themeActiveSuffix = " (active)"
)

// ThemePicker is what the theme page body draws: the selectable themes, the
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

// ThemePickerLines lays out the page body width cells wide and height rows
// tall: a status header, the windowed entry list, and a key-hint footer.
// Lines are pre-styled against background because the swatches need
// per-segment color, which the pane body style cannot apply on its own.
func ThemePickerLines(picker ThemePicker, width, height int, background string) []string {
	if height <= 0 || width <= 0 {
		return nil
	}
	muted := picker.Palette.Muted
	lines := []string{StyledText(termtext.Fit(themePickerHeader, width), muted, background, false)}
	if height == 1 {
		return lines
	}

	blank := StyledText(termtext.Fit("", width), muted, background, false)
	if height >= themePickerGapMinHeight {
		lines = append(lines, blank)
	}

	selected := DrawnSelection(picker.Selected, len(picker.Names))
	listHeight := ThemePickerListHeight(height)
	row := themePickerRow{width: width, labelWidth: picker.labelWidth(), background: background}
	for i := ListWindowStart(selected, len(picker.Names), listHeight); i < len(picker.Names) && listHeight > 0; i++ {
		lines = append(lines, picker.entryLine(picker.Names[i], i == selected, row))
		listHeight--
	}
	for ; listHeight > 0; listHeight-- {
		lines = append(lines, blank)
	}
	if height >= themePickerFooterMinHeight {
		lines = append(lines, StyledText(termtext.Fit(themePickerFooter, width), muted, background, false))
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

type themePickerRow struct {
	width, labelWidth int
	background        string
}

// entryLine draws one row: selection marker, theme name, and a swatch strip
// rendered in that preset's own colors so the list doubles as a palette
// comparison without having to select each entry in turn.
func (p ThemePicker) entryLine(name string, selected bool, row themePickerRow) string {
	width := row.width
	if width <= 0 {
		return ""
	}
	// The highlighted row lifts onto the Selection token so the live preview
	// reads as "this is the one you are about to keep" before Enter lands.
	// Its label uses SelectionText; body text can miss 4.5:1 on that wash.
	rowBackground := row.background
	labelColor := p.Palette.Foreground
	prefix, prefixColor := "  ", p.Palette.Muted
	if selected {
		rowBackground = p.Tokens.Selection
		labelColor = p.Tokens.SelectionText
		prefix, prefixColor = themePickerSelectedPrefix, p.Palette.Accent
	}
	label := name
	if strings.EqualFold(name, p.ActiveName) {
		label += themeActiveSuffix
	}

	line := StyledLine{Width: width, Background: rowBackground}
	line.Write(prefix, prefixColor, selected)
	line.Write(termtext.Fit(label, row.labelWidth), labelColor, selected)
	if width-line.Used >= themeSwatchWidth()+2 {
		line.Write("  ", p.Palette.Muted, false)
		for _, color := range themeSwatchColors(theme.Resolve(name, p.Custom)) {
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
	if line.Used < width {
		line.WriteStyled(StyledText(strings.Repeat(" ", width-line.Used), p.Palette.Muted, rowBackground, false))
	}
	return line.String()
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
