package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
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
	model.followedChannels.Channels = []broadcast.FollowedChannel{
		{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"},
		{BroadcasterLogin: "delta", BroadcasterName: "Delta Streams"},
	}
	model.overlays.active = overlayChannels
	return model
}

func TestChannelPickerKeyWrapsSelectionAroundTheEntryList(t *testing.T) {
	model := openChannelPickerModel(t)
	last := len(channelPickerEntries(model)) - 1
	if last < 1 {
		t.Fatalf("picker shows %d entries, want at least 2 for a wrap test", last+1)
	}

	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyUp})
	if model.overlays.channelPicker.selected != last {
		t.Fatalf("up from the first row = %d, want %d (the last row)", model.overlays.channelPicker.selected, last)
	}
	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyDown})
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("down from the last row = %d, want 0", model.overlays.channelPicker.selected)
	}
	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyTab})
	if model.overlays.channelPicker.selected != 1 {
		t.Fatalf("tab = %d, want 1 (tab moves like down)", model.overlays.channelPicker.selected)
	}
}

func TestChannelPickerTypingFiltersAndReturnsToTheTopRow(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.selected = 2

	for _, r := range "gam" {
		model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Text: string([]rune{r})})
	}
	if model.overlays.channelPicker.query != "gam" {
		t.Fatalf("query = %q, want %q", model.overlays.channelPicker.query, "gam")
	}
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("selected after typing = %d, want 0", model.overlays.channelPicker.selected)
	}
	entries := channelPickerEntries(model)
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

	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if model.overlays.channelPicker.query != "日本" {
		t.Fatalf("query after backspace = %q, want %q", model.overlays.channelPicker.query, "日本")
	}
	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if model.overlays.channelPicker.query != "日" {
		t.Fatalf("query after ctrl+h = %q, want %q", model.overlays.channelPicker.query, "日")
	}
	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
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
		model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeySpace})
	if model.overlays.channelPicker.query != "delta " {
		t.Fatalf("query after space = %q, want %q", model.overlays.channelPicker.query, "delta ")
	}
	entries := channelPickerEntries(model)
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
	entries := channelPickerEntries(openChannelPickerModel(t))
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
			model, _ = handleChannelPickerKey(model, test.key)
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
	entries := channelPickerEntries(model)
	model.overlays.channelPicker.selected = len(entries) + 50

	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.overlays.active == overlayChannels {
		t.Fatal("channel picker still open after enter, want closed")
	}
	if got, want := activeChannelName(model), entries[len(entries)-1].login; got != want {
		t.Fatalf("active channel after enter = %q, want %q (the drawn row)", got, want)
	}
}

func TestChannelPickerEscClosesAndClearsTheQuery(t *testing.T) {
	model := openChannelPickerModel(t)
	model.overlays.channelPicker.query = "gam"

	model, _ = handleChannelPickerKey(model, tea.KeyPressMsg{Code: tea.KeyEsc})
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
	clampChannelPickerSelection(&model)
	if want := len(channelPickerEntries(model)) - 1; model.overlays.channelPicker.selected != want {
		t.Fatalf("selected after clamp = %d, want %d", model.overlays.channelPicker.selected, want)
	}

	model.overlays.channelPicker.selected = -3
	clampChannelPickerSelection(&model)
	if model.overlays.channelPicker.selected != 0 {
		t.Fatalf("selected after clamping a negative index = %d, want 0", model.overlays.channelPicker.selected)
	}
}

// TestChannelPickerPageKeysMoveAWindow covers FEAT-024 in a real picker: the
// page keys move the highlight by the rows the strip shows, and end and home
// reach the list's ends.
func TestChannelPickerPageKeysMoveAWindow(t *testing.T) {
	h := pickerPinHarness(t)
	for _, login := range []string{"b1", "b2", "b3", "b4", "b5", "b6", "b7", "b8", "b9", "b10"} {
		h.m.followedChannels.Channels = append(h.m.followedChannels.Channels, broadcast.FollowedChannel{BroadcasterLogin: login})
	}
	h.m.overlays.active = overlayChannels
	count := len(channelPickerEntries(h.m))
	page := h.m.layout().overlay.contentHeight - 1

	h.press(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if got := h.m.overlays.channelPicker.selected; got != page {
		t.Fatalf("selected after pgdown = %d, want %d (one window of entries)", got, page)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyEnd})
	if got := h.m.overlays.channelPicker.selected; got != count-1 {
		t.Fatalf("selected after end = %d, want %d", got, count-1)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyHome})
	if got := h.m.overlays.channelPicker.selected; got != 0 {
		t.Fatalf("selected after home = %d, want 0", got)
	}
}

// countingFollowLookup answers Get Followed Channels with channels (marked
// partial) and err, and counts the requests.
type countingFollowLookup struct {
	channels []broadcast.FollowedChannel
	partial  bool
	err      error
	calls    int
}

func (f *countingFollowLookup) GetFollowedChannels(context.Context, string) (broadcast.FollowedChannelList, error) {
	f.calls++
	return broadcast.FollowedChannelList{Channels: f.channels, Partial: f.partial}, f.err
}

// TestChannelPickerSaysWhenTheFollowListIsPartial covers T-215: a follow
// list cut short by the page cap, a timeout or a pagination guard used to
// read as the whole list. The note survives a reopen, since the cached list
// is still the short one.
func TestChannelPickerSaysWhenTheFollowListIsPartial(t *testing.T) {
	h := pickerPinHarness(t)
	follows := &countingFollowLookup{
		channels: []broadcast.FollowedChannel{{BroadcasterLogin: "gamma"}, {BroadcasterLogin: "delta"}},
		partial:  true,
	}
	useBroadcast(&h.m, "1", broadcast.Ports{FollowedChannels: follows})
	openPicker := []tea.KeyPressMsg{{Code: tea.KeySpace}, {Text: "c"}}

	h.run(h.press(openPicker...))
	if view := h.view(); !strings.Contains(view, "showing first 2 followed channels") {
		t.Fatalf("picker over a partial follow list lacks the partial note:\n%s", view)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyEsc})
	h.run(h.press(openPicker...))

	if view := h.view(); !strings.Contains(view, "showing first 2 followed channels") {
		t.Fatalf("reopened picker lost the partial note:\n%s", view)
	}
}

// A complete follow list needs no note.
func TestChannelPickerShowsNoNoteForACompleteFollowList(t *testing.T) {
	h := pickerPinHarness(t)
	follows := &countingFollowLookup{channels: []broadcast.FollowedChannel{{BroadcasterLogin: "gamma"}}}
	useBroadcast(&h.m, "1", broadcast.Ports{FollowedChannels: follows})

	h.run(h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "c"}))

	if view := h.view(); strings.Contains(view, "showing first") {
		t.Fatalf("picker over a complete follow list shows a partial note:\n%s", view)
	}
}

// TestChannelPickerRetriesTheFollowListAfterAFailure covers FEAT-005: a
// failed fetch used to stick for the session, so every later open showed a
// short list with no explanation, even after `twi login` fixed the cause.
func TestChannelPickerRetriesTheFollowListAfterAFailure(t *testing.T) {
	h := pickerPinHarness(t)
	follows := &countingFollowLookup{err: errors.New("twitch Get Followed Channels returned HTTP 503")}
	useBroadcast(&h.m, "1", broadcast.Ports{FollowedChannels: follows})
	openPicker := []tea.KeyPressMsg{{Code: tea.KeySpace}, {Text: "c"}}

	h.run(h.press(openPicker...))
	h.press(tea.KeyPressMsg{Code: tea.KeyEsc})
	follows.err = nil
	follows.channels = []broadcast.FollowedChannel{{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"}}
	h.run(h.press(openPicker...))

	if follows.calls != 2 {
		t.Fatalf("follow list requested %d times, want 2 (the reopen retries the failed fetch)", follows.calls)
	}
	if view := h.view(); !strings.Contains(view, "#gamma") {
		t.Fatalf("reopened picker lacks the fetched follow:\n%s", view)
	}
}

// TestChannelPickerFetchesTheFollowListOnce keeps the cache: after a
// successful fetch, reopening the picker sends no new request.
func TestChannelPickerFetchesTheFollowListOnce(t *testing.T) {
	h := pickerPinHarness(t)
	follows := &countingFollowLookup{channels: []broadcast.FollowedChannel{{BroadcasterLogin: "gamma"}}}
	useBroadcast(&h.m, "1", broadcast.Ports{FollowedChannels: follows})
	openPicker := []tea.KeyPressMsg{{Code: tea.KeySpace}, {Text: "c"}}

	h.run(h.press(openPicker...))
	h.press(tea.KeyPressMsg{Code: tea.KeyEsc})
	h.run(h.press(openPicker...))

	if follows.calls != 1 {
		t.Fatalf("follow list requested %d times, want 1", follows.calls)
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
			h.m.followedChannels.Channels = follows[:count]
			h.m.overlays.active = overlayChannels

			assertViewGolden(t, filepath.Join("testdata", "views", name+".txt"), h.view())
		})
	}
}
