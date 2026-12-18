package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

func TestThemeSettingsOpensPreviewsAndPersists(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.settings.saving = widget.NewPreferenceSaving(cfg.PreferencesFile())
	h.m.width, h.m.height = 88, 18
	originalTheme := h.m.theme

	if cmd := h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}); cmd != nil {
		t.Fatalf("open theme settings returned command %#v, want nil", cmd)
	}
	if !h.overlayOpen(overlayTheme) {
		t.Fatal("themeSettings.open = false, want true")
	}
	if view := h.view(); !strings.Contains(view, "Theme") || !strings.Contains(view, "claude (active)") {
		t.Fatalf("theme settings view missing expected content:\n%s", view)
	}

	// Move to a known preset and confirm live preview applies immediately.
	names := themeSettingsNames()
	var nordIndex int
	for i, name := range names {
		if name == "nord" {
			nordIndex = i
			break
		}
	}
	for h.m.overlays.themeSettings.selected != nordIndex {
		h.press(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if h.m.theme.Palette != theme.Presets()["nord"] {
		t.Fatalf("live preview theme = %+v, want nord preset", *h.m.theme)
	}
	if h.m.settings.prefs.ThemeName == "nord" {
		t.Fatal("settings.prefs.ThemeName changed before persisting, want unchanged until enter")
	}

	h.m = pressAndSave(t, h.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if h.overlayOpen(overlayTheme) {
		t.Fatal("themeSettings.open after enter = true, want false")
	}
	if h.m.settings.prefs.ThemeName != "nord" {
		t.Fatalf("settings.prefs.ThemeName after persist = %q, want nord", h.m.settings.prefs.ThemeName)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", cfg.Path, err)
	}
	if !strings.Contains(string(data), `theme_name = "nord"`) {
		t.Fatalf("persisted config missing theme_name = nord:\n%s", data)
	}
	if *originalTheme == *h.m.theme {
		t.Fatal("theme unchanged after persisting a different preset")
	}
}

func TestThemeSettingsEscRevertsPreviewWithoutPersisting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.settings.saving = widget.NewPreferenceSaving(cfg.PreferencesFile())
	h.m.width, h.m.height = 88, 18
	originalTheme := h.m.theme
	originalThemeName := h.m.settings.prefs.ThemeName

	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyDown})
	if *h.m.theme == *originalTheme {
		t.Fatal("moving selection did not change live preview theme")
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyEsc})
	if h.overlayOpen(overlayTheme) {
		t.Fatal("themeSettings.open after esc = true, want false")
	}
	if *h.m.theme != *originalTheme {
		t.Fatalf("theme after esc = %+v, want reverted original %+v", *h.m.theme, *originalTheme)
	}
	if h.m.settings.prefs.ThemeName != originalThemeName {
		t.Fatal("settings.prefs.ThemeName changed after esc, want unchanged")
	}
	if _, err := os.Stat(cfg.Path); err == nil {
		t.Fatal("config file was written after esc, want no persistence")
	}
}

func TestThemeSettingsAndCommandPaletteAreMutuallyExclusive(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.width, h.m.height = 88, 18

	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayTheme) || h.overlayOpen(overlayPalette) {
		t.Fatalf("expected theme settings open and palette closed; theme=%v palette=%v", h.overlayOpen(overlayTheme), h.overlayOpen(overlayPalette))
	}
}

func TestThemeSettingsRendersAsFullScreenPage(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.width, h.m.height = 88, 24

	if dashboard := h.view(); !strings.Contains(dashboard, "Chat · #alpha") {
		t.Fatalf("dashboard missing chat pane before opening themes:\n%s", dashboard)
	}

	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})

	page := h.view()
	if strings.Contains(page, "Chat · #alpha") {
		t.Fatalf("theme page still renders the chat pane, want a full-screen replacement:\n%s", page)
	}
	if !strings.Contains(page, "🎨 Themes") || !strings.Contains(page, "enter save") {
		t.Fatalf("theme page missing title or key hints:\n%s", page)
	}
	if lines := strings.Split(page, "\n"); len(lines) != h.m.height {
		t.Fatalf("theme page height = %d lines, want %d:\n%s", len(lines), h.m.height, page)
	}
	// The preset list outgrew a single screen, so the page windows it. The
	// window must stay full (no wasted rows) and must always contain the
	// selection, since moving the selection is what previews a palette.
	names := themeSettingsNames()
	visible := 0
	for _, name := range names {
		if strings.Contains(page, name) {
			visible++
		}
	}
	if visible < h.m.height-6 {
		t.Fatalf("theme page shows %d of %d entries on a %d-row page, want the window filled:\n%s", visible, len(names), h.m.height, page)
	}
	if !strings.Contains(page, names[h.m.overlays.themeSettings.selected]+" (active)") {
		t.Fatalf("theme page window does not contain the selected entry %q:\n%s", names[h.m.overlays.themeSettings.selected], page)
	}

	// Every entry is reachable: End scrolls the window to the far end.
	h.press(tea.KeyPressMsg{Code: tea.KeyEnd})
	if end := h.view(); !strings.Contains(end, names[len(names)-1]) {
		t.Fatalf("theme page after end missing the last entry %q:\n%s", names[len(names)-1], end)
	}
}

func TestThemeSettingsHomeEndJumpToListEnds(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.width, h.m.height = 88, 24

	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyEnd})
	names := themeSettingsNames()
	if h.m.overlays.themeSettings.selected != len(names)-1 {
		t.Fatalf("selected after end = %d, want %d", h.m.overlays.themeSettings.selected, len(names)-1)
	}
	last, _ := theme.ResolvePalette(names[len(names)-1], theme.Palette(cfg.UI.ThemeCustom))
	if h.m.theme.Palette != last {
		t.Fatalf("theme after end = %+v, want %+v", *h.m.theme, last)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyHome})
	if h.m.overlays.themeSettings.selected != 0 {
		t.Fatalf("selected after home = %d, want 0", h.m.overlays.themeSettings.selected)
	}
}

// TestThemeSettingsSharesTheListKeys covers FEAT-024: the theme page moves
// through the same list keys as the pickers, so shift+tab steps back and the
// page keys move a window's worth of themes, previewing where they land.
func TestThemeSettingsSharesTheListKeys(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 24)
	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyHome})
	names := themeSettingsNames()

	h.press(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if got := h.m.overlays.themeSettings.selected; got != len(names)-1 {
		t.Fatalf("selected after shift+tab from the first theme = %d, want %d (the last)", got, len(names)-1)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyHome}, tea.KeyPressMsg{Code: tea.KeyPgDown})
	page := h.m.overlays.themeSettings.selected
	if page <= 1 || page >= len(names)-1 {
		t.Fatalf("selected after pgdown from the first theme = %d, want a page down the list", page)
	}
	want, _ := theme.ResolvePalette(names[page], theme.Palette(cfg.UI.ThemeCustom))
	if h.m.theme.Palette != want {
		t.Fatalf("pgdown did not preview %q", names[page])
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if got := h.m.overlays.themeSettings.selected; got != 0 {
		t.Fatalf("selected after pgup = %d, want 0", got)
	}
}

// TestActiveThemeTracksPalette pins that preview, apply, cancel, and closing
// the picker over another overlay keep tokens equal to theme.For(palette).
func TestActiveThemeTracksPalette(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.settings.saving = widget.NewPreferenceSaving(cfg.PreferencesFile())
	h.m.width, h.m.height = 88, 18

	check := func(where string) {
		t.Helper()
		if got, want := h.m.theme.tokens, theme.For(h.m.theme.Palette); got != want {
			t.Fatalf("%s: stored tokens diverged from theme.For(palette)", where)
		}
	}
	check("start")

	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyDown})
	check("preview")

	h.send(tea.KeyPressMsg{Code: tea.KeyEsc})
	check("cancel")

	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyDown})
	h.m = pressAndSave(t, h.m, tea.KeyPressMsg{Code: tea.KeyEnter})
	check("apply")

	h.press(
		tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: tea.KeyDown},
		tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl},
	)
	check("close")
}
