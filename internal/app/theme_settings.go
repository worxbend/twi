package app

import (
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// themeSettingsState drives the Ctrl+T btop-style theme picker: moving the
// selection live-previews a palette immediately (m.theme changes so every
// widget re-renders under it); Enter persists the choice to the effective
// config file; Esc reverts to the palette active before the view opened.
type themeSettingsState struct {
	selected        int
	originalName    string
	originalPalette theme.Palette
}

// themeSwatchCell is one swatch column. Every entry draws the same number of
// cells so the color columns line up row-for-row down the page.
const (
	themeSwatchCell      = "██"
	themeSwatchEmptyCell = "··"
)

// themePickerSelectedPrefix marks the highlighted theme. The full-page theme
// list draws a chevron where the strip overlays draw pickerSelectedPrefix;
// making the two match would be a deliberate visual change.
const themePickerSelectedPrefix = "❯ "

// themeSettingsNames lists the selectable entries: every built-in preset in
// stable order, plus a trailing "custom" entry that previews whatever
// cfg.UI.ThemeCustom currently holds. The preset list is static, so it
// is computed once instead of being re-copied on every render.
var themeSettingsNames = sync.OnceValue(theme.Names)

func toggleThemeSettings(m *shellModel) {
	if m.overlays.active == overlayTheme {
		closeOverlay(m, overlayTheme)
		return
	}
	openOverlay(m, overlayTheme)
	names := themeSettingsNames()
	selected := 0
	for i, name := range names {
		if strings.EqualFold(name, m.settings.prefs.ThemeName) {
			selected = i
			break
		}
	}
	m.overlays.themeSettings = themeSettingsState{
		selected:        selected,
		originalName:    m.settings.prefs.ThemeName,
		originalPalette: m.theme.Palette,
	}
}

// resetThemeSettings closes the picker's state. Abandoning the picker
// without Enter reverts the live preview, the same as Esc; otherwise the
// unsaved theme would stick.
func resetThemeSettings(m *shellModel) {
	setTheme(m, m.overlays.themeSettings.originalPalette)
	m.overlays.themeSettings = themeSettingsState{}
}

// handleThemeSettingsKey needs no explicit terminal-background side effect:
// View() re-derives the OSC 11 background sequence from m.theme on every
// render (see themeBackgroundSequence), so changing m.theme here is enough
// to keep the terminal background in sync with the live preview.
func handleThemeSettingsKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		closeOverlay(m, overlayTheme)
		return nil
	case "enter":
		return persistSelectedTheme(m)
	}
	// The page is the list window themeSettingsPageView draws: the terminal
	// minus the pane border.
	page := themeSettingsListHeight(max(m.height-2, 1))
	if next, ok := widget.StepSelection(msg.String(), m.overlays.themeSettings.selected, len(themeSettingsNames()), page); ok {
		setThemeSettingsSelection(m, next)
	}
	return nil
}

func setThemeSettingsSelection(m *shellModel, selected int) {
	names := themeSettingsNames()
	if selected < 0 || selected >= len(names) {
		return
	}
	m.overlays.themeSettings.selected = selected
	setTheme(m, theme.Resolve(names[selected], theme.Palette(m.settings.prefs.ThemeCustom)))
}

// persistSelectedTheme keeps the previewed theme, closes the picker, and
// returns the command that saves it with every other preference unchanged.
// A failed save keeps the theme for this session and reports the reason in
// the global status notice when the result arrives.
func persistSelectedTheme(m *shellModel) tea.Cmd {
	names := themeSettingsNames()
	selected := m.overlays.themeSettings.selected
	// Enter keeps the preview, so it becomes the palette closing returns to.
	m.overlays.themeSettings.originalPalette = m.theme.Palette
	closeOverlay(m, overlayTheme)
	if selected < 0 || selected >= len(names) {
		return nil
	}
	m.settings.prefs.ThemeName = names[selected]
	return m.settings.saving.Save("theme "+names[selected], m.settings.prefs)
}

// themeSettingsPageView renders the picker as its own full-screen page rather
// than a strip docked under the chat. Sizing off m.width/m.height (the splash
// pattern) means View() returns this instead of the dashboard, so the palette
// never has to be judged through a chat pane squeezed down to make room for
// it, and the list gets the whole terminal for swatches.
func themeSettingsPageView(m shellModel) string {
	width := max(m.width, 1)
	height := max(m.height, 1)
	if height < 3 || width < 5 {
		lines := themeSettingsLines(m, width, height, canvasBackground(m))
		return fitBlock(strings.Join(lines, "\n"), width, height)
	}
	contentHeight := height - 2
	lines := themeSettingsLines(m, max(width-4, 1), contentHeight, m.theme.Surface)
	return renderPane(m, paneSpec{
		icon:          m.paneIcon(paneThemes),
		title:         "Themes",
		content:       strings.Join(lines, "\n"),
		width:         width,
		contentHeight: contentHeight,
		padding:       1,
		accent:        m.frameAccent(),
		focused:       true,
	})
}

// themeSettingsLines lays out the page body: a status header, the windowed
// entry list, and a key-hint footer. Lines are pre-styled against background
// because the swatches need per-segment color, which the pane body style
// cannot apply on its own.
func themeSettingsLines(m shellModel, width, height int, background string) []string {
	if height <= 0 || width <= 0 {
		return nil
	}
	names := themeSettingsNames()
	selected := widget.DrawnSelection(m.overlays.themeSettings.selected, len(names))

	header := "Select a theme — the preview applies live"
	lines := []string{widget.StyledText(termtext.Fit(header, width), m.theme.Muted, background, false)}
	if height == 1 {
		return lines
	}

	blank := widget.StyledText(termtext.Fit("", width), m.theme.Muted, background, false)
	footer := ""
	if height >= themeSettingsFooterMinHeight {
		footer = widget.StyledText(
			termtext.Fit("↑/↓ move · home/end jump · enter save · esc cancel", width),
			m.theme.Muted,
			background,
			false,
		)
	}
	if height >= themeSettingsGapMinHeight {
		lines = append(lines, blank)
	}

	listHeight := themeSettingsListHeight(height)
	start := widget.ListWindowStart(selected, len(names), listHeight)
	entryLayout := themeEntryLayout{
		width:      width,
		labelWidth: themeSettingsLabelWidth(m.settings.prefs.ThemeName),
		background: background,
	}
	for i := start; i < len(names) && listHeight > 0; i++ {
		lines = append(lines, themeSettingsEntryLine(m, names[i], i == selected, entryLayout))
		listHeight--
	}
	for listHeight > 0 {
		lines = append(lines, blank)
		listHeight--
	}
	if footer != "" {
		lines = append(lines, footer)
	}
	return lines
}

// The theme page body drops its key-hint footer below
// themeSettingsFooterMinHeight rows, and the blank row under its header
// below themeSettingsGapMinHeight.
const (
	themeSettingsFooterMinHeight = 4
	themeSettingsGapMinHeight    = 7
)

// themeSettingsListHeight is how many entries a theme page body height rows
// tall shows: what the header, the blank row and the footer leave.
func themeSettingsListHeight(height int) int {
	rows := height - 1
	if height >= themeSettingsFooterMinHeight {
		rows--
	}
	if height >= themeSettingsGapMinHeight {
		rows--
	}
	return max(rows, 0)
}

type themeEntryLayout struct {
	width, labelWidth int
	background        string
}

// themeSettingsEntryLine draws one row: selection marker, theme name, and a
// swatch strip rendered in that preset's own colors so the list doubles as a
// palette comparison without having to select each entry in turn.
func themeSettingsEntryLine(m shellModel, name string, selected bool, layout themeEntryLayout) string {
	width := layout.width
	if width <= 0 {
		return ""
	}
	// The highlighted row lifts onto the Selection token so the live preview
	// reads as "this is the one you are about to keep" before Enter lands.
	// Its label uses SelectionText; body text can miss 4.5:1 on that wash.
	colors := tokens(m)
	rowBackground := layout.background
	labelColor := m.theme.Foreground
	prefix, prefixColor := "  ", m.theme.Muted
	if selected {
		rowBackground = colors.Selection
		labelColor = colors.SelectionText
		prefix, prefixColor = themePickerSelectedPrefix, m.theme.Accent
	}
	label := name
	if strings.EqualFold(name, m.settings.prefs.ThemeName) {
		label += " (active)"
	}

	var builder strings.Builder
	used := 0
	write := func(text, color string, bold bool) {
		text = termtext.Fit(text, min(termtext.Width(text), max(width-used, 0)))
		if text == "" {
			return
		}
		builder.WriteString(widget.StyledText(text, color, rowBackground, bold))
		used += termtext.Width(text)
	}

	write(prefix, prefixColor, selected)
	write(termtext.Fit(label, layout.labelWidth), labelColor, selected)
	if width-used >= themeSwatchWidth()+2 {
		write("  ", m.theme.Muted, false)
		palette := theme.Resolve(name, theme.Palette(m.settings.prefs.ThemeCustom))
		for _, color := range themeSwatchColors(palette) {
			// An unset slot (an empty "custom" palette) would otherwise paint a
			// solid block in the terminal's default foreground and read as a
			// real color; dots make "nothing configured here" legible instead.
			if strings.TrimSpace(color) == "" {
				write(themeSwatchEmptyCell, m.theme.Muted, false)
				continue
			}
			write(themeSwatchCell, color, false)
		}
	}
	if used < width {
		builder.WriteString(widget.StyledText(strings.Repeat(" ", width-used), m.theme.Muted, rowBackground, false))
	}
	return builder.String()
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

// themeSettingsLabelWidth pads every name to a shared column so the swatch
// strips start at the same offset regardless of name length.
func themeSettingsLabelWidth(activeName string) int {
	widest := 0
	for _, name := range themeSettingsNames() {
		width := termtext.Width(name)
		if strings.EqualFold(name, activeName) {
			width += termtext.Width(" (active)")
		}
		widest = max(widest, width)
	}
	return widest
}
