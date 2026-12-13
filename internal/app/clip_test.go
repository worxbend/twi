package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/broadcast/broadcasttest"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

func TestLiveShellClipInputCreatesClip(t *testing.T) {
	fake := &appFakeClipManager{clip: broadcast.Clip{ID: "abc", EditURL: "https://clips.twitch.tv/abc/edit"}}
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))
	h.m.focus = focusComposer
	useBroadcast(&h.m, "123", broadcast.Ports{
		Clips: fake,
		Users: &appFakeUserLookup{users: []broadcast.UserIdentity{{UserID: "456", Login: "example"}}},
	})
	h.setComposer("/clip T-5m")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("/clip Enter returned nil command, want clip-create command")
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composerText after /clip = %q, want cleared", got)
	}

	msg := cmd().(clipCreatedMsg)
	if msg.err != nil {
		t.Fatalf("clipCreatedMsg.err = %v, want nil", msg.err)
	}
	h.send(msg)

	if fake.calls != 1 || fake.lastID != "456" {
		t.Fatalf("CreateClip calls = %d lastID = %q, want 1 call for the active channel's broadcaster 456", fake.calls, fake.lastID)
	}
	if got := knownBroadcasterID(h.m); got != "123" {
		t.Fatalf("selfBroadcasterID = %q, want unchanged 123 (clipped channel is not the logged-in user)", got)
	}
	notice := h.channel("example").composer.notice
	if notice.Kind != widget.NoticeSuccess || !strings.Contains(notice.Text, "https://clips.twitch.tv/abc/edit") || !strings.Contains(notice.Text, "5m ago") {
		t.Fatalf("notice = %+v, want a success with the edit URL and requested range", notice)
	}
	if got := h.sending().state; got != "" {
		t.Fatalf("send state = %q after a clip, want it untouched", got)
	}
	if len(h.m.activity.Entries) != 1 || h.m.activity.Entries[0].Kind != widget.ActivityClip {
		t.Fatalf("activityLog = %#v, want one activityClip entry", h.m.activity.Entries)
	}
	if !strings.Contains(h.m.activity.Entries[0].Text, "https://clips.twitch.tv/abc/edit") {
		t.Fatalf("activity entry text = %q, want edit URL", h.m.activity.Entries[0].Text)
	}
}

func TestLiveShellClipInputSurfacesParseError(t *testing.T) {
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))
	h.m.focus = focusComposer
	useBroadcast(&h.m, "", broadcast.Ports{Clips: &appFakeClipManager{}})
	h.setComposer("/clip T-2m T-4m")

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("/clip with invalid offsets returned a command, want nil (no network call)")
	}
	if got := h.notice(); !strings.Contains(got, "further in the past") {
		t.Fatalf("notice = %q, want offset-order error", got)
	}
}

func TestLiveShellClipInputUnavailableWithoutClipManager(t *testing.T) {
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))
	h.m.focus = focusComposer
	h.setComposer("/clip")

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("/clip with no clipManager returned a command, want nil")
	}
	if got := h.notice(); !strings.Contains(got, "twi login") {
		t.Fatalf("notice = %q, want login hint", got)
	}
}

func TestClipCreateFailureIsUserFriendlyOnMissingScope(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{Clips: &broadcasttest.Clips{
		Err: broadcast.NewChannelAPIError(
			broadcast.ChannelAPIMissingScope, 401, errors.New("twitch Create Clip returned HTTP 401")),
	}})
	state := model.channels.ensure("example")
	state.broadcaster.id = "123"
	model.channels.active = "example"

	cmd := scheduleClipCreate(&model, state, widget.ClipOffsets{})
	msg := cmd().(clipCreatedMsg)
	if !broadcast.IsMissingScope(msg.err) {
		t.Fatalf("err = %v, want a missing-scope error", msg.err)
	}
	onClipCreated(&model, msg)
	if !strings.Contains(state.composer.notice.Text, "twi login") {
		t.Fatalf("notice = %q, want re-login hint", state.composer.notice.Text)
	}
}

func TestClipCreateFailureIsUserFriendlyOnNotLive(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{Clips: &broadcasttest.Clips{
		Err: broadcast.NewChannelAPIError(
			broadcast.ChannelAPINoVideoFound, 404, errors.New("twitch Create Clip returned HTTP 404")),
	}})
	state := model.channels.ensure("example")
	state.broadcaster.id = "123"
	model.channels.active = "example"

	cmd := scheduleClipCreate(&model, state, widget.ClipOffsets{})
	msg := cmd().(clipCreatedMsg)
	if !broadcast.IsClipCreationUnavailable(msg.err) {
		t.Fatalf("err = %v, want a not-live error", msg.err)
	}
	onClipCreated(&model, msg)
	if !strings.Contains(state.composer.notice.Text, "not currently live") {
		t.Fatalf("notice = %q, want not-live hint", state.composer.notice.Text)
	}
}

func TestClipCreatedAfterChannelCloseDoesNotResurrectChannel(t *testing.T) {
	model := newMockModel("example", config.Default())
	closeChannel(&model, "example")
	if channelIsOpen(model, "example") {
		t.Fatal("test setup: channel still open after closeChannel")
	}
	onClipCreated(&model, clipCreatedMsg{
		channel: "example",
		clip:    broadcast.Clip{ID: "abc", EditURL: "https://clips.twitch.tv/abc/edit"},
	})
	if channelIsOpen(model, "example") {
		t.Fatal("clip completing after the channel was closed resurrected it")
	}
}
