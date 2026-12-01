package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

var (
	keyChatTab       = tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt}
	keyStreamInfoTab = tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt}
	keySave          = tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	keyEsc           = tea.KeyPressMsg{Code: tea.KeyEsc}
	keyEnter         = tea.KeyPressMsg{Code: tea.KeyEnter}
)

var streamInfoTestChannel = broadcast.ChannelInfo{
	BroadcasterID: "123",
	Title:         "Old title",
	GameName:      "Old Game",
	GameID:        "1",
	Language:      "en",
	Tags:          []string{"English", "Chill"},
}

// newStreamInfoHarness is a shell whose broadcaster (ID 123) owns
// streamInfoTestChannel, with the Stream Info tab not yet opened.
func newStreamInfoHarness(t *testing.T, channels *appFakeChannelManager) *shellHarness {
	t.Helper()
	h := newMockHarness(t, "example", config.Default(), nil)
	h.resize(120, 30)
	useBroadcast(&h.m, "123", broadcast.Ports{Channels: channels})
	return h
}

// TestStreamInfoStatusFollowsLoadAndSave pins the row the Stream Info tab
// shows for each load and save state, and what esc does to a save result.
func TestStreamInfoStatusFollowsLoadAndSave(t *testing.T) {
	openTab := func(h *shellHarness) { h.run(h.press(keyStreamInfoTab)) }
	tests := []struct {
		name   string
		drive  func(h *shellHarness)
		want   string
		absent string
	}{
		{name: "first load in flight", drive: func(h *shellHarness) { h.press(keyStreamInfoTab) }, want: "Loading current stream info...", absent: "Title:"},
		{name: "reload in flight keeps the fields", drive: func(h *shellHarness) { openTab(h); h.press(keyChatTab, keyStreamInfoTab) }, want: "Title: Old title", absent: "Loading"},
		{name: "save in flight", drive: func(h *shellHarness) { openTab(h); h.press(keySave) }, want: "Stream Info (saving...)"},
		{name: "save without changes", drive: func(h *shellHarness) { openTab(h); h.run(h.press(keySave)) }, want: "Stream Info: no changes to save"},
		{name: "esc dismisses a finished save", drive: func(h *shellHarness) { openTab(h); h.run(h.press(keySave)); h.press(keyEsc) }, want: "esc=dismiss", absent: "no changes to save"},
		{name: "esc keeps a save in flight", drive: func(h *shellHarness) { openTab(h); h.press(keySave, keyEsc) }, want: "Stream Info (saving...)"},
		{
			name: "save before the broadcaster is known",
			drive: func(h *shellHarness) {
				useBroadcast(&h.m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				h.m.activeTab = tabStreamInfo
				loadStreamInfo(&h.m, streamInfoTestChannel)
				h.press(keySave)
			},
			want: "Stream Info: save failed: Cannot save yet",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newStreamInfoHarness(t, &appFakeChannelManager{info: streamInfoTestChannel})
			tt.drive(h)
			view := h.view()
			if !strings.Contains(view, tt.want) {
				t.Fatalf("view missing %q:\n%s", tt.want, view)
			}
			if tt.absent != "" && strings.Contains(view, tt.absent) {
				t.Fatalf("view shows %q:\n%s", tt.absent, view)
			}
		})
	}
}

// TestStreamInfoEditWaitsForTheReload checks enter opens no editor while a
// reload is about to replace the fields, and does once it lands.
func TestStreamInfoEditWaitsForTheReload(t *testing.T) {
	h := newStreamInfoHarness(t, &appFakeChannelManager{info: streamInfoTestChannel})
	h.run(h.press(keyStreamInfoTab))
	reload := h.press(keyChatTab, keyStreamInfoTab)

	h.press(keyEnter)
	if streamInfoEditing(h.m) {
		t.Fatal("enter opened the editor while a reload was in flight")
	}
	h.run(reload)
	h.press(keyEnter)
	if !streamInfoEditing(h.m) {
		t.Fatal("enter opened no editor after the reload landed")
	}
}

// TestStreamInfoSaveSendsOnlyChangedFields covers the save diff: values are
// trimmed, tags are compared as a parsed list, and an unchanged form sends
// nothing to Twitch.
func TestStreamInfoSaveSendsOnlyChangedFields(t *testing.T) {
	tests := []struct {
		name  string
		field streamInfoField
		value string
		want  string
	}{
		{name: "title padded with spaces is unchanged", field: streamInfoFieldTitle, value: "  Old title ", want: "no update"},
		{name: "title", field: streamInfoFieldTitle, value: " New title ", want: "title=New title"},
		{name: "language", field: streamInfoFieldLanguage, value: "de", want: "language=de"},
		{name: "tags respaced are unchanged", field: streamInfoFieldTags, value: "English ,Chill, ", want: "no update"},
		{name: "tags reordered", field: streamInfoFieldTags, value: "Chill, English", want: "tags=[Chill English]"},
		{name: "tags cleared", field: streamInfoFieldTags, value: " , ", want: "tags=[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channels := &appFakeChannelManager{info: streamInfoTestChannel}
			h := newStreamInfoHarness(t, channels)
			h.run(h.press(keyStreamInfoTab))
			setStreamInfoValue(&h.m, tt.field, tt.value)

			h.run(h.press(keySave))

			got := "no update"
			if channels.modified {
				got = describeChannelInfoUpdate(channels.lastUpdate)
			}
			if got != tt.want {
				t.Fatalf("update = %s, want %s", got, tt.want)
			}
		})
	}
}

func describeChannelInfoUpdate(update broadcast.ChannelInfoUpdate) string {
	var parts []string
	if update.Title != nil {
		parts = append(parts, "title="+*update.Title)
	}
	if update.GameID != nil {
		parts = append(parts, "game="+*update.GameID)
	}
	if update.Language != nil {
		parts = append(parts, "language="+*update.Language)
	}
	if update.Tags != nil {
		parts = append(parts, fmt.Sprintf("tags=%v", *update.Tags))
	}
	return strings.Join(parts, " ")
}
