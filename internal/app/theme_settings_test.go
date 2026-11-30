package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

func TestThemeSettingsOpensPreviewsAndPersists(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	model := newMockModel("alpha", cfg)
	model.settings.saving = newPreferenceSaving(cfg.PreferencesFile())
	model.width, model.height = 88, 18
	originalTheme := model.theme

	updated, cmd := model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("open theme settings returned command %#v, want nil", cmd)
	}
	if model.overlays.active != overlayTheme {
		t.Fatal("themeSettings.open = false, want true")
	}
	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "Theme") || !strings.Contains(view, "claude (active)") {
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
	for model.overlays.themeSettings.selected != nordIndex {
		updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		model = updated.(shellModel)
	}
	if model.theme.Palette != theme.Presets()["nord"] {
		t.Fatalf("live preview theme = %+v, want nord preset", model.theme)
	}
	if model.settings.prefs.ThemeName == "nord" {
		t.Fatal("settings.prefs.ThemeName changed before persisting, want unchanged until enter")
	}

	model = pressAndSave(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.overlays.active == overlayTheme {
		t.Fatal("themeSettings.open after enter = true, want false")
	}
	if model.settings.prefs.ThemeName != "nord" {
		t.Fatalf("settings.prefs.ThemeName after persist = %q, want nord", model.settings.prefs.ThemeName)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", cfg.Path, err)
	}
	if !strings.Contains(string(data), `theme_name = "nord"`) {
		t.Fatalf("persisted config missing theme_name = nord:\n%s", data)
	}
	if originalTheme == model.theme {
		t.Fatal("theme unchanged after persisting a different preset")
	}
}

func TestThemeSettingsEscRevertsPreviewWithoutPersisting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	model := newMockModel("alpha", cfg)
	model.settings.saving = newPreferenceSaving(cfg.PreferencesFile())
	model.width, model.height = 88, 18
	originalTheme := model.theme
	originalThemeName := model.settings.prefs.ThemeName

	updated, _ := model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model = updated.(shellModel)
	if model.theme == originalTheme {
		t.Fatal("moving selection did not change live preview theme")
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if model.overlays.active == overlayTheme {
		t.Fatal("themeSettings.open after esc = true, want false")
	}
	if model.theme != originalTheme {
		t.Fatalf("theme after esc = %+v, want reverted original %+v", model.theme, originalTheme)
	}
	if model.settings.prefs.ThemeName != originalThemeName {
		t.Fatal("settings.prefs.ThemeName changed after esc, want unchanged")
	}
	if _, err := os.Stat(cfg.Path); err == nil {
		t.Fatal("config file was written after esc, want no persistence")
	}
}

func TestThemeSettingsAndCommandPaletteAreMutuallyExclusive(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if model.overlays.active != overlayTheme || model.overlays.active == overlayPalette {
		t.Fatalf("expected theme settings open and palette closed; theme=%v palette=%v", model.overlays.active == overlayTheme, model.overlays.active == overlayPalette)
	}
}

func TestThemeSettingsRendersAsFullScreenPage(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 24

	dashboard := ansi.Strip(model.View().Content)
	if !strings.Contains(dashboard, "Chat · #alpha") {
		t.Fatalf("dashboard missing chat pane before opening themes:\n%s", dashboard)
	}

	updated, _ := model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)

	page := ansi.Strip(model.View().Content)
	if strings.Contains(page, "Chat · #alpha") {
		t.Fatalf("theme page still renders the chat pane, want a full-screen replacement:\n%s", page)
	}
	if !strings.Contains(page, "🎨 Themes") || !strings.Contains(page, "enter save") {
		t.Fatalf("theme page missing title or key hints:\n%s", page)
	}
	if lines := strings.Split(page, "\n"); len(lines) != model.height {
		t.Fatalf("theme page height = %d lines, want %d:\n%s", len(lines), model.height, page)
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
	if visible < model.height-6 {
		t.Fatalf("theme page shows %d of %d entries on a %d-row page, want the window filled:\n%s", visible, len(names), model.height, page)
	}
	if !strings.Contains(page, names[model.overlays.themeSettings.selected]+" (active)") {
		t.Fatalf("theme page window does not contain the selected entry %q:\n%s", names[model.overlays.themeSettings.selected], page)
	}

	// Every entry is reachable: End scrolls the window to the far end.
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	model = updated.(shellModel)
	if end := ansi.Strip(model.View().Content); !strings.Contains(end, names[len(names)-1]) {
		t.Fatalf("theme page after end missing the last entry %q:\n%s", names[len(names)-1], end)
	}
}

func TestThemeSettingsHomeEndJumpToListEnds(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 24

	updated, _ := model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	model = updated.(shellModel)
	names := themeSettingsNames()
	if model.overlays.themeSettings.selected != len(names)-1 {
		t.Fatalf("selected after end = %d, want %d", model.overlays.themeSettings.selected, len(names)-1)
	}
	last, _ := theme.ResolvePalette(names[len(names)-1], theme.Palette(cfg.UI.ThemeCustom))
	if model.theme.Palette != last {
		t.Fatalf("theme after end = %+v, want %+v", model.theme, last)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	model = updated.(shellModel)
	if model.overlays.themeSettings.selected != 0 {
		t.Fatalf("selected after home = %d, want 0", model.overlays.themeSettings.selected)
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
	model := newMockModel("alpha", cfg)
	model.settings.saving = newPreferenceSaving(cfg.PreferencesFile())
	model.width, model.height = 88, 18

	check := func(where string) {
		t.Helper()
		if got, want := model.theme.tokens, theme.For(model.theme.Palette); got != want {
			t.Fatalf("%s: stored tokens diverged from theme.For(palette)", where)
		}
	}
	check("start")

	updated, _ := model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model = updated.(shellModel)
	check("preview")

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	check("cancel")

	updated, _ = model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model = updated.(shellModel)
	model = pressAndSave(t, model, tea.KeyPressMsg{Code: tea.KeyEnter})
	check("apply")

	updated, _ = model.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	check("close")
}
