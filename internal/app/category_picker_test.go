package app

import (
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

// TestCategoryPickerReopenInvalidatesInFlightSearch guards the generation
// bump on open/close: both used to reset the generation to zero, so a search
// started by a previous open (still generation 0, no typing involved) matched
// the reopened picker's generation and overwrote its state.
func TestCategoryPickerReopenInvalidatesInFlightSearch(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	useBroadcast(&h.m, "123", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{GameName: "Old Game", GameID: "1"}},
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Old Game": {ID: "1", Name: "Old Game"},
			"Fortnite": {ID: "33214", Name: "Fortnite"},
		}},
	})
	h.run(h.press(keyStreamInfoTab))
	h.press(tea.KeyPressMsg{Code: tea.KeyDown})

	stale := h.press(keyEnter)().(categoryPickerResultsMsg)

	// Close, change the category, reopen: the first open's search is still in
	// flight and must not overwrite the new session's results.
	h.press(keyEsc)
	setStreamInfoCategory(&h.m, "Fortnite", "33214")
	fresh := h.press(keyEnter)().(categoryPickerResultsMsg)
	h.send(stale)
	if got := categoryPickerResults(h.m); len(got) != 0 {
		t.Fatalf("results = %#v after stale response from a previous open, want empty", got)
	}
	h.send(fresh)
	if got := categoryPickerResults(h.m); len(got) != 1 || got[0].Name != "Fortnite" {
		t.Fatalf("results = %#v, want [Fortnite] from the current open", got)
	}
}

// TestCategoryPickerSearchesOnlyWhenTheQueryChanges covers the shared key
// handling the picker now uses: moving the highlight, or a backspace with
// nothing left to delete, schedules no search.
func TestCategoryPickerSearchesOnlyWhenTheQueryChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newMockHarness(t, "example", config.Default(), nil)
		useBroadcast(&h.m, "123", broadcast.Ports{
			Channels: &appFakeChannelManager{},
			Games:    &appFakeGameLookup{},
		})
		h.run(h.press(keyStreamInfoTab))
		h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)

		if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyDown}); cmd != nil {
			t.Fatal("down scheduled a command, want none")
		}
		if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyBackspace}); cmd != nil {
			t.Fatal("backspace on an empty query scheduled a command, want none")
		}
		cmd := h.press(tea.KeyPressMsg{Text: "a"})
		if cmd == nil {
			t.Fatal("typing scheduled no search, want a debounce")
		}
		if _, ok := cmd().(categoryPickerDebounceMsg); !ok {
			t.Fatal("typing did not schedule the debounce tick")
		}
	})
}

// TestCategoryPickerEnterCommitsTheDrawnRow covers FEAT-004: enter on a
// highlight past the end of the results commits the last result, where the
// highlight is drawn. It used to fall back to the pinned "(no category)" row
// and clear the category.
func TestCategoryPickerEnterCommitsTheDrawnRow(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	useBroadcast(&h.m, "123", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{GameName: "Art", GameID: "1"}},
		Games:    &appFakeGameLookup{},
	})
	h.run(h.press(keyStreamInfoTab))
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)
	setCategoryPickerResults(&h.m, []broadcast.Game{{ID: "1", Name: "Art"}, {ID: "2", Name: "Chess"}}, 9)

	h.press(keyEnter)
	if got, want := streamInfoValue(h.m, streamInfoFieldCategory), "Chess"; got != want {
		t.Fatalf("category after enter = %q, want %q (the drawn row)", got, want)
	}
}

// TestCategoryPickerEscInvalidatesInFlightWork covers the same bump on the
// close path alone: a debounce tick and a search response scheduled while the
// picker was open must both be discarded once esc closes it.
func TestCategoryPickerEscInvalidatesInFlightWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newMockHarness(t, "example", config.Default(), nil)
		useBroadcast(&h.m, "123", broadcast.Ports{
			Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{GameName: "Fortnite", GameID: "33214"}},
			Games: &appFakeGameLookup{games: map[string]broadcast.Game{
				"Fortnite": {ID: "33214", Name: "Fortnite"},
			}},
		})
		h.run(h.press(keyStreamInfoTab))
		h.press(tea.KeyPressMsg{Code: tea.KeyDown})

		inFlight := h.press(keyEnter)().(categoryPickerResultsMsg)

		// Type to schedule a debounce, then close before either lands.
		pending := h.press(tea.KeyPressMsg{Text: "s"})().(categoryPickerDebounceMsg)
		h.press(keyEsc)

		if cmd := h.send(pending); cmd != nil {
			t.Fatal("debounce from a closed picker triggered a search, want nil")
		}
		h.send(inFlight)
		if got := categoryPickerResults(h.m); len(got) != 0 {
			t.Fatalf("results = %#v after response from a closed picker, want empty", got)
		}
	})
}
