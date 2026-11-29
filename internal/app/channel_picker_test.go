package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

// openChannelPickerModel builds a shell with the channel picker open over a
// known row list: one open channel plus two follows.
func openChannelPickerModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha"}
	model := newMockModel("alpha", cfg)
	model.width, model.height = 96, 24
	model.followedChannelList = []broadcast.FollowedChannel{
		{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"},
		{BroadcasterLogin: "delta", BroadcasterName: "Delta Streams"},
	}
	model.overlays.active = overlayChannels
	return model
}

func TestChannelPickerKeyWrapsSelectionAroundTheEntryList(t *testing.T) {
	model := openChannelPickerModel(t)
	last := len(model.channelPickerEntries()) - 1
	if last < 1 {
		t.Fatalf("picker shows %d entries, want at least 2 for a wrap test", last+1)
	}

	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if model.overlays.channelPicker.selected != last {
		t.Fatalf("up from the first row = %d, want %d (the last row)", model.overlays.channelPicker.selected, last)
	}
	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("down from the last row = %d, want 0", model.overlays.channelPicker.selected)
	}
	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if model.overlays.channelPicker.selected != 1 {
		t.Fatalf("tab = %d, want 1 (tab moves like down)", model.overlays.channelPicker.selected)
	}
}

func TestChannelPickerTypingFiltersAndReturnsToTheTopRow(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.selected = 2

	for _, r := range "gam" {
		model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	if model.overlays.channelPicker.query != "gam" {
		t.Fatalf("query = %q, want %q", model.overlays.channelPicker.query, "gam")
	}
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("selected after typing = %d, want 0", model.overlays.channelPicker.selected)
	}
	entries := model.channelPickerEntries()
	if len(entries) == 0 || entries[0].login != "gamma" {
		t.Fatalf("filtered entries = %#v, want gamma first", entries)
	}
}

// TestChannelPickerBackspaceRemovesAWholeRune guards the switch this picker
// made from trimming the query by bytes (utf8.DecodeLastRuneInString) to
// trimming it by runes: for any text a query can hold, the two agree.
func TestChannelPickerBackspaceRemovesAWholeRune(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.query = "日本語"

	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if model.overlays.channelPicker.query != "日本" {
		t.Fatalf("query after backspace = %q, want %q", model.overlays.channelPicker.query, "日本")
	}
	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if model.overlays.channelPicker.query != "日" {
		t.Fatalf("query after ctrl+h = %q, want %q", model.overlays.channelPicker.query, "日")
	}
	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if model.overlays.channelPicker.query != "" {
		t.Fatalf("query after ctrl+u = %q, want empty", model.overlays.channelPicker.query)
	}
}

// TestChannelPickerSpaceTypesIntoTheQuery matters because space is the shell's
// leader key everywhere else: inside this picker it has to reach the query,
// since Twitch display names may contain spaces.
func TestChannelPickerSpaceTypesIntoTheQuery(t *testing.T) {
	model := openChannelPickerModel(t)
	for _, r := range "delta" {
		model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	if model.overlays.channelPicker.query != "delta " {
		t.Fatalf("query after space = %q, want %q", model.overlays.channelPicker.query, "delta ")
	}
	entries := model.channelPickerEntries()
	if len(entries) == 0 || entries[0].display != "Delta Streams" {
		t.Fatalf("entries for %q = %#v, want the display name match first", model.overlays.channelPicker.query, entries)
	}
}

// TestChannelPickerClampsAnOutOfRangeSelection covers FEAT-004. A highlight
// left past the end of the list (a click in the pane, then a shorter list) is
// drawn on the last row, so every key acts from there as the palette's does.
// Before, this picker left the index alone: an ignored key kept it out of
// range, up jumped to the first row, and enter cancelled instead of opening
// the highlighted channel.
func TestChannelPickerClampsAnOutOfRangeSelection(t *testing.T) {
	entries := openChannelPickerModel(t).channelPickerEntries()
	last := len(entries) - 1
	beyond := len(entries) + 50
	tests := []struct {
		name string
		key  tea.KeyPressMsg
		want int
	}{
		{name: "an ignored key", key: tea.KeyPressMsg{Code: tea.KeyLeft}, want: last},
		{name: "up moves from the drawn row", key: tea.KeyPressMsg{Code: tea.KeyUp}, want: last - 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			model := openChannelPickerModel(t)
			model.overlays.channelPicker.selected = beyond
			model, _ = model.handleChannelPickerKey(test.key)
			if got := model.overlays.channelPicker.selected; got != test.want {
				t.Fatalf("selected = %d, want %d", got, test.want)
			}
		})
	}
}

// TestChannelPickerEnterOpensTheDrawnRow covers FEAT-004's commit half: enter
// on an out-of-range highlight opens the last row, where it is drawn.
func TestChannelPickerEnterOpensTheDrawnRow(t *testing.T) {
	model := openChannelPickerModel(t)
	entries := model.channelPickerEntries()
	model.overlays.channelPicker.selected = len(entries) + 50

	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.overlays.active == overlayChannels {
		t.Fatal("channel picker still open after enter, want closed")
	}
	if got, want := model.activeChannelName(), entries[len(entries)-1].login; got != want {
		t.Fatalf("active channel after enter = %q, want %q (the drawn row)", got, want)
	}
}

func TestChannelPickerEscClosesAndClearsTheQuery(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.query = "gam"

	model, _ = model.handleChannelPickerKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.overlays.active == overlayChannels || model.overlays.channelPicker.query != "" {
		t.Fatalf("picker after esc = %#v, want closed and empty", model.overlays.channelPicker)
	}
}

// TestClampChannelPickerSelectionPullsTheHighlightBackIn covers the clamp
// when the follow list arrives and changes the rows underneath a highlight
// that was set before it.
func TestClampChannelPickerSelectionPullsTheHighlightBackIn(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.selected = 99
	model.clampChannelPickerSelection()
	if want := len(model.channelPickerEntries()) - 1; model.overlays.channelPicker.selected != want {
		t.Fatalf("selected after clamp = %d, want %d", model.overlays.channelPicker.selected, want)
	}

	model.overlays.channelPicker.selected = -3
	model.clampChannelPickerSelection()
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("selected after clamping a negative index = %d, want 0", model.overlays.channelPicker.selected)
	}
}

// TestChannelPickerViewGolden pins whole frames of the open picker with 0, 1
// and 4 follows. Regenerate only for a deliberate visual change:
//
//	go test ./internal/app -run TestChannelPickerViewGolden -update
func TestChannelPickerViewGolden(t *testing.T) {
	// Sequential: the time.Local swap is not safe beside parallel tests.
	saved := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = saved })

	follows := []broadcast.FollowedChannel{
		{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"},
		{BroadcasterLogin: "delta", BroadcasterName: "Delta Streams"},
		{BroadcasterLogin: "epsilon", BroadcasterName: "epsilon"},
		{BroadcasterLogin: "zeta", BroadcasterName: "Zeta"},
	}
	for _, count := range []int{0, 1, 4} {
		name := fmt.Sprintf("channel-picker-follows-%d", count)
		t.Run(name, func(t *testing.T) {
			cfg := config.Default()
			cfg.UI.AnimationMode = "off"
			cfg.Chat.DefaultChannels = []string{"alpha"}
			h := newMockHarness(t, "alpha", cfg, nil)
			h.resize(96, 24)
			h.m.followedChannelList = follows[:count]
			h.m.overlays.active = overlayChannels

			assertViewGolden(t, filepath.Join("testdata", "views", name+".txt"), h.view())
		})
	}
}
