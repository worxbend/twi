package app

import (
	"testing"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestScheduleBroadcasterIDLookupResolvesAndCaches(t *testing.T) {
	lookup := &appFakeUserLookup{users: []broadcast.UserIdentity{
		{UserID: "100", Login: "alpha"},
	}}
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), livechattest.NewFake(1), nil, ClientOptions{
		Broadcast: broadcast.NewSession(broadcast.Self{}, broadcast.Ports{Users: lookup}),
	})

	cmd := scheduleBroadcasterIDLookup(&model)
	if cmd == nil {
		t.Fatal("scheduleBroadcasterIDLookup() = nil, want a command")
	}
	if !model.channels.ensure("alpha").broadcaster.requested {
		t.Fatal("broadcasterIDRequested = false after scheduling, want true")
	}
	msg := cmd().(broadcasterIDResolvedMsg)
	applyBroadcasterIDResult(&model, msg)
	if got := model.channels.ensure("alpha").broadcaster.id; got != "100" {
		t.Fatalf("broadcasterID = %q, want 100", got)
	}

	if cmd := scheduleBroadcasterIDLookup(&model); cmd != nil {
		t.Fatal("scheduleBroadcasterIDLookup() after resolution returned non-nil, want nil (already resolved)")
	}
}

func TestScheduleBroadcasterIDLookupNoAvatarResolver(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), livechattest.NewFake(1), nil, ClientOptions{})
	if cmd := scheduleBroadcasterIDLookup(&model); cmd != nil {
		t.Fatal("scheduleBroadcasterIDLookup() without UserLookup returned non-nil, want nil")
	}
}

func TestScheduleEmoteIndexLookupResolvesAndSkipsWhenCached(t *testing.T) {
	lister := &fakeEmoteListerForApp{global: []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}}
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), livechattest.NewFake(1), nil, ClientOptions{
		EmoteIndex: assets.NewEmoteIndex(lister),
	})

	cmd := scheduleEmoteIndexLookup(&model)
	if cmd == nil {
		t.Fatal("scheduleEmoteIndexLookup() = nil, want a command")
	}
	msg := cmd().(emoteIndexResolvedMsg)
	applyEmoteIndexResult(&model, msg)
	entries := activeEmoteEntries(model)
	if len(entries) != 11 || entries[0].Name != "Kappa" || entries[1].Name != "✨" {
		t.Fatalf("activeEmoteEntries() = %#v, want Kappa followed by built-in emoji", entries)
	}

	if cmd := scheduleEmoteIndexLookup(&model); cmd != nil {
		t.Fatal("scheduleEmoteIndexLookup() after resolution returned non-nil, want nil (already cached)")
	}
}

func TestApplyEmoteIndexResultPreservesVisibleSelectionsByName(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), livechattest.NewFake(1), nil, ClientOptions{})
	model.overlays.emotePicker = emotePickerState{FilterList: widget.FilterList{Selected: 4}}
	model.overlays.active = overlayEmotes
	applyEmoteIndexResult(&model, emoteIndexResolvedMsg{
		channel: "alpha",
		entries: []assets.EmoteEntry{
			{Name: "Kappa"},
			{Name: "PogChamp"},
		},
	})

	pickerEntries := visibleEmotePickerEntries(model)
	if got := pickerEntries[model.overlays.emotePicker.Selected].Name; got != "🎉" {
		t.Fatalf("picker selection after resolution = %q, want 🎉", got)
	}
}

func TestScheduleEmoteIndexLookupNoIndex(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), livechattest.NewFake(1), nil, ClientOptions{})
	if cmd := scheduleEmoteIndexLookup(&model); cmd != nil {
		t.Fatal("scheduleEmoteIndexLookup() without EmoteIndex returned non-nil, want nil")
	}
	if entries := activeEmoteEntries(model); len(entries) != 10 || entries[0].Name != "✨" {
		t.Fatalf("activeEmoteEntries() = %#v, want built-in emoji without an index", entries)
	}
}

func TestEmoteLookupRefreshesAfterAsyncBroadcasterIDAndRejectsLateGlobal(t *testing.T) {
	lister := &fakeEmoteListerForApp{
		global:  []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}},
		channel: map[string][]twitch.EmoteMetadata{"100": {{ID: "2", Name: "AlphaPog"}}},
	}
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{
		EmoteIndex: assets.NewEmoteIndex(lister),
	})

	// Global-only lookup starts before broadcaster ID resolves.
	globalCmd := scheduleEmoteIndexLookup(&h.m)
	if globalCmd == nil {
		t.Fatal("initial scheduleEmoteIndexLookup() = nil, want global lookup command")
	}
	lateGlobal := globalCmd().(emoteIndexResolvedMsg)

	// Broadcaster ID arrives asynchronously via Update, scheduling channel-scoped lookup.
	channelCmd := h.send(broadcasterIDResolvedMsg{channel: "alpha", userID: "100"})
	if channelCmd == nil {
		t.Fatal("broadcasterIDResolvedMsg did not schedule channel-scoped emote lookup")
	}
	h.run(channelCmd)

	hasAlphaPog := func() bool {
		for _, entry := range activeEmoteEntries(h.m) {
			if entry.Name == "AlphaPog" {
				return true
			}
		}
		return false
	}
	if !hasAlphaPog() {
		t.Fatalf("activeEmoteEntries() = %#v, want channel emote AlphaPog", activeEmoteEntries(h.m))
	}

	// Late global-only response must not overwrite channel-scoped emotes.
	h.send(lateGlobal)
	if !hasAlphaPog() {
		t.Fatalf("late global-only response overwrote channel emotes: %#v", activeEmoteEntries(h.m))
	}

	// Closing the channel drops its emote cache state.
	_ = closeChannel(&h.m, "alpha")
	if len(h.m.emotes.emoteEntries) != 0 || len(h.m.emotes.emoteLoadedID) != 0 || len(h.m.emotes.emotePendingID) != 0 {
		t.Fatalf("closeChannel left emote state behind: entries=%v loaded=%v pending=%v",
			h.m.emotes.emoteEntries, h.m.emotes.emoteLoadedID, h.m.emotes.emotePendingID)
	}
}

func TestEmoteLookupRefreshesWhenBroadcasterIDResolvesAfterGlobalLoad(t *testing.T) {
	lister := &fakeEmoteListerForApp{
		global:  []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}},
		channel: map[string][]twitch.EmoteMetadata{"200": {{ID: "3", Name: "BetaHype"}}},
	}
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newLiveHarnessWithOptions(t, "beta", cfg, nil, ClientOptions{
		EmoteIndex: assets.NewEmoteIndex(lister),
	})

	// Global-only lookup resolves first.
	h.run(scheduleEmoteIndexLookup(&h.m))
	if cmd := scheduleEmoteIndexLookup(&h.m); cmd != nil {
		t.Fatal("scheduleEmoteIndexLookup() re-issued global lookup while broadcasterID still empty")
	}

	// Async broadcaster ID resolution triggers channel-scoped refresh.
	h.run(h.send(broadcasterIDResolvedMsg{channel: "beta", userID: "200"}))
	found := false
	for _, entry := range activeEmoteEntries(h.m) {
		if entry.Name == "BetaHype" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("activeEmoteEntries() = %#v, want channel emote BetaHype after broadcaster ID resolution", activeEmoteEntries(h.m))
	}
}
