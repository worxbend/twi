package app

import (
	"testing"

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
	model.overlays.emotePicker = emotePickerState{filterList: filterList{selected: 4}}
	model.overlays.active = overlayEmotes
	applyEmoteIndexResult(&model, emoteIndexResolvedMsg{
		channel: "alpha",
		entries: []assets.EmoteEntry{
			{Name: "Kappa"},
			{Name: "PogChamp"},
		},
	})

	pickerEntries := visibleEmotePickerEntries(model)
	if got := pickerEntries[model.overlays.emotePicker.selected].Name; got != "🎉" {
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
