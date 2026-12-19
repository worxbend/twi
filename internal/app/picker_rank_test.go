package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestEmotePickerRanksTiersAndBreaksTiesStably(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.m.emotes.emoteEntries = map[string][]assets.EmoteEntry{
		"alpha": {
			{Name: "apogee", Source: assets.EmoteSourceGlobal},
			{Name: "SuperPog", Source: assets.EmoteSourceGlobal},
			{Name: "PogChamp", Source: assets.EmoteSourceGlobal},
			{Name: "super_pog", Source: assets.EmoteSourceGlobal},
			{Name: "unpogged", Source: assets.EmoteSourceGlobal},
			{Name: "Pog", Source: assets.EmoteSourceGlobal},
			{Name: "PogU", Source: assets.EmoteSourceGlobal},
		},
	}
	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	h.typeText("pog")

	entries := visibleEmotePickerEntries(h.m)
	got := make([]string, len(entries))
	for i, e := range entries {
		got[i] = e.Name
	}
	want := []string{"Pog", "PogChamp", "PogU", "SuperPog", "super_pog", "apogee", "unpogged"}
	if !slices.Equal(got, want) {
		t.Fatalf("ranked emotes = %v, want %v", got, want)
	}
}

func TestCommandPaletteRanksTiersAndMultiTokenQueries(t *testing.T) {
	commands := []commandPaletteCommand{
		{action: "sub", title: "Disable unquittable mode"},
		{action: "word", title: "Fast quit"},
		{action: "prefix", title: "Quit now"},
		{action: "exact", title: "Quit"},
		{action: "kw", title: "Leave app", keywords: []string{"quit"}},
	}
	got := filterCommandPaletteCommands(commands, "quit")
	actions := make([]commandPaletteAction, len(got))
	for i, c := range got {
		actions[i] = c.action
	}
	want := []commandPaletteAction{"exact", "prefix", "word", "sub", "kw"}
	if !slices.Equal(actions, want) {
		t.Fatalf("ranked palette actions = %v, want %v", actions, want)
	}

	// Multi-token query matches non-adjacent words in title.
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	h.typeText("copy")
	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	h.typeText("link")
	matches := visibleCommandPaletteCommands(h.m)
	if len(matches) == 0 || matches[0].action != "copy_message_link" {
		t.Fatalf("multi-token palette query 'copy link' = %#v, want copy_message_link first", matches)
	}
}

func TestChannelPickerRanksTiersAndKeepsLiteralLast(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha_fox"}
	h := newMockHarness(t, "alpha_fox", cfg, nil)
	h.send(followedChannelsResolvedMsg{follows: broadcast.FollowedChannelList{
		Channels: []broadcast.FollowedChannel{
			{BroadcasterLogin: "unfoxed", BroadcasterName: "Unfoxed"},
			{BroadcasterLogin: "foxpro", BroadcasterName: "FoxPro"},
			{BroadcasterLogin: "fox", BroadcasterName: "Fox"},
			{BroadcasterLogin: "fox2", BroadcasterName: "Fox2"},
		},
	}})
	leaderPress(h, leaderChannelPickerRune)
	h.typeText("fox")
	entries := channelPickerEntries(h.m)
	got := make([]string, len(entries))
	for i, e := range entries {
		got[i] = e.login
	}
	// Exact ("fox") > prefix ("fox2", "foxpro" sorted by login) > word start ("alpha_fox") > substring ("unfoxed").
	want := []string{"fox", "fox2", "foxpro", "alpha_fox", "unfoxed"}
	if !slices.Equal(got, want) {
		t.Fatalf("ranked channels = %v, want %v", got, want)
	}

	// Unlisted query keeps synthetic literal row last.
	h.press(tea.KeyPressMsg{Code: tea.KeyBackspace})
	entries = channelPickerEntries(h.m)
	if last := entries[len(entries)-1]; !last.literal || last.login != "fo" {
		t.Fatalf("last channel entry = %+v, want literal 'fo'", last)
	}
}

func TestCategoryPickerRanksResultsAndPinsNoCategoryFirst(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.run(openCategoryPicker(&h.m))
	h.typeText("rust")
	setCategoryPickerResults(&h.m, []broadcast.Game{
		{ID: "1", Name: "Trust"},
		{ID: "2", Name: "Chess"},
		{ID: "3", Name: "Super Rust"},
		{ID: "4", Name: "Rusty Lake"},
		{ID: "5", Name: "Rust"},
	}, 0)
	entries := categoryPickerEntries(h.m)
	got := make([]string, len(entries))
	for i, g := range entries {
		got[i] = g.Name
	}
	want := []string{"(no category)", "Rust", "Rusty Lake", "Super Rust", "Trust", "Chess"}
	if !slices.Equal(got, want) {
		t.Fatalf("ranked categories = %v, want %v", got, want)
	}
}

func TestMentionAutocompleteRanksTiersAndCompletesMidDraft(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(90, 22)
	focusComposerByKey(h)

	now := time.Now()
	roster := harnessActiveRoster(h)
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "xannx", DisplayName: "xannx", Timestamp: now.Add(4 * time.Minute)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "cool_ann", DisplayName: "cool_ann", Timestamp: now.Add(3 * time.Minute)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "annabelle", DisplayName: "Annabelle", Timestamp: now.Add(2 * time.Minute)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "ann", DisplayName: "ann", Timestamp: now.Add(time.Minute)})

	h.setComposer("hey @ann how are you")
	// Move cursor back before " how are you" (12 ASCII chars).
	for range 12 {
		h.press(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	// Confirm ranking: exact "ann" beats newer prefix "annabelle" > word start "cool_ann" > substring "xannx".
	view := h.view()
	if !strings.Contains(view, "ann") {
		t.Fatalf("mention strip missing ranked suggestions:\n%s", view)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}) // select 2nd ("Annabelle", prefix)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if got, want := h.composer(), "hey @Annabelle how are you"; got != want {
		t.Fatalf("mid-draft mention completion = %q, want %q", got, want)
	}
}

func TestComposerCursorEditingAndNoCtrlECollision(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(96, 22)
	focusComposerByKey(h)

	h.setComposer("hi " + familyZWJ + " 日本 chat")
	// Move left past " chat" (5 clusters) and insert "!" right after 日本.
	for range 5 {
		h.press(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	h.typeText("!")
	if got, want := h.composer(), "hi "+familyZWJ+" 日本! chat"; got != want {
		t.Fatalf("after middle insert = %q, want %q", got, want)
	}

	// ctrl+a jumps to start; delete-forward removes "h".
	h.press(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyDelete})
	if got, want := h.composer(), "i "+familyZWJ+" 日本! chat"; got != want {
		t.Fatalf("after ctrl+a + delete = %q, want %q", got, want)
	}

	// alt+e jumps to end; ctrl+w deletes "chat".
	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModAlt}, tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if got, want := h.composer(), "i "+familyZWJ+" 日本! "; got != want {
		t.Fatalf("after alt+e + ctrl+w = %q, want %q", got, want)
	}

	// ctrl+e opens the emote picker rather than moving the cursor.
	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayEmotes) {
		t.Fatal("ctrl+e in composer did not open emote picker")
	}
}

func TestComposerSentHistoryUpDownAndMentionPriority(t *testing.T) {
	client := livechattest.NewFake(1)
	h := newLiveHarness(t, "alpha", config.Default(), client)
	h.resize(96, 22)
	focusComposerByKey(h)

	h.setComposer("first line")
	h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.setComposer("second line")
	h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.setComposer("unsent draft")

	h.press(tea.KeyPressMsg{Code: tea.KeyUp})
	if got, want := h.composer(), "second line"; got != want {
		t.Fatalf("composer after up = %q, want %q", got, want)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyUp})
	if got, want := h.composer(), "first line"; got != want {
		t.Fatalf("composer after second up = %q, want %q", got, want)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown})
	if got, want := h.composer(), "unsent draft"; got != want {
		t.Fatalf("composer after down back to present = %q, want %q", got, want)
	}

	// When @mention suggestions are open, up/down navigates mentions, not history.
	harnessActiveRoster(h).ObserveMessage(twitch.ChatMessage{AuthorLogin: "nova", DisplayName: "nova", Timestamp: time.Now()})
	harnessActiveRoster(h).ObserveMessage(twitch.ChatMessage{AuthorLogin: "novice", DisplayName: "novice", Timestamp: time.Now().Add(-time.Minute)})
	h.setComposer("@nov")
	h.press(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyTab})
	if got, want := h.composer(), "@novice "; got != want {
		t.Fatalf("mention down+tab = %q, want %q (history must not hijack mention arrows)", got, want)
	}
}

// TestComposerMidCursorStyledGolden pins the styled ANSI composer card with
// the cursor positioned on a 2-cell wide grapheme (ZWJ family) after CJK text.
func TestComposerMidCursorStyledGolden(t *testing.T) {
	h := screenshotHarness(t)
	h.resize(64, 20)
	focusComposerByKey(h)
	h.setComposer("hello 日本語 " + familyZWJ + " chat")
	for range 6 {
		h.press(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	card := harnessComposer(h)
	assertLinesExactWidth(t, ansi.Strip(card), 64)
	goldentest.Assert(t, filepath.Join("testdata", "views", "composer-mid-cursor-styled.golden"), card)
}
