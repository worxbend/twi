package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
)

func TestDashboardPanesExposeIconTitlesAndComposerIdentity(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta", "gamma"}
	model := newMockModel("alpha", cfg)
	model.width, model.height = 140, 24
	model.activity.Add(widget.ActivityEntry{Kind: widget.ActivityFollow, Text: "NewViewer followed"})

	plain := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"▤ Chat · #alpha",
		"≡ Channels · 3",
		"↯ Activity · 1",
		"╰─ #alpha · ready ─",
		" ctrl+p palette",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("dashboard missing %q:\n%s", want, plain)
		}
	}
}

func TestModalAndTabPanesExposeIconTitles(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 100, 24
	layout := shellLayout{
		width:   100,
		overlay: paneGeometry{height: 8, contentHeight: 6, framed: true},
		body:    paneGeometry{height: 8, contentHeight: 6, framed: true},
	}

	views := []struct {
		name string
		want string
		view string
	}{
		{name: "command palette", want: "▸ Command Palette", view: commandPaletteView(model, layout)},
		{name: "inspect", want: "⊙ Inspect", view: inspectView(model, layout)},
		{name: "emote picker", want: "◡ Emote Search", view: emotePickerView(model, layout)},
		{name: "category picker", want: "▦ Category Search", view: categoryPickerView(model, layout)},
		{name: "stream info", want: "◎ Stream Info", view: streamInfoView(model, layout)},
		{name: "stream markers", want: "◇ Stream Markers", view: streamMarkersView(model, layout)},
	}
	for _, test := range views {
		if plain := ansi.Strip(test.view); !strings.Contains(plain, test.want) {
			t.Errorf("%s missing title %q:\n%s", test.name, test.want, plain)
		}
	}
}
