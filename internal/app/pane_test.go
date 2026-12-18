package app

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestPaintCanvasMatchesLipgloss(t *testing.T) {
	fg, bg := "#F2EDE4", "#16121E"
	ink := newCanvasInk(fg, bg)
	content := "abc\ndef"
	got := paintCanvas(content, 3, 2, ink)
	want := lipgloss.NewStyle().Width(3).Height(2).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render(content)
	if got != want {
		t.Fatalf("paintCanvas = %q, lipgloss = %q", got, want)
	}
	short := paintCanvas("x", 4, 1, ink)
	wantShort := lipgloss.NewStyle().Width(4).Height(1).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render("x")
	if short != wantShort {
		t.Fatalf("short paintCanvas = %q, lipgloss = %q", short, wantShort)
	}
	ansiShort := lipgloss.NewStyle().Foreground(lipgloss.Color("#FF0000")).Render("x")
	gotANSI := paintCanvas(ansiShort, 4, 1, ink)
	wantANSI := lipgloss.NewStyle().Width(4).Height(1).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render(ansiShort)
	if gotANSI != wantANSI {
		t.Fatalf("ansi short paintCanvas = %q, lipgloss = %q", gotANSI, wantANSI)
	}
}

func TestRenderPaneMatchesLipgloss(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	styledLine := widget.StyledText("hello", model.theme.Accent, model.theme.Surface, true) + widget.BackgroundSpaces(5, model.theme.Surface)
	wideLine := widget.StyledText("視聴者😀ab", model.theme.Foreground, model.theme.Surface, false)
	tests := []struct {
		name     string
		spec     paneSpec
		wantFast bool
	}{
		{"plain padding 1", paneSpec{width: 14, contentHeight: 2, padding: 1, content: "0123456789\nabcdefghij"}, true},
		{"ansi focused no pad", paneSpec{width: 12, contentHeight: 2, padding: 0, focused: true, content: styledLine + "\n" + wideLine}, true},
		{"padding 2", paneSpec{width: 16, contentHeight: 1, padding: 2, content: styledLine}, true},
		{"short line fallback", paneSpec{width: 14, contentHeight: 2, padding: 1, content: "short\n0123456789"}, false},
		{"line count fallback", paneSpec{width: 14, contentHeight: 3, padding: 1, content: "0123456789\nabcdefghij"}, false},
		{"tabs fallback", paneSpec{width: 14, contentHeight: 1, padding: 1, content: "a\tbcdefghi"}, false},
		{"zero height fallback", paneSpec{width: 14, contentHeight: 0, padding: 1, content: ""}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rail, frame := model.theme.Accent, model.theme.tokens.Border
			if tc.spec.focused {
				frame = rail
			}
			style := paneBodyStyle(model, tc.spec, rail, frame)
			gotFast, ok := widget.RenderPaneBodyFast(tc.spec.content, style)
			if ok != tc.wantFast {
				t.Fatalf("RenderPaneBodyFast ok = %v, want %v", ok, tc.wantFast)
			}
			want := widget.RenderPaneBodyLipgloss(tc.spec.content, style)
			if got := widget.RenderPaneBody(tc.spec.content, style); got != want {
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
	view := renderPane(model, paneSpec{
		icon:          "▤",
		title:         "Chat · #alpha",
		content:       fitBlock("hello", 26, 3),
		width:         30,
		contentHeight: 3,
		padding:       1,
		accent:        model.theme.Accent,
		focused:       true,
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
	spec := paneSpec{icon: "▤", title: "Chat", width: 24, contentHeight: 1, accent: model.theme.Accent, focused: true}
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

// TestPaneIconsAreSingleCellGlyphs pins the pane title glyph set: one cell
// each, distinct, and from the Arrows, Mathematical Operators and Geometric
// Shapes blocks, which no terminal promotes to a two-cell emoji.
func TestPaneIconsAreSingleCellGlyphs(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 88, 22
	seen := map[string]paneKind{}
	for _, kind := range []paneKind{
		paneChat, paneChannels, paneActivity, paneStreamInfo, paneMarkers,
		paneThemes, paneEmotes, paneCategory, paneInspect, panePalette,
	} {
		icon := model.paneIcon(kind)
		if got := termtext.Width(icon); got != 1 || len([]rune(icon)) != 1 {
			t.Fatalf("paneIcon(%d) = %q width %d, want one single-cell rune", kind, icon, got)
		}
		if r := []rune(icon)[0]; r < 0x2190 || r > 0x25FF || (r > 0x22FF && r < 0x25A0) {
			t.Errorf("paneIcon(%d) = %q (U+%04X), want Arrows, Mathematical Operators or Geometric Shapes", kind, icon, r)
		}
		if other, dup := seen[icon]; dup {
			t.Errorf("paneIcon(%d) = %q, already used by %d", kind, icon, other)
		}
		seen[icon] = kind
	}
	plain := ansi.Strip(chatView(model, model.layout()))
	if !strings.Contains(plain, model.paneIcon(paneChat)+" Chat") {
		t.Fatalf("chat title did not use its glyph:\n%s", plain)
	}
}

func TestPaneTitleLinePreservesResponsiveWidth(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	for width := 1; width <= 60; width++ {
		for _, focused := range []bool{false, true} {
			line := model.paneTitleLine(paneSpec{
				width:   width,
				icon:    "🎮",
				title:   "A deliberately long Unicode title · #δοκιμή",
				accent:  model.theme.Accent,
				focused: focused,
			}, model.theme.Success, model.theme.tokens.Border)
			if got := lipgloss.Width(line); got != width {
				t.Fatalf("title width at width=%d focused=%v = %d, want %d: %q", width, focused, got, width, ansi.Strip(line))
			}
		}
	}
}
