package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

// TestCategoryPickerReopenInvalidatesInFlightSearch guards the generation
// bump on open/close: both used to reset the generation to zero, so a search
// started by a previous open (still generation 0, no typing involved) matched
// the reopened picker's generation and overwrote its state.
func TestCategoryPickerReopenInvalidatesInFlightSearch(t *testing.T) {
	model := newMockModel("example", config.Default())
	useBroadcast(&model, "", broadcast.Ports{
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Old Game": {ID: "1", Name: "Old Game"},
			"Fortnite": {ID: "33214", Name: "Fortnite"},
		}},
	})
	loadStreamInfo(&model, broadcast.ChannelInfo{GameName: "Old Game", GameID: "1"})

	stale := openCategoryPicker(&model)().(categoryPickerResultsMsg)

	// Close, change the category, reopen: the first open's search is still in
	// flight and must not overwrite the new session's results.
	updated, _ := handleCategoryPickerKey(model, tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated
	setStreamInfoCategory(&model, "Fortnite", "33214")
	fresh := openCategoryPicker(&model)().(categoryPickerResultsMsg)
	onCategoryPickerResults(&model, stale)
	if len(model.overlays.categoryPicker.results) != 0 {
		t.Fatalf("results = %#v after stale response from a previous open, want empty", model.overlays.categoryPicker.results)
	}
	onCategoryPickerResults(&model, fresh)
	if len(model.overlays.categoryPicker.results) != 1 || model.overlays.categoryPicker.results[0].Name != "Fortnite" {
		t.Fatalf("results = %#v, want [Fortnite] from the current open", model.overlays.categoryPicker.results)
	}
}

// TestCategoryPickerSearchesOnlyWhenTheQueryChanges covers the shared key
// handling the picker now uses: moving the highlight, or a backspace with
// nothing left to delete, schedules no search.
func TestCategoryPickerSearchesOnlyWhenTheQueryChanges(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	useBroadcast(&h.m, "", broadcast.Ports{Games: &appFakeGameLookup{}})
	h.run(openCategoryPicker(&h.m))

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
}

// TestCategoryPickerEnterCommitsTheDrawnRow covers FEAT-004: enter on a
// highlight past the end of the results commits the last result, where the
// highlight is drawn. It used to fall back to the pinned "(no category)" row
// and clear the category.
func TestCategoryPickerEnterCommitsTheDrawnRow(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	loadStreamInfo(&h.m, broadcast.ChannelInfo{GameName: "Art", GameID: "1"})
	openOverlay(&h.m, overlayCategory)
	h.m.overlays.categoryPicker.results = []broadcast.Game{{ID: "1", Name: "Art"}, {ID: "2", Name: "Chess"}}
	h.m.overlays.categoryPicker.selected = 9

	h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got, want := streamInfoValue(h.m, streamInfoFieldCategory), "Chess"; got != want {
		t.Fatalf("category after enter = %q, want %q (the drawn row)", got, want)
	}
}

// TestCategoryPickerEscInvalidatesInFlightWork covers the same bump on the
// close path alone: a debounce tick and a search response scheduled while the
// picker was open must both be discarded once esc closes it.
func TestCategoryPickerEscInvalidatesInFlightWork(t *testing.T) {
	model := newMockModel("example", config.Default())
	useBroadcast(&model, "", broadcast.Ports{
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Fortnite": {ID: "33214", Name: "Fortnite"},
		}},
	})
	loadStreamInfo(&model, broadcast.ChannelInfo{GameName: "Fortnite", GameID: "33214"})

	inFlight := openCategoryPicker(&model)().(categoryPickerResultsMsg)

	// Type to schedule a debounce, then close before either lands.
	updated, debounceCmd := handleCategoryPickerKey(model, tea.KeyPressMsg{Text: string([]rune{'s'})})
	model = updated
	pendingDebounce := debounceCmd().(categoryPickerDebounceMsg)
	updated, _ = handleCategoryPickerKey(model, tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated

	cmd := onCategoryPickerDebounce(&model, pendingDebounce)
	if cmd != nil {
		t.Fatal("debounce from a closed picker triggered a search, want nil")
	}
	onCategoryPickerResults(&model, inFlight)
	if len(model.overlays.categoryPicker.results) != 0 {
		t.Fatalf("results = %#v after response from a closed picker, want empty", model.overlays.categoryPicker.results)
	}
}
