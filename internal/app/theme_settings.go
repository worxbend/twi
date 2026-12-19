package app

import (
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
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
// View() re-derives the terminal background (OSC 11) from m.theme on every
// render (see tea.View.BackgroundColor, set in shell_view.go), so changing
// m.theme here is enough to keep the terminal background in sync with the
// live preview.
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
	page := chrome.ThemePickerListHeight(max(m.height-2, 1))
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
	return renderPane(m, chrome.PaneSpec{
		Icon:          chrome.PaneIcon(chrome.PaneThemes),
		Title:         "Themes",
		Content:       strings.Join(lines, "\n"),
		Width:         width,
		ContentHeight: contentHeight,
		Padding:       1,
		Accent:        m.frameAccent(),
		Focused:       true,
	})
}

// themeSettingsLines lays out the page body for the picker's current state;
// see chrome.ThemePageLines.
func themeSettingsLines(m shellModel, width, height int, background string) []string {
	return chrome.ThemePageLines(chrome.ThemePicker{
		Names:      themeSettingsNames(),
		Selected:   m.overlays.themeSettings.selected,
		ActiveName: m.settings.prefs.ThemeName,
		Custom:     theme.Palette(m.settings.prefs.ThemeCustom),
		Palette:    m.theme.Palette,
		Tokens:     tokens(m),
	}, width, height, background)
}
