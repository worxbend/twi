package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestReconnectPreservesChannelStateAndReportsFailureAndRepeatedRequests(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	cfg.DefaultChannels = []string{"alpha", "beta"}
	client := NewFakeChatClient(1)
	if err := client.QueueReconnectError(errors.New("dial failed for oauth:secret-token")); err != nil {
		t.Fatalf("QueueReconnectError returned error: %v", err)
	}
	h := newLiveHarness(t, "alpha", cfg, client)
	alpha := h.channel("alpha")
	beta := h.channel("beta")

	alpha.messages = numberedMockMessages("alpha", 3)
	alpha.composerText = "alpha draft"
	alpha.replyTo = replyContextFromMessage(alpha.messages[1])
	alpha.scrollOffset = 1
	beforeReply := *alpha.replyTo
	beta.messages = numberedMockMessages("beta", 2)
	beta.composerText = "beta draft"
	beta.unread = 2

	cmd := h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+r returned nil command, want reconnect command")
	}
	if !h.m.reconnectInFlight {
		t.Fatal("reconnectInFlight = false, want true")
	}
	if got, want := h.channel("alpha").status.Status, ConnectionReconnecting; got != want {
		t.Fatalf("status after first reconnect request = %q, want %q", got, want)
	}

	if repeatedCmd := h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}); repeatedCmd != nil {
		t.Fatalf("repeated reconnect returned command %#v, want nil", repeatedCmd)
	}
	if !strings.Contains(h.channel("alpha").status.Detail, "already in progress") {
		t.Fatalf("repeated reconnect detail = %q, want in-progress feedback", h.channel("alpha").status.Detail)
	}
	if got, want := client.ReconnectCount(), 0; got != want {
		t.Fatalf("reconnect count before command executes = %d, want %d", got, want)
	}

	h.send(cmd().(reconnectCompletedMsg))
	if h.m.reconnectInFlight {
		t.Fatal("reconnectInFlight after completion = true, want false")
	}
	if got, want := h.channel("alpha").status.Status, ConnectionFailed; got != want {
		t.Fatalf("status after failed reconnect = %q, want %q", got, want)
	}
	detail := h.channel("alpha").status.Detail
	if !strings.Contains(detail, "retry with ctrl+r") {
		t.Fatalf("failed reconnect detail = %q, want retry guidance", detail)
	}
	if strings.Contains(detail, "oauth:secret-token") {
		t.Fatalf("failed reconnect detail leaked token: %q", detail)
	}

	assertReconnectPreservedChannelState(t, h, beforeReply)

	cmd = h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("second ctrl+r returned nil command, want reconnect command")
	}
	h.send(cmd().(reconnectCompletedMsg))
	if got, want := client.ReconnectCount(), 2; got != want {
		t.Fatalf("reconnect count after retry = %d, want %d", got, want)
	}
	if got, want := h.channel("alpha").status.Status, ConnectionConnecting; got != want {
		t.Fatalf("status after successful reconnect = %q, want %q", got, want)
	}
	if !strings.Contains(h.channel("alpha").status.Detail, "waiting for Twitch IRC") {
		t.Fatalf("status detail after successful reconnect = %q, want waiting feedback", h.channel("alpha").status.Detail)
	}
	assertReconnectPreservedChannelState(t, h, beforeReply)
}

func assertReconnectPreservedChannelState(t *testing.T, h *shellHarness, beforeReply composerReplyContext) {
	t.Helper()

	alpha := h.channel("alpha")
	beta := h.channel("beta")
	if alpha == nil || beta == nil {
		t.Fatalf("channel states = %#v, want alpha and beta", h.m.channels.channelNames())
	}
	if got, want := len(alpha.messages), 3; got != want {
		t.Fatalf("alpha history length = %d, want %d", got, want)
	}
	if got, want := len(beta.messages), 2; got != want {
		t.Fatalf("beta history length = %d, want %d", got, want)
	}
	if got, want := alpha.composerText, "alpha draft"; got != want {
		t.Fatalf("alpha composerText = %q, want %q", got, want)
	}
	if alpha.replyTo == nil || *alpha.replyTo != beforeReply {
		t.Fatalf("alpha replyTo = %#v, want %#v", alpha.replyTo, beforeReply)
	}
	if got, want := alpha.scrollOffset, 1; got != want {
		t.Fatalf("alpha scrollOffset = %d, want %d", got, want)
	}
	if got, want := beta.composerText, "beta draft"; got != want {
		t.Fatalf("beta composerText = %q, want %q", got, want)
	}
	if got, want := beta.unread, 2; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
}

func TestScheduleFrameTickRunsContinuouslyWhenAnimationEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)

	cmd := model.scheduleFrameTick()
	if cmd == nil {
		t.Fatal("scheduleFrameTick() = nil, want a tea.Cmd")
	}
	if !model.frames.frameTickScheduled {
		t.Fatal("frameTickScheduled = false after scheduling, want true")
	}
	if second := model.scheduleFrameTick(); second != nil {
		t.Fatal("scheduleFrameTick() while already scheduled returned non-nil, want nil")
	}
}

func TestScheduleFrameTickDisabledWhenAnimationOff(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	model := newMockModel("alpha", cfg)

	if cmd := model.scheduleFrameTick(); cmd != nil {
		t.Fatal("scheduleFrameTick() with animation off returned non-nil, want nil")
	}
}

func TestSplashCoversViewUntilDeadlineOrKeypress(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 22
	model.frames.splashUntil = time.Now().Add(splashDuration)

	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "twi") {
		t.Fatalf("splash view missing wordmark:\n%s", view)
	}
	if strings.Contains(view, "focus=chat") {
		t.Fatalf("splash view leaked normal dashboard content:\n%s", view)
	}

	updated, _ := model.Update(tea.KeyPressMsg{Text: string([]rune("x"))})
	model = updated.(shellModel)
	if model.splashActive() {
		t.Fatal("splashActive() = true after keypress, want false")
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "focus=chat") {
		t.Fatalf("view after splash skip missing normal dashboard content:\n%s", ansi.Strip(model.View().Content))
	}
}

func TestSplashClearsAfterDeadlineWithoutKeypress(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 22
	model.frames.splashUntil = time.Now().Add(-time.Millisecond)

	if model.splashActive() {
		t.Fatal("splashActive() = true after deadline elapsed, want false")
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "focus=chat") {
		t.Fatalf("view after splash deadline missing normal dashboard content:\n%s", ansi.Strip(model.View().Content))
	}
}

func TestScheduleBroadcasterIDLookupResolvesAndCaches(t *testing.T) {
	lookup := &appFakeUserLookup{users: []twitch.UserIdentity{
		{UserID: "100", Login: "alpha"},
	}}
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), NewFakeChatClient(1), nil, ClientOptions{
		UserLookup: lookup,
	})

	cmd := model.scheduleBroadcasterIDLookup()
	if cmd == nil {
		t.Fatal("scheduleBroadcasterIDLookup() = nil, want a command")
	}
	if !model.channels.ensure("alpha").broadcasterIDRequested {
		t.Fatal("broadcasterIDRequested = false after scheduling, want true")
	}
	msg := cmd().(broadcasterIDResolvedMsg)
	model.applyBroadcasterIDResult(msg)
	if got := model.channels.ensure("alpha").broadcasterID; got != "100" {
		t.Fatalf("broadcasterID = %q, want 100", got)
	}

	if cmd := model.scheduleBroadcasterIDLookup(); cmd != nil {
		t.Fatal("scheduleBroadcasterIDLookup() after resolution returned non-nil, want nil (already resolved)")
	}
}

func TestScheduleBroadcasterIDLookupNoAvatarResolver(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), NewFakeChatClient(1), nil, ClientOptions{})
	if cmd := model.scheduleBroadcasterIDLookup(); cmd != nil {
		t.Fatal("scheduleBroadcasterIDLookup() without UserLookup returned non-nil, want nil")
	}
}

func TestScheduleEmoteIndexLookupResolvesAndSkipsWhenCached(t *testing.T) {
	lister := &fakeEmoteListerForApp{global: []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}}
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), NewFakeChatClient(1), nil, ClientOptions{
		EmoteIndex: assets.NewEmoteIndex(lister),
	})

	cmd := model.scheduleEmoteIndexLookup()
	if cmd == nil {
		t.Fatal("scheduleEmoteIndexLookup() = nil, want a command")
	}
	msg := cmd().(emoteIndexResolvedMsg)
	model.applyEmoteIndexResult(msg)
	entries := model.activeEmoteEntries()
	if len(entries) != 11 || entries[0].Name != "Kappa" || entries[1].Name != "✨" {
		t.Fatalf("activeEmoteEntries() = %#v, want Kappa followed by built-in emoji", entries)
	}

	if cmd := model.scheduleEmoteIndexLookup(); cmd != nil {
		t.Fatal("scheduleEmoteIndexLookup() after resolution returned non-nil, want nil (already cached)")
	}
}

func TestApplyEmoteIndexResultPreservesVisibleSelectionsByName(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), NewFakeChatClient(1), nil, ClientOptions{})
	model.emotePicker = emotePickerState{open: true, filterList: filterList{selected: 4}}

	model.applyEmoteIndexResult(emoteIndexResolvedMsg{
		channel: "alpha",
		entries: []assets.EmoteEntry{
			{Name: "Kappa"},
			{Name: "PogChamp"},
		},
	})

	pickerEntries := model.visibleEmotePickerEntries()
	if got := pickerEntries[model.emotePicker.selected].Name; got != "🎉" {
		t.Fatalf("picker selection after resolution = %q, want 🎉", got)
	}
}

func TestScheduleEmoteIndexLookupNoIndex(t *testing.T) {
	model := newLiveModelWithClockAndOptions("alpha", config.Default(), NewFakeChatClient(1), nil, ClientOptions{})
	if cmd := model.scheduleEmoteIndexLookup(); cmd != nil {
		t.Fatal("scheduleEmoteIndexLookup() without EmoteIndex returned non-nil, want nil")
	}
	if entries := model.activeEmoteEntries(); len(entries) != 10 || entries[0].Name != "✨" {
		t.Fatalf("activeEmoteEntries() = %#v, want built-in emoji without an index", entries)
	}
}

func TestApplyStreamStatusResultsUpdatesLiveOfflineAndViewers(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultChannels = []string{"alpha", "beta"}
	model := newUnpolledModel("alpha", cfg)

	startedAt := time.Date(2026, 7, 12, 18, 0, 0, 0, time.UTC)
	model.applyStreamStatusResults([]twitch.StreamInfo{
		{UserLogin: "alpha", Live: true, StartedAt: startedAt, ViewerCount: 99},
		{UserLogin: "beta", Live: false},
	})

	alpha := model.channels.ensure("alpha")
	if !alpha.live || alpha.viewerCount != 99 || !alpha.liveSince.Equal(startedAt) {
		t.Fatalf("alpha state = %+v, want live with viewer_count 99 and matching liveSince", alpha)
	}
	beta := model.channels.ensure("beta")
	if beta.live || !beta.liveSince.IsZero() {
		t.Fatalf("beta state = %+v, want offline with zero liveSince", beta)
	}
	if len(model.activity.activityLog) != 0 {
		t.Fatalf("activityLog after first poll = %#v, want empty (baseline only)", model.activity.activityLog)
	}
}

func TestApplyStreamStatusResultsLogsLiveOfflineTransitionsAfterBaseline(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultChannels = []string{"alpha"}
	model := newUnpolledModel("alpha", cfg)

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.activityLog) != 0 {
		t.Fatalf("activityLog after baseline poll = %#v, want empty", model.activity.activityLog)
	}

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.activityLog) != 1 || model.activity.activityLog[0].Kind != activityStreamStatus || model.activity.activityLog[0].Text != "stream went live" {
		t.Fatalf("activityLog after going live = %#v, want one \"stream went live\" entry", model.activity.activityLog)
	}

	// Polling again with the same live status must not re-report it.
	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.activityLog) != 1 {
		t.Fatalf("activityLog after repeat poll = %#v, want still 1 entry", model.activity.activityLog)
	}

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.activityLog) != 2 || model.activity.activityLog[1].Text != "stream went offline" {
		t.Fatalf("activityLog after going offline = %#v, want a second \"stream went offline\" entry", model.activity.activityLog)
	}
}

func TestStatusLineShowsLiveOrOfflineAtSufficientWidth(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").live = false

	offline := model.statusLine(100)
	if !strings.Contains(offline, "OFFLINE") {
		t.Fatalf("status line missing OFFLINE badge:\n%s", offline)
	}

	model.channels.ensure("alpha").live = true
	model.channels.ensure("alpha").liveSince = time.Time{}
	live := model.statusLine(100)
	if !strings.Contains(live, "LIVE") {
		t.Fatalf("status line missing LIVE badge:\n%s", live)
	}
}

func TestStatusLineOmitsMetricsWhenNarrow(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	narrow := model.statusLine(40)
	if strings.Contains(narrow, "OFFLINE") || strings.Contains(narrow, "LIVE") {
		t.Fatalf("narrow status line unexpectedly includes metrics:\n%s", narrow)
	}
}

func TestFormatElapsedRendersHoursOnlyWhenPresent(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0:00"},
		{90 * time.Second, "1:30"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
		{-time.Second, "0:00"},
	}
	for _, c := range cases {
		if got := formatElapsed(c.d); got != c.want {
			t.Fatalf("formatElapsed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestUpdateFrameMsgAdvancesAndReschedules(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.frames.frameTickScheduled = true

	now := time.Now()
	updated, cmd := model.Update(animation.FrameMsg{At: now})
	model = updated.(shellModel)

	if model.frames.lastFrameAt != now {
		t.Fatalf("lastFrameAt = %v, want %v", model.frames.lastFrameAt, now)
	}
	if cmd == nil {
		t.Fatal("Update(FrameMsg) returned nil cmd, want a re-scheduled frame tick")
	}
	if !model.frames.frameTickScheduled {
		t.Fatal("frameTickScheduled = false after FrameMsg, want true")
	}
}
