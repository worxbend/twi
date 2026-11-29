package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch/helix"
)

func TestLiveShellClipInputCreatesClip(t *testing.T) {
	fake := &appFakeClipManager{clip: broadcast.Clip{ID: "abc", EditURL: "https://clips.twitch.tv/abc/edit"}}
	model := newLiveModelWithClock("example", config.Default(), livechattest.NewFake(1), nil)
	model.focus = focusComposer
	useBroadcast(&model, "123", broadcast.Ports{
		Clips: fake,
		Users: &appFakeUserLookup{users: []broadcast.UserIdentity{{UserID: "456", Login: "example"}}},
	})
	model.activeChannelState().composer.text = "/clip T-5m"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("/clip Enter returned nil command, want clip-create command")
	}
	if got := model.activeChannelState().composer.text; got != "" {
		t.Fatalf("composerText after /clip = %q, want cleared", got)
	}

	msg := cmd().(clipCreatedMsg)
	if msg.err != nil {
		t.Fatalf("clipCreatedMsg.err = %v, want nil", msg.err)
	}
	updated, _ = model.Update(msg)
	model = updated.(shellModel)

	if fake.calls != 1 || fake.lastID != "456" {
		t.Fatalf("CreateClip calls = %d lastID = %q, want 1 call for the active channel's broadcaster 456", fake.calls, fake.lastID)
	}
	if got := model.services.broadcast.KnownSelfID(); got != "123" {
		t.Fatalf("selfBroadcasterID = %q, want unchanged 123 (clipped channel is not the logged-in user)", got)
	}
	notice := model.activeChannelState().notice
	if notice.kind != noticeSuccess || !strings.Contains(notice.text, "https://clips.twitch.tv/abc/edit") || !strings.Contains(notice.text, "5m ago") {
		t.Fatalf("notice = %+v, want a success with the edit URL and requested range", notice)
	}
	if got := model.activeChannelState().sending.state; got != "" {
		t.Fatalf("send state = %q after a clip, want it untouched", got)
	}
	if len(model.activity.activityLog) != 1 || model.activity.activityLog[0].Kind != activityClip {
		t.Fatalf("activityLog = %#v, want one activityClip entry", model.activity.activityLog)
	}
	if !strings.Contains(model.activity.activityLog[0].Text, "https://clips.twitch.tv/abc/edit") {
		t.Fatalf("activity entry text = %q, want edit URL", model.activity.activityLog[0].Text)
	}
}

func TestLiveShellClipInputSurfacesParseError(t *testing.T) {
	model := newLiveModelWithClock("example", config.Default(), livechattest.NewFake(1), nil)
	model.focus = focusComposer
	useBroadcast(&model, "", broadcast.Ports{Clips: &appFakeClipManager{}})
	model.activeChannelState().composer.text = "/clip T-2m T-4m"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatal("/clip with invalid offsets returned a command, want nil (no network call)")
	}
	if got := model.activeChannelState().notice.text; !strings.Contains(got, "further in the past") {
		t.Fatalf("notice = %q, want offset-order error", got)
	}
}

func TestLiveShellClipInputUnavailableWithoutClipManager(t *testing.T) {
	model := newLiveModelWithClock("example", config.Default(), livechattest.NewFake(1), nil)
	model.focus = focusComposer
	model.activeChannelState().composer.text = "/clip"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatal("/clip with no clipManager returned a command, want nil")
	}
	if got := model.activeChannelState().notice.text; !strings.Contains(got, "twi login") {
		t.Fatalf("notice = %q, want login hint", got)
	}
}

func TestClipCreateFailureIsUserFriendlyOnMissingScope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: clips:edit"}`)
	}))
	defer server.Close()

	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{Clips: helix.NewClipsClient(helix.ClipsClientConfig{Endpoint: server.URL})})
	state := model.channels.ensure("example")
	state.broadcaster.id = "123"
	model.channels.active = "example"

	cmd := model.scheduleClipCreate(state, clipOffsets{})
	msg := cmd().(clipCreatedMsg)
	if !broadcast.IsMissingScope(msg.err) {
		t.Fatalf("err = %v, want a missing-scope error", msg.err)
	}
	model = model.applyClipCreated(msg)
	if !strings.Contains(state.notice.text, "twi login") {
		t.Fatalf("notice = %q, want re-login hint", state.notice.text)
	}
}

func TestClipCreateFailureIsUserFriendlyOnNotLive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Not Found","status":404,"message":"broadcaster not streaming"}`)
	}))
	defer server.Close()

	cfg := config.Default()
	model := newMockModel("example", cfg)
	useBroadcast(&model, "", broadcast.Ports{Clips: helix.NewClipsClient(helix.ClipsClientConfig{Endpoint: server.URL})})
	state := model.channels.ensure("example")
	state.broadcaster.id = "123"
	model.channels.active = "example"

	cmd := model.scheduleClipCreate(state, clipOffsets{})
	msg := cmd().(clipCreatedMsg)
	if !broadcast.IsClipCreationUnavailable(msg.err) {
		t.Fatalf("err = %v, want a not-live error", msg.err)
	}
	model = model.applyClipCreated(msg)
	if !strings.Contains(state.notice.text, "not currently live") {
		t.Fatalf("notice = %q, want not-live hint", state.notice.text)
	}
}

func TestClipCreatedAfterChannelCloseDoesNotResurrectChannel(t *testing.T) {
	model := newMockModel("example", config.Default())
	model, _ = model.closeChannel("example")
	if model.channelIsOpen("example") {
		t.Fatal("test setup: channel still open after closeChannel")
	}

	model = model.applyClipCreated(clipCreatedMsg{
		channel: "example",
		clip:    broadcast.Clip{ID: "abc", EditURL: "https://clips.twitch.tv/abc/edit"},
	})
	if model.channelIsOpen("example") {
		t.Fatal("clip completing after the channel was closed resurrected it")
	}
}
