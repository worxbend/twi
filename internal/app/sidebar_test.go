package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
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
	if got, want := model.activeChannelName(), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got, want := alpha.composer.text, "alpha draft"; got != want {
		t.Fatalf("alpha draft after switch = %q, want %q", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "beta draft"; got != want {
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
	if got, want := model.activeChannelName(), "alpha"; got != want {
		t.Fatalf("active channel after switch back = %q, want %q", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "alpha draft"; got != want {
		t.Fatalf("restored alpha draft = %q, want %q", got, want)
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
