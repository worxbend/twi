package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/termtext"
)

func TestLiveShellSidebarSwitchesChannelsAndPreservesDrafts(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("alpha", cfg, client, nil)
	model.width = 88
	model.height = 15

	alpha := model.channels.ensure("alpha")
	beta := model.channels.ensure("beta")
	alpha.status = livechat.ConnectionState{Status: livechat.ConnectionConnected, Channel: "alpha"}
	beta.status = livechat.ConnectionState{Status: livechat.ConnectionDisconnected, Channel: "beta"}
	alpha.composer.text = "alpha draft"
	beta.composer.text = "beta draft"
	beta.timeline.unread = 2
	model.focus = focusChat

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Channels", "> * #alpha", "! #beta 2", "alpha draft"} {
		if !strings.Contains(view, want) {
			t.Fatalf("sidebar view missing %q:\n%s", want, view)
		}
	}

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("channel switch returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelName(model), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got, want := alpha.composer.text, "alpha draft"; got != want {
		t.Fatalf("alpha draft after switch = %q, want %q", got, want)
	}
	if got, want := activeChannelState(model).composer.text, "beta draft"; got != want {
		t.Fatalf("active beta draft = %q, want %q", got, want)
	}
	if got := beta.timeline.unread; got != 0 {
		t.Fatalf("beta unread after activation = %d, want 0", got)
	}
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"> ! #beta", "beta draft"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active beta view missing %q:\n%s", want, view)
		}
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'['})})
	model = updated.(shellModel)
	if got, want := activeChannelName(model), "alpha"; got != want {
		t.Fatalf("active channel after switch back = %q, want %q", got, want)
	}
	if got, want := activeChannelState(model).composer.text, "alpha draft"; got != want {
		t.Fatalf("restored alpha draft = %q, want %q", got, want)
	}
}

func TestSidebarKeepsTheSelectedChannelVisible(t *testing.T) {
	const channelCount = 100
	const selected = 80
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = make([]string, channelCount)
	for i := range cfg.Chat.DefaultChannels {
		cfg.Chat.DefaultChannels[i] = fmt.Sprintf("channel%d", i)
	}
	model := newShellModel("channel0", cfg, nil)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	model = updated.(shellModel)
	model.panes.sidebarSelected = selected

	layout := model.layout()
	if layout.columnContentHeight() >= selected {
		t.Fatalf("test setup: sidebar shows %d rows, so selection %d needs no window", layout.columnContentHeight(), selected)
	}
	sidebar := ansi.Strip(sidebarView(model, layout))
	if !strings.Contains(sidebar, "#channel80") {
		t.Fatalf("sidebar missing selected channel:\n%s", sidebar)
	}
	if strings.Contains(sidebar, "#channel0") {
		t.Fatalf("sidebar rendered a channel above the window:\n%s", sidebar)
	}
	if got := model.statusSnapshot().Channel.Count; got != channelCount {
		t.Fatalf("status channel count = %d, want %d", got, channelCount)
	}

	top := layout.tabBarHeight + layout.statusHeight + 1
	hitSelected := false
	for row := range layout.columnContentHeight() {
		index, _, ok := sidebarRowAtMouse(model, tea.Mouse{X: 2, Y: top + row, Button: tea.MouseLeft}, layout)
		if !ok {
			continue
		}
		state := model.channels.states[model.channels.order[index]]
		if state == nil {
			t.Fatalf("row %d hit index %d with no channel", row, index)
		}
		if state.name == "channel0" {
			t.Fatalf("row %d hit channel0, which is outside the window", row)
		}
		if state.name == "channel80" {
			if index != selected {
				t.Fatalf("channel80 hit index = %d, want %d", index, selected)
			}
			hitSelected = true
		}
	}
	if !hitSelected {
		t.Fatal("no sidebar row hit-tests channel80")
	}
}

func TestSidebarWindowStartKeepsSelectionInView(t *testing.T) {
	tests := []struct {
		name                    string
		total, height, selected int
	}{
		{name: "empty", total: 0, height: 10, selected: 0},
		{name: "list shorter than the pane", total: 4, height: 10, selected: 3},
		{name: "selection at the top", total: 100, height: 10, selected: 0},
		{name: "selection in the middle", total: 100, height: 10, selected: 80},
		{name: "selection at the end", total: 100, height: 10, selected: 99},
		{name: "zero height", total: 100, height: 0, selected: 80},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := sidebarWindowStart(tt.total, tt.height, tt.selected)
			if tt.height <= 0 || tt.total <= tt.height {
				if start != 0 {
					t.Fatalf("start = %d, want 0", start)
				}
				return
			}
			if start < 0 || start+tt.height > tt.total {
				t.Fatalf("window [%d,%d) outside [0,%d)", start, start+tt.height, tt.total)
			}
			if tt.selected < start || tt.selected >= start+tt.height {
				t.Fatalf("selected %d outside window [%d,%d)", tt.selected, start, start+tt.height)
			}
		})
	}
}

func TestMockShellChannelSidebarResponsiveLayouts(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta", "gamma"}
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").status = livechat.ConnectionState{Status: livechat.ConnectionConnected, Channel: "alpha"}
	model.channels.ensure("beta").status = livechat.ConnectionState{Status: livechat.ConnectionDisconnected, Channel: "beta"}
	model.channels.ensure("gamma").status = livechat.ConnectionState{Status: livechat.ConnectionReconnecting, Channel: "gamma"}
	model.channels.ensure("beta").timeline.unread = 3
	model.channels.ensure("gamma").timeline.unread = 1

	for _, tt := range []struct {
		name         string
		width        int
		height       int
		wantSidebar  bool
		wantWideSize bool
	}{
		{name: "narrow", width: 48, height: 10},
		{name: "normal", width: 88, height: 16, wantSidebar: true},
		{name: "wide", width: 124, height: 17, wantSidebar: true, wantWideSize: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			updated, _ := model.Update(tea.WindowSizeMsg{Width: tt.width, Height: tt.height})
			rendered := updated
			layout := rendered.(shellModel).layout()
			view := ansi.Strip(rendered.View().Content)

			assertViewFits(t, view, tt.width, tt.height)
			if (layout.sidebarWidth > 0) != tt.wantSidebar {
				t.Fatalf("sidebarWidth = %d, want sidebar visible %v:\n%s", layout.sidebarWidth, tt.wantSidebar, view)
			}
			if tt.wantWideSize && layout.sidebarWidth != sidebarWideSize {
				t.Fatalf("wide sidebar width = %d, want %d", layout.sidebarWidth, sidebarWideSize)
			}
			if !tt.wantSidebar {
				if strings.Contains(view, "Channels") {
					t.Fatalf("narrow view rendered full sidebar:\n%s", view)
				}
				for _, want := range []string{"#alpha connected", "channels=3", "unread=4"} {
					if !strings.Contains(view, want) {
						t.Fatalf("narrow view missing collapsed channel state %q:\n%s", want, view)
					}
				}
				return
			}
			for _, want := range []string{"Channels", "> * #alpha", "! #beta 3", "~ #gamma 1"} {
				if !strings.Contains(view, want) {
					t.Fatalf("%s sidebar view missing %q:\n%s", tt.name, want, view)
				}
			}
		})
	}
}

func TestSidebarCloseAffordanceAlignsWithMouseHitTest(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(90, 16)
	h.m.focus = focusSidebar
	h.m.panes.sidebarSelected = 0
	layout := h.m.layout()

	lines := strings.Split(ansi.Strip(sidebarView(h.m, layout)), "\n")
	if len(lines) < 2 {
		t.Fatalf("sidebar lines = %d, want >= 2", len(lines))
	}
	rowLine := lines[1]
	idx := strings.Index(rowLine, sidebarCloseAffordance)
	if idx < 0 {
		t.Fatalf("selected sidebar row missing close affordance: %q", rowLine)
	}
	glyphStart := termtext.Width(rowLine[:idx])
	glyphWidth := termtext.Width(sidebarCloseAffordance)
	rowY := layout.tabBarHeight + layout.statusHeight + 1

	for x := range layout.sidebarWidth {
		_, closeHit, ok := sidebarRowAtMouse(h.m, tea.Mouse{X: x, Y: rowY, Button: tea.MouseLeft}, layout)
		if !ok {
			t.Fatalf("x=%d not recognized as sidebar row", x)
		}
		wantClose := x >= glyphStart && x < glyphStart+glyphWidth
		if closeHit != wantClose {
			t.Fatalf("x=%d closeHit=%v, want %v (glyph [%d,%d) in %q)", x, closeHit, wantClose, glyphStart, glyphStart+glyphWidth, rowLine)
		}
	}
}

func TestSidebarNarrowWidthAndOverlayClampedWidth(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	state := h.channel("alpha")

	for _, width := range []int{-1, 0, 1, 2, 3, 20} {
		for _, showClose := range []bool{false, true} {
			line := sidebarChannelLine(h.m, state, true, width, showClose)
			plain := ansi.Strip(line)
			wantWidth := max(width, 0)
			if got := termtext.Width(plain); got != wantWidth {
				t.Fatalf("width=%d showClose=%v rendered width %d, want %d (%q)", width, showClose, got, wantWidth, plain)
			}
			hasClose := strings.Contains(plain, sidebarCloseAffordance)
			wantClose := showClose && width >= termtext.Width(sidebarCloseAffordance)
			if hasClose != wantClose {
				t.Fatalf("width=%d showClose=%v hasClose=%v, want %v (%q)", width, showClose, hasClose, wantClose, plain)
			}
		}
	}

	h.m.focus = focusSidebar
	h.m.panes.sidebarSelected = 0
	narrowLayout := shellLayout{tabBarHeight: 1, statusHeight: 1, sidebarWidth: 3, chat: paneGeometry{height: 5, contentHeight: 3}}
	for x := range narrowLayout.sidebarWidth {
		_, closeHit, _ := sidebarRowAtMouse(h.m, tea.Mouse{X: x, Y: 3, Button: tea.MouseLeft}, narrowLayout)
		if closeHit {
			t.Fatalf("narrow sidebarWidth=3 hit close at x=%d", x)
		}
	}

	h.m.width = 0
	zeroLayout := shellLayout{width: 0, overlay: paneGeometry{height: 4, contentHeight: 2, framed: true}}
	gotWidth := 0
	_ = renderOverlayPane(h.m, zeroLayout, overlayPaneSpec{
		title: "Test",
		pane:  zeroLayout.overlay,
		lines: func(w, h int) []string {
			gotWidth = w
			return []string{"ok"}
		},
	})
	if gotWidth < 1 {
		t.Fatalf("renderOverlayPane passed width %d, want >= 1", gotWidth)
	}
}
