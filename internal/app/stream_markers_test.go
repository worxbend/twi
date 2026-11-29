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

func TestTabSwitchAltThreeOpensMiscTab(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.width, model.height = 88, 20

	updated, _ := model.Update(tea.KeyPressMsg{Code: '3', Mod: tea.ModAlt})
	model = updated.(shellModel)
	if model.activeTab != tabMarkers {
		t.Fatalf("activeTab after alt+3 = %v, want tabMarkers", model.activeTab)
	}
	view := model.View().Content
	if !strings.Contains(view, "*3:Misc") {
		t.Fatalf("view missing active misc tab marker:\n%s", view)
	}
	if !strings.Contains(view, "Unavailable") {
		t.Fatalf("view with no markerManager should show unavailable message:\n%s", view)
	}
}

func TestStreamMarkersLoadsAndDisplaysMarkers(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "streamer"
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.services.markerManager = &appFakeMarkerManager{markers: []broadcast.StreamMarker{
		{ID: "1", Description: "hype moment", PositionSeconds: 65},
		{ID: "2", Description: "", PositionSeconds: 3725},
	}}
	model.services.userLookup = &appFakeUserLookup{users: []broadcast.UserIdentity{{UserID: "123", Login: "streamer"}}}

	updated, cmd := model.switchToTab(tabMarkers)
	model = updated
	if cmd == nil {
		t.Fatal("switchToTab(tabMarkers) returned nil command, want a load command")
	}
	msg := cmd()
	loaded, ok := msg.(streamMarkersLoadedMsg)
	if !ok {
		t.Fatalf("command returned %T, want streamMarkersLoadedMsg", msg)
	}
	if loaded.err != nil {
		t.Fatalf("streamMarkersLoadedMsg.err = %v, want nil", loaded.err)
	}
	if loaded.broadcasterID != "123" {
		t.Fatalf("broadcasterID = %q, want 123", loaded.broadcasterID)
	}

	model = model.applyStreamMarkersLoaded(loaded)
	if model.selfBroadcasterID != "123" {
		t.Fatalf("selfBroadcasterID = %q, want 123 (shared with Stream Info)", model.selfBroadcasterID)
	}
	view := model.streamMarkersView(model.layout())
	for _, want := range []string{"1:05", "hype moment", "1:02:05", "(no description)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("stream markers view missing %q:\n%s", want, view)
		}
	}
}

func TestStreamMarkersLoadFailureSurfacesError(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabMarkers
	model.services.markerManager = &appFakeMarkerManager{getErr: errors.New("twitch says no")}
	model.selfBroadcasterID = "123" // skip user lookup

	cmd := model.scheduleMarkersLoad()
	if cmd == nil {
		t.Fatal("scheduleMarkersLoad returned nil command")
	}
	loaded := cmd().(streamMarkersLoadedMsg)
	if loaded.err == nil {
		t.Fatal("streamMarkersLoadedMsg.err = nil, want error")
	}
	model = model.applyStreamMarkersLoaded(loaded)
	view := model.streamMarkersView(model.layout())
	if !strings.Contains(view, "Load failed") || !strings.Contains(view, "twitch says no") {
		t.Fatalf("view missing load error:\n%s", view)
	}
}

func TestStreamMarkersCreateMarkerFlow(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabMarkers
	fake := &appFakeMarkerManager{created: broadcast.StreamMarker{ID: "99", Description: "big play", PositionSeconds: 42}}
	model.services.markerManager = fake
	model.selfBroadcasterID = "123"
	model.markers.loaded = true

	updated, _ := model.handleStreamMarkersKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if !model.markers.editing {
		t.Fatal("editing = false after enter, want true")
	}

	for _, r := range "big play" {
		updated, _ = model.handleStreamMarkersKey(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated
	}

	updated, cmd := model.handleStreamMarkersKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated
	if model.markers.editing {
		t.Fatal("editing = true after commit, want false")
	}
	if cmd == nil {
		t.Fatal("committing description returned nil command, want create command")
	}
	createdMsg := cmd().(streamMarkerCreatedMsg)
	if createdMsg.err != nil {
		t.Fatalf("streamMarkerCreatedMsg.err = %v, want nil", createdMsg.err)
	}
	if fake.lastCreateDescription != "big play" {
		t.Fatalf("CreateStreamMarker description = %q, want %q", fake.lastCreateDescription, "big play")
	}

	model = model.applyStreamMarkerCreated(createdMsg)
	if !model.markers.createOK {
		t.Fatal("createOK = false after successful create")
	}
	if len(model.markers.markers) != 1 || model.markers.markers[0].ID != "99" {
		t.Fatalf("markers = %#v, want the newly created marker prepended", model.markers.markers)
	}
}

func TestStreamMarkersCreateMarkerFailureIsUserFriendlyOnMissingScope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: channel:manage:broadcast"}`)
	}))
	defer server.Close()

	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.services.markerManager = helix.NewMarkersClient(helix.MarkersClientConfig{Endpoint: server.URL})
	model.selfBroadcasterID = "123"

	cmd := model.scheduleCreateMarker("")
	msg := cmd().(streamMarkerCreatedMsg)
	if !broadcast.IsMissingScope(msg.err) {
		t.Fatalf("err = %v, want a missing-scope error", msg.err)
	}
	model = model.applyStreamMarkerCreated(msg)
	if !strings.Contains(model.markers.createErr, "twi login") {
		t.Fatalf("createErr = %q, want re-login hint", model.markers.createErr)
	}
}

func TestStreamMarkersLoadFailureShowsNotLiveHintOnNoVideoFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Not Found","status":404,"message":"Unable to find user's most recent Video/VOD ID. Please ensure you are passing the correct user ID!"}`)
	}))
	defer server.Close()

	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20
	model.activeTab = tabMarkers
	model.services.markerManager = helix.NewMarkersClient(helix.MarkersClientConfig{Endpoint: server.URL})
	model.selfBroadcasterID = "123"

	loaded := model.scheduleMarkersLoad()().(streamMarkersLoadedMsg)
	if !broadcast.IsNoVideoFound(loaded.err) {
		t.Fatalf("loaded.err = %v, want a no-video-found error", loaded.err)
	}
	model = model.applyStreamMarkersLoaded(loaded)
	if !strings.Contains(model.markers.loadErr, "not currently live") {
		t.Fatalf("loadErr = %q, want a not-live hint", model.markers.loadErr)
	}
	view := model.streamMarkersView(model.layout())
	if !strings.Contains(view, "not currently live") {
		t.Fatalf("stream markers view missing not-live hint:\n%s", view)
	}
}

func TestMoveMarkerSelectionWrapsAndHandlesEmpty(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.moveMarkerSelection(-1)
	if model.markers.selected != 0 {
		t.Fatalf("selected = %d with no markers, want 0", model.markers.selected)
	}
	model.markers.markers = []broadcast.StreamMarker{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	model.moveMarkerSelection(-1)
	if model.markers.selected != 2 {
		t.Fatalf("selected after moving up from 0 = %d, want 2 (wrap)", model.markers.selected)
	}
	model.moveMarkerSelection(1)
	model.moveMarkerSelection(1)
	if model.markers.selected != 1 {
		t.Fatalf("selected = %d, want 1 (wrap forward)", model.markers.selected)
	}
}

// TestStreamMarkersDescriptionEditorKeys checks the marker description editor uses
// the shared line editor: backspace removes one grapheme cluster, ctrl+h is
// backspace, ctrl+u clears, and the description stops at Twitch's
// 140-character limit (SHELL-019, FEAT-012).
func TestStreamMarkersDescriptionEditorKeys(t *testing.T) {
	tests := []struct {
		name, typed string
		key         tea.KeyPressMsg
		want        string
	}{
		{name: "backspace removes a skin tone with its base (SHELL-019)", typed: "gg" + thumbsUpMedium, key: tea.KeyPressMsg{Code: tea.KeyBackspace}, want: "gg"},
		{name: "backspace removes a whole flag (SHELL-019)", typed: "gg" + flagUkraine, key: tea.KeyPressMsg{Code: tea.KeyBackspace}, want: "gg"},
		{name: "ctrl+h is backspace (FEAT-012)", typed: "gg", key: tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}, want: "g"},
		{name: "ctrl+u clears (FEAT-012)", typed: "gg", key: tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, want: ""},
		{name: "space past 140 runes is refused (FEAT-012)", typed: strings.Repeat("x", 140), key: tea.KeyPressMsg{Code: tea.KeySpace}, want: strings.Repeat("x", 140)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.m.activeTab = tabMarkers
			h.m.markers.loaded = true

			h.press(tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Text: tt.typed}, tt.key)

			if got := h.m.markers.editor.String(); got != tt.want {
				t.Fatalf("description = %q, want %q", got, tt.want)
			}
		})
	}
}
