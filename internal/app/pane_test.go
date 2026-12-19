package app

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

func TestRenderPaneMatchesLipgloss(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	styledLine := widget.StyledText("hello", model.theme.Accent, model.theme.Surface, true) + widget.BackgroundSpaces(5, model.theme.Surface)
	wideLine := widget.StyledText("視聴者😀ab", model.theme.Foreground, model.theme.Surface, false)
	tests := []struct {
		name     string
		spec     chrome.PaneSpec
		wantFast bool
	}{
		{"plain padding 1", chrome.PaneSpec{Width: 14, ContentHeight: 2, Padding: 1, Content: "0123456789\nabcdefghij"}, true},
		{"ansi focused no pad", chrome.PaneSpec{Width: 12, ContentHeight: 2, Padding: 0, Focused: true, Content: styledLine + "\n" + wideLine}, true},
		{"padding 2", chrome.PaneSpec{Width: 16, ContentHeight: 1, Padding: 2, Content: styledLine}, true},
		{"short line fallback", chrome.PaneSpec{Width: 14, ContentHeight: 2, Padding: 1, Content: "short\n0123456789"}, false},
		{"line count fallback", chrome.PaneSpec{Width: 14, ContentHeight: 3, Padding: 1, Content: "0123456789\nabcdefghij"}, false},
		{"tabs fallback", chrome.PaneSpec{Width: 14, ContentHeight: 1, Padding: 1, Content: "a\tbcdefghi"}, false},
		{"zero height fallback", chrome.PaneSpec{Width: 14, ContentHeight: 0, Padding: 1, Content: ""}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rail, frame := model.theme.Accent, model.theme.tokens.Border
			if tc.spec.Focused {
				frame = rail
			}
			style := chrome.PaneBodyStyleFor(tc.spec, paneLook(model), rail, frame)
			gotFast, ok := chrome.RenderPaneBodyFast(tc.spec.Content, style)
			if ok != tc.wantFast {
				t.Fatalf("RenderPaneBodyFast ok = %v, want %v", ok, tc.wantFast)
			}
			want := chrome.RenderPaneBodyLipgloss(tc.spec.Content, style)
			if got := chrome.RenderPaneBody(tc.spec.Content, style); got != want {
				t.Fatalf("RenderPaneBody mismatch:\ngot  %q\nwant %q", got, want)
			}
			if ok && gotFast != want {
				t.Fatalf("RenderPaneBodyFast mismatch:\ngot  %q\nwant %q", gotFast, want)
			}
		})
	}
}

func TestRenderPanePreservesDimensionsAndAddsIconTitle(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	view := renderPane(model, chrome.PaneSpec{
		Icon:          "▤",
		Title:         "Chat · #alpha",
		Content:       fitBlock("hello", 26, 3),
		Width:         30,
		ContentHeight: 3,
		Padding:       1,
		Accent:        model.theme.Accent,
		Focused:       true,
	})

	if got, want := lineCount(view), 5; got != want {
		t.Fatalf("pane height = %d, want %d:\n%s", got, want, view)
	}
	for number, line := range strings.Split(view, "\n") {
		if got := lipgloss.Width(line); got != 30 {
			t.Fatalf("pane line %d width = %d, want 30:\n%s", number+1, got, view)
		}
	}
	plain := ansi.Strip(view)
	for _, want := range []string{"▤ Chat · #alpha", "hello", "╭", "╮", "╰", "╯"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("pane missing %q:\n%s", want, view)
		}
	}
}

func TestFocusedPaneChromeAnimatesFromSharedFrame(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	spec := chrome.PaneSpec{Icon: "▤", Title: "Chat", Width: 24, ContentHeight: 1, Accent: model.theme.Accent, Focused: true}
	model.frames.lastFrameAt = time.UnixMilli(1600)
	first := renderPane(model, spec)
	model.frames.lastFrameAt = time.UnixMilli(1800)
	second := renderPane(model, spec)
	if first == second {
		t.Fatal("focused pane chrome did not animate with the shared frame clock")
	}
	if lipgloss.Width(first) != lipgloss.Width(second) {
		t.Fatal("focused pane animation changed rendered width")
	}
}

func TestChatPaneChromeIsStaticWhenNotFocused(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 22
	model.focus = focusSidebar
	layout := model.layout()

	model.frames.lastFrameAt = time.UnixMilli(1600)
	first := chatView(model, layout)
	model.frames.lastFrameAt = time.UnixMilli(1800)
	second := chatView(model, layout)
	if first != second {
		t.Fatal("unfocused chat pane chrome changed with the shared frame clock; want a static border and title")
	}
}

// TestChatPaneChromeAnimatesWhenFocused guards the chat pane's own
// paneSpec.focused wiring specifically: chatView used to omit that field
// entirely, so the chat pane's border and title never lit up or shimmered
// on focus at all, unlike every other pane (see
// TestFocusedPaneChromeAnimatesFromSharedFrame).
func TestChatPaneChromeAnimatesWhenFocused(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 22
	model.focus = focusChat
	layout := model.layout()

	model.frames.lastFrameAt = time.UnixMilli(1600)
	first := chatView(model, layout)
	model.frames.lastFrameAt = time.UnixMilli(1800)
	second := chatView(model, layout)
	if first == second {
		t.Fatal("focused chat pane chrome did not animate with the shared frame clock")
	}
}

func TestCanvasBackgroundIsDarkerThanThemeBackground(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	if got := canvasBackground(model); got == model.theme.Background {
		t.Fatalf("canvas background = pane base %q, want a darker derived color", got)
	}
}

func accentProbePalette() theme.Palette {
	return theme.Palette{
		Background: "#111111",
		Foreground: "#eeeeee",
		Accent:     "#0000ff",
		Muted:      "#888888",
		Border:     "#444444",
		Surface:    "#222222",
		Warning:    "#ffff00",
		Error:      "#ff0000",
		Success:    "#00ff00",
	}
}

func TestPaneFramesUseAccentNotStatusColours(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 140, 24
	setTheme(&model, accentProbePalette())
	layout := model.layout()
	if layout.sidebarWidth == 0 {
		layout.sidebarWidth = 24
	}
	if layout.activityWidth == 0 {
		layout.activityWidth = 24
	}
	overlay := shellLayout{
		width:         model.width,
		overlay:       paneGeometry{height: 8, contentHeight: 6, framed: true},
		body:          paneGeometry{height: 8, contentHeight: 6, framed: true},
		chat:          layout.chat,
		chatWidth:     layout.chatWidth,
		sidebarWidth:  layout.sidebarWidth,
		activityWidth: layout.activityWidth,
	}
	accentCorner := widget.StyledText("╭", model.theme.Accent, canvasBackground(model), true)
	views := []struct {
		name string
		view string
	}{
		{name: "chat", view: chatView(model, overlay)},
		{name: "sidebar", view: sidebarView(model, overlay)},
		{name: "activity", view: activityLogView(model, overlay)},
		{name: "emote picker", view: emotePickerView(model, overlay)},
		{name: "category picker", view: categoryPickerView(model, overlay)},
		{name: "inspect", view: inspectView(model, overlay)},
		{name: "channel picker", view: channelPickerView(model, overlay)},
		{name: "stream info", view: streamInfoView(model, overlay)},
		{name: "stream markers", view: streamMarkersView(model, overlay)},
		{name: "command palette", view: commandPaletteView(model, overlay)},
		{name: "themes", view: themeSettingsPageView(model)},
	}
	for _, status := range []string{model.theme.Error, model.theme.Warning, model.theme.Success} {
		corner := widget.StyledText("╭", status, canvasBackground(model), true)
		for _, view := range views {
			line, _, _ := strings.Cut(view.view, "\n")
			if strings.Contains(line, corner) {
				t.Errorf("%s frame corner uses status colour %s", view.name, status)
			}
		}
	}
	for _, view := range views {
		line, _, _ := strings.Cut(view.view, "\n")
		if !strings.Contains(line, accentCorner) {
			t.Errorf("%s frame corner is not Accent", view.name)
		}
	}
}

func TestChatPaneUsesChatGlyph(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(88, 22)
	if !strings.Contains(h.view(), chrome.PaneIcon(chrome.PaneChat)+" Chat") {
		t.Fatalf("chat title did not use its glyph:\n%s", h.view())
	}
}
