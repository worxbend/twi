package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// joiningChatClient is a livechattest.Fake that also implements ChannelJoiner,
// standing in for the live IRC transport so tests can assert that opening
// and closing a channel reaches the wire.
type joiningChatClient struct {
	*livechattest.Fake
	mu          sync.Mutex
	joined      []string
	departed    []string
	hasDeadline bool
	onOp        func(op, channel string)
}

func newJoiningChatClient() *joiningChatClient {
	return &joiningChatClient{Fake: livechattest.NewFake(1)}
}

func (c *joiningChatClient) JoinChannel(ctx context.Context, channel string) error {
	_, ok := ctx.Deadline()
	if c.onOp != nil {
		c.onOp("join", channel)
	}
	c.mu.Lock()
	c.hasDeadline = c.hasDeadline || ok
	c.joined = append(c.joined, channel)
	c.mu.Unlock()
	return nil
}

func (c *joiningChatClient) PartChannel(ctx context.Context, channel string) error {
	_, ok := ctx.Deadline()
	if c.onOp != nil {
		c.onOp("part", channel)
	}
	c.mu.Lock()
	c.hasDeadline = c.hasDeadline || ok
	c.departed = append(c.departed, channel)
	c.mu.Unlock()
	return nil
}

func emptyChannelModel(t *testing.T, client livechat.Source) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = nil
	model := newLiveModelWithClockAndOptions("", cfg, client, nil, ClientOptions{})
	model.width, model.height = 96, 24
	return model
}

func TestEmptyChannelSetRendersEmptyStateAndRefusesSends(t *testing.T) {
	model := emptyChannelModel(t, livechattest.NewFake(1))
	if !model.channels.empty() {
		t.Fatal("channels.empty() = false for a channel-less start, want true")
	}

	view := model.View().Content
	for _, want := range []string{"No channels open.", "/channels", "no channel open"} {
		if !strings.Contains(view, want) {
			t.Fatalf("empty-state view missing %q:\n%s", want, view)
		}
	}
	activeChannelState( // Sending with nothing open must fail locally rather than reaching a
		// transport with an empty channel name.
		model).composer.text = "hello"
	model.focus = focusComposer
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("send with no channel returned command %#v, want nil", cmd)
	}
	notice := activeChannelState(model).composer.notice
	if notice.Kind != widget.NoticeError || !strings.Contains(notice.Text, "no channel open") {
		t.Fatalf("notice = %+v, want the no-channel error", notice)
	}
}

func TestOpenChannelJoinsTransportAndClosingParts(t *testing.T) {
	client := newJoiningChatClient()
	model := emptyChannelModel(t, client)
	joinAlpha := openChannel(&model, "#Alpha")
	if got, want := activeChannelName(model), "Alpha"; got != want {
		t.Fatalf("active channel after open = %q, want %q", got, want)
	}
	if len(client.joined) != 0 {
		t.Fatalf("openChannel joined synchronously: %#v, want async tea.Cmd", client.joined)
	}
	if joinAlpha == nil {
		t.Fatal("openChannel returned nil cmd, want async join command")
	}
	joinAlpha()
	if got := client.joined; len(got) != 1 || got[0] != "Alpha" || !client.hasDeadline {
		t.Fatalf("joined = %#v deadline=%v, want [Alpha] with timeout deadline", got, client.hasDeadline)
	}
	joinBeta := openChannel(&model, "beta")
	if joinBeta == nil {
		t.Fatal("openChannel(beta) returned nil cmd")
	}
	joinBeta()
	// Reopening an open channel switches to it without a second join.
	if reopen := openChannel(&model, "alpha"); reopen != nil {
		t.Fatal("reopening an open channel returned non-nil cmd, want nil")
	}
	if got := len(client.joined); got != 2 {
		t.Fatalf("join count after reopening = %d, want 2", got)
	}
	if got, want := activeChannelName(model), "Alpha"; got != want {
		t.Fatalf("active channel after reopen = %q, want %q", got, want)
	}
	partAlpha := closeChannel(&model, "alpha")
	if len(client.departed) != 0 {
		t.Fatalf("closeChannel parted synchronously: %#v, want async tea.Cmd", client.departed)
	}
	if partAlpha == nil {
		t.Fatal("closeChannel returned nil cmd, want async part command")
	}
	partAlpha()
	if got := client.departed; len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("departed = %#v, want [alpha]", got)
	}
	if got, want := activeChannelName(model), "beta"; got != want {
		t.Fatalf("active channel after close = %q, want %q", got, want)
	}
	// Closing the last channel lands back on the empty state instead of
	// leaving a phantom channel behind.
	if partBeta := closeChannel(&model, "beta"); partBeta != nil {
		partBeta()
	}
	if !model.channels.empty() {
		t.Fatalf("channels after closing the last one = %#v, want empty", model.channels.channelNames())
	}
}

func TestComposerChannelsCommandOpensPickerOrNamedChannel(t *testing.T) {
	model := emptyChannelModel(t, livechattest.NewFake(1))
	model.focus = focusComposer
	activeChannelState(model).composer.text = "/channels"
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if model.overlays.active != overlayChannels {
		t.Fatal("channelPicker.open after /channels = false, want true")
	}
	if got := activeChannelState(model).composer.text; got != "" {
		t.Fatalf("composer text after /channels = %q, want empty", got)
	}
	closeOverlay(&model, overlayChannels)
	activeChannelState(model).composer.text = "/channels #alpha"
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if model.overlays.active == overlayChannels {
		t.Fatal("channelPicker.open after /channels <name> = true, want false")
	}
	if got, want := activeChannelName(model), "alpha"; got != want {
		t.Fatalf("active channel after /channels alpha = %q, want %q", got, want)
	}
}

func TestChannelPickerEntriesListOpenFollowedAndTypedNames(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha"}
	model := newMockModel("alpha", cfg)
	model.followedChannels.Channels = []broadcast.FollowedChannel{
		{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"},
		{BroadcasterLogin: "alpha", BroadcasterName: "Alpha"},
	}

	entries := channelPickerEntries(model)
	if len(entries) < 2 || entries[0].login != "alpha" || !entries[0].open {
		t.Fatalf("entries = %#v, want the open channel first", entries)
	}
	// An already-open channel must not also appear as a follow suggestion.
	seen := 0
	for _, entry := range entries {
		if twitch.ChannelKey(entry.login) == "alpha" {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("alpha appeared %d times, want 1", seen)
	}

	// A partial query keeps the real match first so enter opens #gamma, with
	// the typed name offered after it.
	model.overlays.channelPicker.Query = "gam"
	entries = channelPickerEntries(model)
	if len(entries) != 2 || entries[0].login != "gamma" || !entries[0].followed {
		t.Fatalf("filtered entries = %#v, want followed gamma first", entries)
	}
	if !entries[1].literal || entries[1].login != "gam" {
		t.Fatalf("second entry = %#v, want the literal typed name", entries[1])
	}

	// A name matching nothing is still offered verbatim, so unfollowed
	// channels are reachable.
	model.overlays.channelPicker.Query = "somebodyelse"
	entries = channelPickerEntries(model)
	if len(entries) != 1 || entries[0].login != "somebodyelse" || !entries[0].literal {
		t.Fatalf("entries for an unknown name = %#v, want a literal entry", entries)
	}
}

func TestChannelPickerEnterOpensSelection(t *testing.T) {
	client := newJoiningChatClient()
	model := emptyChannelModel(t, client)
	model.followedChannels.Channels = []broadcast.FollowedChannel{{BroadcasterLogin: "gamma"}}
	model.overlays.active = overlayChannels

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if model.overlays.active == overlayChannels {
		t.Fatal("channelPicker.open after enter = true, want false")
	}
	if got, want := activeChannelName(model), "gamma"; got != want {
		t.Fatalf("active channel after picker enter = %q, want %q", got, want)
	}
	if len(client.joined) != 0 {
		t.Fatalf("picker enter joined synchronously: %#v, want async cmd", client.joined)
	}
	(&shellHarness{t: t, m: model}).run(cmd)
	if got := client.joined; len(got) != 1 || got[0] != "gamma" {
		t.Fatalf("joined = %#v, want [gamma]", got)
	}
}

func TestChannelTransportOpsSerializeAcrossConcurrentCommands(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	inFlight, maxInFlight := 0, 0
	client := newJoiningChatClient()
	client.onOp = func(op, _ string) {
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()
		if op == "join" {
			close(started)
			<-release
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
	}

	h := &shellHarness{t: t, m: emptyChannelModel(t, client)}
	joinCmd := openChannel(&h.m, "alpha")
	partCmd := closeChannel(&h.m, "alpha")
	done := make(chan struct{}, 2)
	go func() { joinCmd(); done <- struct{}{} }()
	<-started
	go func() { partCmd(); done <- struct{}{} }()
	close(release)
	<-done
	<-done
	if maxInFlight != 1 {
		t.Fatalf("max concurrent channel transport ops = %d, want 1 (serialized)", maxInFlight)
	}
}

// twoChannelHarness is a live shell with #alpha active and #beta open.
func twoChannelHarness(t *testing.T, client livechat.Source) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	return newLiveHarness(t, "alpha", cfg, client)
}

// closeActiveChannel closes the active channel, name, with the space x chord.
func closeActiveChannel(t *testing.T, h *shellHarness, name string) {
	t.Helper()
	h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"})
	if h.channel(name) != nil {
		t.Fatalf("test setup: #%s still open after space x", name)
	}
}

func TestStreamStatusResultAfterCloseDoesNotResurrectChannel(t *testing.T) {
	h := twoChannelHarness(t, livechattest.NewFake(1))
	closeActiveChannel(t, h, "alpha")

	h.send(streamStatusResolvedMsg{results: []broadcast.StreamInfo{
		{UserLogin: "alpha", Live: true},
		{UserLogin: "beta", Live: true},
	}})

	if h.channel("alpha") != nil {
		t.Fatal("stream-status poll answering after close resurrected #alpha")
	}
	if beta := h.channel("beta"); !beta.stream.live || !beta.stream.known {
		t.Fatalf("#beta live=%v known=%v, want the poll applied to the open channel", beta.stream.live, beta.stream.known)
	}
}

func TestReconnectCompletionAfterCloseDoesNotResurrectChannel(t *testing.T) {
	ctrlR := tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}
	for _, tt := range []struct {
		name string
		err  error
	}{
		{name: "success", err: nil},
		{name: "unavailable", err: livechat.ErrReconnectUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := livechattest.NewFake(1)
			if err := client.QueueReconnectError(tt.err); err != nil {
				t.Fatalf("QueueReconnectError returned error: %v", err)
			}
			h := twoChannelHarness(t, client)
			reconnect := h.press(ctrlR)
			closeActiveChannel(t, h, "alpha")

			h.run(reconnect)

			if h.channel("alpha") != nil {
				t.Fatal("reconnect completing after close resurrected #alpha")
			}
			if h.press(ctrlR) == nil {
				t.Fatal("ctrl+r after the late completion returned nil, want the reconnect no longer in flight")
			}
		})
	}
}

func TestReconnectWithNoChannelOpenReportsOnEmptyState(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = nil
	h := newLiveHarness(t, "", cfg, livechattest.NewFake(1))

	h.run(h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}))

	if got, want := h.status().Status, livechat.ConnectionConnecting; got != want {
		t.Fatalf("empty-state status after reconnect = %q, want %q", got, want)
	}
}

func TestTransportEventsAfterCloseDoNotResurrectChannel(t *testing.T) {
	for _, tt := range []struct {
		name string
		msg  tea.Msg
	}{
		{name: "connection state", msg: chatClientConnectionStateMsg{ok: true, state: livechat.ConnectionState{
			Status: livechat.ConnectionConnected, Channel: "alpha", Detail: "late notice",
		}}},
		{name: "moderation", msg: chatClientModerationMsg{ok: true, event: twitch.ModerationEvent{
			Type: twitch.ModerationChatCleared, Channel: "alpha",
		}}},
		{name: "user state", msg: chatClientUserStateMsg{ok: true, state: twitch.UserState{
			Channel: "alpha", DisplayName: "Me",
		}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := twoChannelHarness(t, livechattest.NewFake(1))
			closeActiveChannel(t, h, "alpha")

			h.send(tt.msg)

			if h.channel("alpha") != nil {
				t.Fatalf("%s for a closed channel resurrected #alpha", tt.name)
			}
		})
	}
}

func TestFollowedChannelsMissingScopeReportsRecoveryHint(t *testing.T) {
	model := emptyChannelModel(t, livechattest.NewFake(1))
	model.overlays.channelPicker = channelPickerState{loading: true}
	model.overlays.active = overlayChannels
	applyFollowedChannels(&model, followedChannelsResolvedMsg{
		err: broadcast.NewChannelAPIError(
			broadcast.ChannelAPIMissingScope, 401, errors.New("twitch Get Followed Channels returned HTTP 401")),
	})
	if model.overlays.channelPicker.loading {
		t.Fatal("loading = true after a failed lookup, want false")
	}
	if !strings.Contains(model.overlays.channelPicker.err, "user:read:follows") {
		t.Fatalf("err = %q, want it to name the missing scope", model.overlays.channelPicker.err)
	}
}
