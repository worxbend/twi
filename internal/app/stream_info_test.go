package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch/helix"
)

func TestTabSwitchAltDigitTogglesBetweenChatAndStreamInfo(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.width, model.height = 88, 20

	if model.activeTab != tabChat {
		t.Fatalf("default activeTab = %v, want tabChat", model.activeTab)
	}
	if !strings.Contains(model.View().Content, "*1:Chat") {
		t.Fatalf("view missing active chat tab marker:\n%s", model.View().Content)
	}

	updated, _ := model.Update(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
	model = updated.(shellModel)
	if model.activeTab != tabStreamInfo {
		t.Fatalf("activeTab after alt+2 = %v, want tabStreamInfo", model.activeTab)
	}
	view := model.View().Content
	if !strings.Contains(view, "*2:Stream Info") {
		t.Fatalf("view missing active stream-info tab marker:\n%s", view)
	}
	if !strings.Contains(view, "Unavailable") {
		t.Fatalf("view with no channelManager should show unavailable message:\n%s", view)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt})
	model = updated.(shellModel)
	if model.activeTab != tabChat {
		t.Fatalf("activeTab after alt+1 = %v, want tabChat", model.activeTab)
	}
	if !strings.Contains(model.View().Content, "Message #example") {
		t.Fatalf("view after switching back to chat missing composer:\n%s", model.View().Content)
	}
}

func TestStreamInfoLoadsAndDisplaysChannelInfo(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "streamer"
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	useBroadcast(&model, "", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{
			BroadcasterID: "123",
			Title:         "Hello world",
			GameName:      "Just Chatting",
			Language:      "en",
			Tags:          []string{"English", "Chill"},
		}},
		Users: &appFakeUserLookup{users: []broadcast.UserIdentity{{UserID: "123", Login: "streamer"}}},
	})

	updated, cmd := model.switchToTab(tabStreamInfo)
	model = updated
	if cmd == nil {
		t.Fatal("switchToTab(tabStreamInfo) returned nil command, want a load command")
	}
	msg := cmd()
	loaded, ok := msg.(streamInfoLoadedMsg)
	if !ok {
		t.Fatalf("command returned %T, want streamInfoLoadedMsg", msg)
	}
	if loaded.err != nil {
		t.Fatalf("streamInfoLoadedMsg.err = %v, want nil", loaded.err)
	}
	if got := model.services.broadcast.KnownSelfID(); got != "123" {
		t.Fatalf("broadcasterID = %q, want 123", got)
	}

	model.onStreamInfoLoaded(loaded)
	view := model.streamInfoView(model.layout())
	for _, want := range []string{"Title: Hello world", "Category: Just Chatting", "Language: en", "Tags: English, Chill"} {
		if !strings.Contains(view, want) {
			t.Fatalf("stream info view missing %q:\n%s", want, view)
		}
	}
}

func TestStreamInfoLoadFailureSurfacesError(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabStreamInfo
	useBroadcast(&model, "123", broadcast.Ports{Channels: &appFakeChannelManager{getErr: errors.New("twitch says no")}})

	cmd := model.scheduleStreamInfoLoad()
	if cmd == nil {
		t.Fatal("scheduleStreamInfoLoad returned nil command")
	}
	loaded := cmd().(streamInfoLoadedMsg)
	if loaded.err == nil {
		t.Fatal("streamInfoLoadedMsg.err = nil, want error")
	}
	model.onStreamInfoLoaded(loaded)
	view := model.streamInfoView(model.layout())
	if !strings.Contains(view, "Load failed") || !strings.Contains(view, "twitch says no") {
		t.Fatalf("view missing load error:\n%s", view)
	}
}

func TestStreamInfoEditAndSaveUpdatesOnlyChangedFields(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	channelManager := &appFakeChannelManager{info: broadcast.ChannelInfo{
		BroadcasterID: "123",
		Title:         "Old title",
		GameName:      "Old Game",
		Language:      "en",
		Tags:          []string{"Chill"},
	}}
	useBroadcast(&model, "123", broadcast.Ports{Channels: channelManager})

	loaded := model.scheduleStreamInfoLoad()().(streamInfoLoadedMsg)
	model.onStreamInfoLoaded(loaded)
	model.activeTab = tabStreamInfo

	// Edit only the title field; category/language/tags stay untouched.
	model.streamInfo.selected = streamInfoFieldTitle
	updated, _ := model.handleStreamInfoKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if !model.streamInfo.editing {
		t.Fatal("editing = false after enter on unedited field, want true")
	}
	model, _ = model.handleStreamInfoKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "New title" {
		updated, _ = model.handleStreamInfoKey(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated
	}
	updated, _ = model.handleStreamInfoKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if model.streamInfo.editing {
		t.Fatal("editing = true after commit, want false")
	}
	if model.streamInfo.title != "New title" {
		t.Fatalf("title = %q, want %q", model.streamInfo.title, "New title")
	}

	updated, cmd := model.handleStreamInfoKey(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	model = updated
	if cmd == nil {
		t.Fatal("ctrl+s returned nil command, want save command")
	}
	saved := cmd().(streamInfoSavedMsg)
	if saved.err != nil {
		t.Fatalf("streamInfoSavedMsg.err = %v, want nil", saved.err)
	}
	model.onStreamInfoSaved(saved)
	if !model.streamInfo.saveOK {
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
	cfg := config.Default()
	model := newMockModel("example", cfg)
	channelManager := &appFakeChannelManager{info: broadcast.ChannelInfo{
		BroadcasterID: "123",
		GameName:      "Old Game",
	}}
	useBroadcast(&model, "123", broadcast.Ports{Channels: channelManager})
	loaded := model.scheduleStreamInfoLoad()().(streamInfoLoadedMsg)
	model.onStreamInfoLoaded(loaded)

	// The category picker is the only way to change category, and it always
	// sets the name and ID together (see commitCategoryPickerSelection), so
	// save should send the already-known ID without any lookup.
	model.streamInfo.category = "New Game"
	model.streamInfo.categoryGameID = "999"
	cmd := model.scheduleStreamInfoSave()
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
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabStreamInfo
	useBroadcast(&model, "123", broadcast.Ports{
		Channels: &appFakeChannelManager{info: broadcast.ChannelInfo{BroadcasterID: "123", GameName: "Old Game", GameID: "1"}},
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Old Game":          {ID: "1", Name: "Old Game"},
			"Fortnite":          {ID: "33214", Name: "Fortnite"},
			"Fortnite Creative": {ID: "509670", Name: "Fortnite Creative"},
			"Just Chatting":     {ID: "509658", Name: "Just Chatting"},
		}},
	})
	loaded := model.scheduleStreamInfoLoad()().(streamInfoLoadedMsg)
	model.onStreamInfoLoaded(loaded)

	model.streamInfo.selected = streamInfoFieldCategory
	updated, cmd := model.handleStreamInfoKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if model.overlays.active != overlayCategory {
		t.Fatal("categoryPicker.open = false after enter on category field, want true")
	}
	if cmd == nil {
		t.Fatal("opening category picker returned nil command, want initial search command")
	}
	// The picker seeds its query with the current category, so the initial
	// search (fired without debounce) already reflects it.
	resultsMsg := cmd().(categoryPickerResultsMsg)
	model.onCategoryPickerResults(resultsMsg)
	if len(model.overlays.categoryPicker.results) != 1 || model.overlays.categoryPicker.results[0].Name != "Old Game" {
		t.Fatalf("initial results = %#v, want [Old Game]", model.overlays.categoryPicker.results)
	}

	// Type "fort" to search for Fortnite categories; each keystroke debounces.
	model.overlays.categoryPicker.query = ""
	for _, r := range "fort" {
		updated, cmd = model.handleCategoryPickerKey(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated
		if cmd == nil {
			t.Fatal("typing in category picker returned nil command, want debounce tick")
		}
	}
	debounceMsg := cmd().(categoryPickerDebounceMsg)
	cmd = model.onCategoryPickerDebounce(debounceMsg)
	if cmd == nil {
		t.Fatal("debounce tick returned nil command, want search command")
	}
	resultsMsg = cmd().(categoryPickerResultsMsg)
	model.onCategoryPickerResults(resultsMsg)
	if len(model.overlays.categoryPicker.results) != 2 {
		t.Fatalf("results = %#v, want 2 Fortnite matches", model.overlays.categoryPicker.results)
	}

	// Entry 0 is the pinned "no category" row; move to the first real result
	// (Fortnite, alphabetically before Fortnite Creative) and select it.
	model, _ = model.handleCategoryPickerKey(tea.KeyPressMsg{Code: tea.KeyDown})
	updated, _ = model.handleCategoryPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if model.overlays.active == overlayCategory {
		t.Fatal("categoryPicker.open = true after enter, want closed")
	}
	if model.streamInfo.category != "Fortnite" || model.streamInfo.categoryGameID != "33214" {
		t.Fatalf("category = %q id = %q, want Fortnite/33214", model.streamInfo.category, model.streamInfo.categoryGameID)
	}
}

func TestCategoryPickerNoCategoryEntryClearsCategory(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{Games: &appFakeGameLookup{games: map[string]broadcast.Game{}}})
	model.streamInfo.category = "Old Game"
	model.streamInfo.categoryGameID = "1"
	model.overlays.active = overlayCategory

	updated, _ := model.handleCategoryPickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if model.streamInfo.category != "" || model.streamInfo.categoryGameID != "" {
		t.Fatalf("category = %q id = %q, want cleared", model.streamInfo.category, model.streamInfo.categoryGameID)
	}
}

func TestCategoryPickerEscCancelsWithoutChangingCategory(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.streamInfo.category = "Old Game"
	model.streamInfo.categoryGameID = "1"
	model.overlays.categoryPicker = categoryPickerState{filterList: filterList{query: "fort"}}
	model.overlays.active = overlayCategory

	updated, _ := model.handleCategoryPickerKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated
	if model.overlays.active == overlayCategory {
		t.Fatal("categoryPicker.open = true after esc, want closed")
	}
	if model.streamInfo.category != "Old Game" || model.streamInfo.categoryGameID != "1" {
		t.Fatalf("category = %q id = %q, want unchanged", model.streamInfo.category, model.streamInfo.categoryGameID)
	}
}

func TestCategoryPickerStaleDebounceAndResultsAreDiscarded(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{
		Games: &appFakeGameLookup{games: map[string]broadcast.Game{
			"Fortnite": {ID: "33214", Name: "Fortnite"},
		}},
	})
	model.overlays.active = overlayCategory

	updated, cmd1 := model.handleCategoryPickerKey(tea.KeyPressMsg{Text: string([]rune{'f'})})
	model = updated
	staleDebounce := cmd1().(categoryPickerDebounceMsg)

	updated, _ = model.handleCategoryPickerKey(tea.KeyPressMsg{Text: string([]rune{'o'})})
	model = updated

	// The first keystroke's debounce tick arrives after the second keystroke
	// already bumped the generation counter; it must be ignored, not trigger
	// a search for the stale "f" query.
	cmd := model.onCategoryPickerDebounce(staleDebounce)
	if cmd != nil {
		t.Fatal("stale debounce triggered a search command, want nil")
	}

	staleResults := categoryPickerResultsMsg{generation: staleDebounce.generation, results: []broadcast.Game{{ID: "1", Name: "Stale"}}}
	model.onCategoryPickerResults(staleResults)
	if len(model.overlays.categoryPicker.results) != 0 {
		t.Fatalf("results = %#v after stale response, want unchanged (empty)", model.overlays.categoryPicker.results)
	}
}

func TestStreamInfoMissingScopeErrorIsUserFriendly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: channel:manage:broadcast"}`)
	}))
	defer server.Close()

	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabStreamInfo
	useBroadcast(&model, "123", broadcast.Ports{Channels: helix.NewChannelsClient(helix.ChannelsClientConfig{Endpoint: server.URL})})

	loaded := model.scheduleStreamInfoLoad()().(streamInfoLoadedMsg)
	if !broadcast.IsMissingScope(loaded.err) {
		t.Fatalf("loaded.err = %v, want a missing-scope error", loaded.err)
	}
	model.onStreamInfoLoaded(loaded)
	if !strings.Contains(model.streamInfo.loadErr, "twi login") {
		t.Fatalf("loadErr = %q, want a re-login hint instead of the raw Twitch response", model.streamInfo.loadErr)
	}
	view := model.streamInfoView(model.layout())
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
		{name: "backspace removes a combining mark with its base (SHELL-019)", typed: "caf" + eCombining, key: tea.KeyPressMsg{Code: tea.KeyBackspace}, want: "caf"},
		{name: "backspace removes a whole ZWJ family (SHELL-019)", typed: "hi" + familyZWJ, key: tea.KeyPressMsg{Code: tea.KeyBackspace}, want: "hi"},
		{name: "ctrl+h is backspace (FEAT-012)", typed: "gg", key: tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}, want: "g"},
		{name: "ctrl+u clears (FEAT-012)", typed: "gg", key: tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, want: ""},
		{name: "space past 140 runes is refused (FEAT-012)", typed: strings.Repeat("x", 140), key: tea.KeyPressMsg{Code: tea.KeySpace}, want: strings.Repeat("x", 140)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.m.activeTab = tabStreamInfo
			h.m.streamInfo.loaded = true
			h.m.streamInfo.selected = streamInfoFieldTitle

			h.press(tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Text: tt.typed}, tt.key)

			if got := h.m.streamInfo.editor.String(); got != tt.want {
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
		{name: "shift+tab steps back", from: streamInfoFieldLanguage, key: tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, want: streamInfoFieldCategory},
		{name: "shift+tab wraps to the last field", from: streamInfoFieldTitle, key: tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, want: streamInfoFieldTags},
		{name: "end jumps to the last field", from: streamInfoFieldTitle, key: tea.KeyPressMsg{Code: tea.KeyEnd}, want: streamInfoFieldTags},
		{name: "home jumps to the first field", from: streamInfoFieldTags, key: tea.KeyPressMsg{Code: tea.KeyHome}, want: streamInfoFieldTitle},
		{name: "pgup reaches the first field", from: streamInfoFieldLanguage, key: tea.KeyPressMsg{Code: tea.KeyPgUp}, want: streamInfoFieldTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.m.activeTab = tabStreamInfo
			h.m.streamInfo.selected = tt.from

			h.press(tt.key)

			if got := h.m.streamInfo.selected; got != tt.want {
				t.Fatalf("selected field = %v, want %v", got, tt.want)
			}
		})
	}
}
