package app

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/broadcast/broadcasttest"
	"github.com/worxbend/twi/internal/config"
)

func TestTabSwitchAltDigitTogglesBetweenChatAndStreamInfo(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(88, 20)

	if !harnessShowsActiveTab(h, " 1 Chat ") {
		t.Fatalf("view missing active chat tab pill:\n%s", h.view())
	}

	h.press(keyStreamInfoTab)
	view := h.view()
	if !harnessShowsActiveTab(h, " 2 Stream Info ") {
		t.Fatalf("view missing active stream-info tab pill:\n%s", view)
	}
	if !strings.Contains(view, "Unavailable") {
		t.Fatalf("view with no channelManager should show unavailable message:\n%s", view)
	}

	h.press(keyChatTab)
	if view := h.view(); !strings.Contains(view, "Message #example") {
		t.Fatalf("view after switching back to chat missing composer:\n%s", view)
	}
}

func TestStreamInfoLoadsAndDisplaysChannelInfo(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "streamer"
	h := newMockHarness(t, "example", cfg, nil)
	h.resize(88, 20)
	useBroadcast(&h.m, "", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{
			BroadcasterID: "123",
			Title:         "Hello world",
			GameName:      "Just Chatting",
			Language:      "en",
			Tags:          []string{"English", "Chill"},
		}},
		Users: &appFakeUserLookup{users: []broadcast.UserIdentity{{UserID: "123", Login: "streamer"}}},
	})

	cmd := h.press(keyStreamInfoTab)
	if cmd == nil {
		t.Fatal("alt+2 returned nil command, want a load command")
	}
	msg := cmd()
	loaded, ok := msg.(streamInfoLoadedMsg)
	if !ok {
		t.Fatalf("command returned %T, want streamInfoLoadedMsg", msg)
	}
	if loaded.err != nil {
		t.Fatalf("streamInfoLoadedMsg.err = %v, want nil", loaded.err)
	}
	if got := knownBroadcasterID(h.m); got != "123" {
		t.Fatalf("broadcasterID = %q, want 123", got)
	}
	h.send(loaded)
	view := h.view()
	// The fields are a key/value table, the values aligned past the
	// longest key.
	for _, want := range []string{
		"> Title     Hello world",
		"  Category  Just Chatting",
		"  Language  en",
		"  Tags      English, Chill",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("stream info view missing %q:\n%s", want, view)
		}
	}
}

func TestStreamInfoLoadFailureSurfacesError(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(88, 20)
	useBroadcast(&h.m, "123", broadcast.Ports{Channels: &appFakeChannelManager{getErr: errors.New("twitch says no")}})

	cmd := h.press(keyStreamInfoTab)
	if cmd == nil {
		t.Fatal("alt+2 returned nil command, want a load command")
	}
	loaded := cmd().(streamInfoLoadedMsg)
	if loaded.err == nil {
		t.Fatal("streamInfoLoadedMsg.err = nil, want error")
	}
	h.send(loaded)
	view := h.view()
	if !strings.Contains(view, "Load failed") || !strings.Contains(view, "twitch says no") {
		t.Fatalf("view missing load error:\n%s", view)
	}
}

func TestStreamInfoEditAndSaveUpdatesOnlyChangedFields(t *testing.T) {
	channelManager := &appFakeChannelManager{info: broadcast.ChannelInfo{
		BroadcasterID: "123",
		Title:         "Old title",
		GameName:      "Old Game",
		Language:      "en",
		Tags:          []string{"Chill"},
	}}
	h := newStreamInfoHarness(t, channelManager)
	h.run(h.press(keyStreamInfoTab))

	// Edit only the title field; category/language/tags stay untouched.
	h.press(keyEnter)
	if !streamInfoEditing(h.m) {
		t.Fatal("editing = false after enter on unedited field, want true")
	}
	h.press(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "New title" {
		h.press(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	h.press(keyEnter)
	if streamInfoEditing(h.m) {
		t.Fatal("editing = true after commit, want false")
	}
	if got := streamInfoValue(h.m, streamInfoFieldTitle); got != "New title" {
		t.Fatalf("title = %q, want %q", got, "New title")
	}

	cmd := h.press(keySave)
	if cmd == nil {
		t.Fatal("ctrl+s returned nil command, want save command")
	}
	saved := cmd().(streamInfoSavedMsg)
	if saved.err != nil {
		t.Fatalf("streamInfoSavedMsg.err = %v, want nil", saved.err)
	}
	h.send(saved)
	if !streamInfoSaved(h.m) {
		t.Fatal("saveOK = false after successful save")
	}
	if !channelManager.modified {
		t.Fatal("ModifyChannelInformation was not called")
	}
	if channelManager.lastUpdate.Title == nil || *channelManager.lastUpdate.Title != "New title" {
		t.Fatalf("update.Title = %v, want \"New title\"", channelManager.lastUpdate.Title)
	}
	if channelManager.lastUpdate.GameID != nil {
		t.Fatalf("update.GameID = %v, want nil (category unchanged)", channelManager.lastUpdate.GameID)
	}
	if channelManager.lastUpdate.Language != nil {
		t.Fatalf("update.Language = %v, want nil (language unchanged)", channelManager.lastUpdate.Language)
	}
}

func TestStreamInfoCategoryChangeSendsPickedGameID(t *testing.T) {
	channelManager := &appFakeChannelManager{info: broadcast.ChannelInfo{
		BroadcasterID: "123",
		GameName:      "Old Game",
	}}
	h := newStreamInfoHarness(t, channelManager)
	h.run(h.press(keyStreamInfoTab))

	// The category picker is the only way to change category, and it always
	// sets the name and ID together (see commitCategoryPickerSelection), so
	// save should send the already-known ID without any lookup.
	setStreamInfoCategory(&h.m, "New Game", "999")
	cmd := h.press(keySave)
	saved := cmd().(streamInfoSavedMsg)
	if saved.err != nil {
		t.Fatalf("save error = %v, want nil", saved.err)
	}
	if channelManager.lastUpdate.GameID == nil || *channelManager.lastUpdate.GameID != "999" {
		t.Fatalf("update.GameID = %v, want 999", channelManager.lastUpdate.GameID)
	}
	if saved.info.GameName != "New Game" {
		t.Fatalf("saved.info.GameName = %q, want New Game", saved.info.GameName)
	}
}

func TestCategoryPickerSearchesAndSelectsCategory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newMockHarness(t, "example", config.Default(), nil)
		h.resize(88, 20)
		useBroadcast(&h.m, "123", categorySearchPorts())
		h.run(h.press(keyStreamInfoTab))

		h.press(tea.KeyPressMsg{Code: tea.KeyDown})
		h.run(h.press(keyEnter))
		if !h.overlayOpen(overlayCategory) {
			t.Fatal("category picker closed after enter on category field, want open")
		}
		// The picker seeds its query with the current category, so the initial
		// search (fired without debounce) already reflects it.
		if got := categoryPickerResults(h.m); len(got) != 1 || got[0].Name != "Old Game" {
			t.Fatalf("initial results = %#v, want [Old Game]", got)
		}

		// Clear the seeded query, then type "fort". Each keystroke debounces;
		// only the last tick is still current.
		h.press(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
		var cmd tea.Cmd
		for _, r := range "fort" {
			cmd = h.press(tea.KeyPressMsg{Text: string([]rune{r})})
			if cmd == nil {
				t.Fatal("typing in category picker returned nil command, want debounce tick")
			}
		}
		search := h.send(cmd().(categoryPickerDebounceMsg))
		if search == nil {
			t.Fatal("debounce tick returned nil command, want search command")
		}
		h.send(search().(categoryPickerResultsMsg))
		if got := categoryPickerResults(h.m); len(got) != 2 {
			t.Fatalf("results = %#v, want 2 Fortnite matches", got)
		}

		// Entry 0 is the pinned "no category" row; move to the first real result
		// (Fortnite, alphabetically before Fortnite Creative) and select it.
		h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)
		if h.overlayOpen(overlayCategory) {
			t.Fatal("category picker open after enter, want closed")
		}
		name := streamInfoValue(h.m, streamInfoFieldCategory)
		id := streamInfoCategoryGameID(h.m)
		if name != "Fortnite" || id != "33214" {
			t.Fatalf("category = %q id = %q, want Fortnite/33214", name, id)
		}
	})
}

// categorySearchPorts serves a channel whose category is "Old Game" and a
// catalogue in which "fort" matches two games.
func categorySearchPorts() broadcast.Ports {
	return broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{
			BroadcasterID: "123",
			GameName:      "Old Game",
			GameID:        "1",
		}},
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Old Game":          {ID: "1", Name: "Old Game"},
			"Fortnite":          {ID: "33214", Name: "Fortnite"},
			"Fortnite Creative": {ID: "509670", Name: "Fortnite Creative"},
			"Just Chatting":     {ID: "509658", Name: "Just Chatting"},
		}},
	}
}

func TestCategoryPickerNoCategoryEntryClearsCategory(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	useBroadcast(&h.m, "123", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{GameName: "Old Game", GameID: "1"}},
		Games:    &appFakeGameLookup{},
	})
	h.run(h.press(keyStreamInfoTab))
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)

	h.press(keyEnter)
	if name, id := streamInfoValue(h.m, streamInfoFieldCategory), streamInfoCategoryGameID(h.m); name != "" || id != "" {
		t.Fatalf("category = %q id = %q, want cleared", name, id)
	}
}

func TestCategoryPickerEscCancelsWithoutChangingCategory(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	useBroadcast(&h.m, "123", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{GameName: "Old Game", GameID: "1"}},
		Games:    &appFakeGameLookup{},
	})
	h.run(h.press(keyStreamInfoTab))
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)
	h.press(tea.KeyPressMsg{Text: "x"})

	h.press(keyEsc)
	if h.overlayOpen(overlayCategory) {
		t.Fatal("category picker open after esc, want closed")
	}
	name := streamInfoValue(h.m, streamInfoFieldCategory)
	id := streamInfoCategoryGameID(h.m)
	if name != "Old Game" || id != "1" {
		t.Fatalf("category = %q id = %q, want unchanged", name, id)
	}
}

func TestCategoryPickerStaleDebounceAndResultsAreDiscarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newMockHarness(t, "example", config.Default(), nil)
		useBroadcast(&h.m, "123", broadcast.Ports{
			Channels: &appFakeChannelManager{},
			Games: &appFakeGameLookup{games: map[string]broadcast.Game{
				"Fortnite": {ID: "33214", Name: "Fortnite"},
			}},
		})
		h.run(h.press(keyStreamInfoTab))
		h.press(tea.KeyPressMsg{Code: tea.KeyDown}, keyEnter)

		stale := h.press(tea.KeyPressMsg{Text: "f"})().(categoryPickerDebounceMsg)
		h.press(tea.KeyPressMsg{Text: "o"})

		// The first keystroke's debounce tick arrives after the second keystroke
		// already bumped the generation counter; it must be ignored, not trigger
		// a search for the stale "f" query.
		if cmd := h.send(stale); cmd != nil {
			t.Fatal("stale debounce triggered a search command, want nil")
		}

		h.send(categoryPickerResultsMsg{generation: stale.generation, results: []broadcast.Game{{ID: "1", Name: "Stale"}}})
		if got := categoryPickerResults(h.m); len(got) != 0 {
			t.Fatalf("results = %#v after stale response, want unchanged (empty)", got)
		}
	})
}

func TestStreamInfoMissingScopeErrorIsUserFriendly(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(88, 20)
	useBroadcast(&h.m, "123", broadcast.Ports{Channels: &broadcasttest.Channels{
		GetErr: broadcast.NewChannelAPIError(
			broadcast.ChannelAPIMissingScope, 401, errors.New("twitch Get Channel Information returned HTTP 401")),
	}})

	loaded := h.press(keyStreamInfoTab)().(streamInfoLoadedMsg)
	if !broadcast.IsMissingScope(loaded.err) {
		t.Fatalf("loaded.err = %v, want a missing-scope error", loaded.err)
	}
	h.send(loaded)
	if loadErr := streamInfoLoadError(h.m); !strings.Contains(loadErr, "twi login") {
		t.Fatalf("loadErr = %q, want a re-login hint instead of the raw Twitch response", loadErr)
	}
	view := h.view()
	if !strings.Contains(view, "twi login") {
		t.Fatalf("stream info view missing re-login hint:\n%s", view)
	}
}

// TestStreamInfoTitleEditorKeys checks the stream info field editor uses the
// shared line editor: backspace removes one grapheme cluster, ctrl+h is
// backspace, ctrl+u clears, and the title stops at Twitch's 140-character
// limit (SHELL-019, FEAT-012).
func TestStreamInfoTitleEditorKeys(t *testing.T) {
	tests := []struct {
		name, typed string
		key         tea.KeyPressMsg
		want        string
	}{
		{
			name:  "backspace removes a combining mark with its base (SHELL-019)",
			typed: "caf" + eCombining,
			key:   tea.KeyPressMsg{Code: tea.KeyBackspace},
			want:  "caf",
		},
		{
			name:  "backspace removes a whole ZWJ family (SHELL-019)",
			typed: "hi" + familyZWJ,
			key:   tea.KeyPressMsg{Code: tea.KeyBackspace},
			want:  "hi",
		},
		{
			name:  "ctrl+h is backspace (FEAT-012)",
			typed: "gg",
			key:   tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl},
			want:  "g",
		},
		{
			name:  "ctrl+u clears (FEAT-012)",
			typed: "gg",
			key:   tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl},
			want:  "",
		},
		{
			name:  "space past 140 runes is refused (FEAT-012)",
			typed: strings.Repeat("x", 140),
			key:   tea.KeyPressMsg{Code: tea.KeySpace},
			want:  strings.Repeat("x", 140),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.press(keyStreamInfoTab)
			loadStreamInfo(&h.m, broadcast.ChannelInfo{})
			selectStreamInfoField(&h.m, streamInfoFieldTitle)

			h.press(keyEnter, tea.KeyPressMsg{Text: tt.typed}, tt.key)

			if got := streamInfoEditorText(h.m); got != tt.want {
				t.Fatalf("title = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestStreamInfoFieldSelectionSharesTheListKeys covers FEAT-024: the Stream
// Info fields move through the same list keys as the pickers. shift+tab used
// to do nothing, so the only way back up was the arrow key.
func TestStreamInfoFieldSelectionSharesTheListKeys(t *testing.T) {
	tests := []struct {
		name string
		from streamInfoField
		key  tea.KeyPressMsg
		want streamInfoField
	}{
		{
			name: "shift+tab steps back",
			from: streamInfoFieldLanguage,
			key:  tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift},
			want: streamInfoFieldCategory,
		},
		{
			name: "shift+tab wraps to the last field",
			from: streamInfoFieldTitle,
			key:  tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift},
			want: streamInfoFieldTags,
		},
		{
			name: "end jumps to the last field",
			from: streamInfoFieldTitle,
			key:  tea.KeyPressMsg{Code: tea.KeyEnd},
			want: streamInfoFieldTags,
		},
		{
			name: "home jumps to the first field",
			from: streamInfoFieldTags,
			key:  tea.KeyPressMsg{Code: tea.KeyHome},
			want: streamInfoFieldTitle,
		},
		{
			name: "pgup reaches the first field",
			from: streamInfoFieldLanguage,
			key:  tea.KeyPressMsg{Code: tea.KeyPgUp},
			want: streamInfoFieldTitle,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.press(keyStreamInfoTab)
			selectStreamInfoField(&h.m, tt.from)

			h.press(tt.key)

			if got := streamInfoSelected(h.m); got != tt.want {
				t.Fatalf("selected field = %v, want %v", got, tt.want)
			}
		})
	}
}
