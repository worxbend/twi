package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// refusingJoinClient is a transport that can join and part channels but
// refuses both, as a closed IRC source does.
type refusingJoinClient struct{ *livechattest.Fake }

func (refusingJoinClient) JoinChannel(context.Context, string) error { return livechat.ErrDisconnected }
func (refusingJoinClient) PartChannel(context.Context, string) error { return livechat.ErrDisconnected }

// partRefusingClient joins channels but refuses to part them.
type partRefusingClient struct{ *livechattest.Fake }

func (partRefusingClient) JoinChannel(context.Context, string) error { return nil }
func (partRefusingClient) PartChannel(context.Context, string) error { return livechat.ErrDisconnected }

// deadlineRecordingClient records how much time its Reconnect was given.
type deadlineRecordingClient struct {
	*livechattest.Fake
	remaining   time.Duration
	hasDeadline bool
}

func (c *deadlineRecordingClient) Reconnect(ctx context.Context) error {
	deadline, ok := ctx.Deadline()
	c.remaining, c.hasDeadline = time.Until(deadline), ok
	return nil
}

// openFromComposer opens channel the way a user does: i enters the
// composer, and "/channels <name>" with enter opens it.
func openFromComposer(h *shellHarness, channel string) tea.Cmd {
	return h.press(
		tea.KeyPressMsg{Text: "i"},
		tea.KeyPressMsg{Text: "/channels " + channel},
		tea.KeyPressMsg{Code: tea.KeyEnter},
	)
}

func TestRefusedJoinMarksTheChannelFailed(t *testing.T) {
	h := newHarness(t, emptyChannelModel(t, refusingJoinClient{livechattest.NewFake(1)}))

	h.run(openFromComposer(h, "beta"))

	got := h.status()
	if got.Channel != "beta" || got.Status != livechat.ConnectionFailed {
		t.Fatalf("status = %q for %q, want %q for beta", got.Status, got.Channel, livechat.ConnectionFailed)
	}
	want := "join failed: " + livechat.SafeDetail(livechat.ErrDisconnected)
	if got.Detail != want {
		t.Fatalf("detail = %q, want %q", got.Detail, want)
	}
	if line := h.statusLine(); !strings.Contains(line, want) {
		t.Fatalf("status line %q does not show %q", line, want)
	}
}

func TestOpenOnATransportThatCannotJoinExplainsWhy(t *testing.T) {
	h := newHarness(t, emptyChannelModel(t, livechattest.NewFake(1)))

	h.run(openFromComposer(h, "beta"))

	got := h.status()
	if got.Channel != "beta" || got.Status != livechat.ConnectionDisconnected {
		t.Fatalf("status = %q for %q, want %q for beta", got.Status, got.Channel, livechat.ConnectionDisconnected)
	}
	if got.Detail != liveJoinUnavailableDetail {
		t.Fatalf("detail = %q, want %q", got.Detail, liveJoinUnavailableDetail)
	}
}

func TestRefusedPartDoesNotReopenTheChannel(t *testing.T) {
	h := twoChannelHarness(t, refusingJoinClient{livechattest.NewFake(1)})
	h.resize(200, 30) // wide enough for the activity column

	h.run(h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"}))

	if got := harnessChannelNames(h); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("open channels after a refused part = %v, want [beta]", got)
	}
	if got := h.status(); got.Channel != "beta" || got.Status == livechat.ConnectionFailed {
		t.Fatalf("#beta status = %q (%q), want the refused part of #alpha to leave it alone", got.Status, got.Detail)
	}
	if view := h.view(); !strings.Contains(view, "#alpha part failed") {
		t.Fatalf("activity does not record the refused part:\n%s", view)
	}
}

func TestRefusedPartLeavesAReopenedChannelAlone(t *testing.T) {
	h := twoChannelHarness(t, partRefusingClient{livechattest.NewFake(1)})
	part := h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"})
	join := openFromComposer(h, "alpha")

	h.run(part) // the refusal lands after #alpha is open again
	h.run(join)

	if got := h.status(); got.Channel != "alpha" || got.Status == livechat.ConnectionFailed {
		t.Fatalf("reopened #alpha status = %q (%q) for %q, want the stale part refusal ignored", got.Status, got.Detail, got.Channel)
	}
}

// firstJoinRefusingClient refuses the first join it is asked for and
// accepts every later join and every part.
type firstJoinRefusingClient struct {
	*livechattest.Fake
	joins atomic.Int32
}

func (c *firstJoinRefusingClient) JoinChannel(context.Context, string) error {
	if c.joins.Add(1) == 1 {
		return livechat.ErrDisconnected
	}
	return nil
}

func (*firstJoinRefusingClient) PartChannel(context.Context, string) error { return nil }

func TestStaleJoinRefusalLeavesAReopenedChannelAlone(t *testing.T) {
	h := twoChannelHarness(t, &firstJoinRefusingClient{Fake: livechattest.NewFake(1)})
	h.resize(200, 30) // wide enough for the activity column
	firstJoin := openFromComposer(h, "gamma")
	leaveComposerByKey(h)
	part := h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"})
	if got := harnessChannelNames(h); slices.Contains(got, "gamma") {
		t.Fatalf("test setup: open channels after space x = %v, want #gamma closed", got)
	}
	secondJoin := openFromComposer(h, "gamma")
	leaveComposerByKey(h)

	h.run(firstJoin) // the refusal of the first join lands after #gamma is open again
	h.run(part)
	h.run(secondJoin)

	if got := harnessActiveChannel(h); got != "gamma" {
		t.Fatalf("active channel = %q, want the reopened gamma", got)
	}
	if got := h.status(); got.Status == livechat.ConnectionFailed {
		t.Fatalf("reopened #gamma status = %q (%q), want the stale join refusal ignored", got.Status, got.Detail)
	}
	if view := h.view(); !strings.Contains(view, "#gamma join failed") {
		t.Fatalf("activity does not record the refused join:\n%s", view)
	}
}

func TestOwnPartEchoDoesNotReopenAClosedChannel(t *testing.T) {
	h := twoChannelHarness(t, newJoiningChatClient())
	h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"}) // close #alpha

	// Twitch confirms a part with the account's own PART, which the IRC
	// transport forwards as a membership event.
	h.send(chatClientMembershipMsg{ok: true, membership: twitch.MembershipEvent{
		Type: twitch.MembershipPart, Channel: "alpha", Login: "viewer", At: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC),
	}})

	if got := harnessChannelNames(h); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("open channels after the own PART echo = %v, want [beta]", got)
	}
}

func TestLateMessageDoesNotReopenAClosedChannel(t *testing.T) {
	h := twoChannelHarness(t, newJoiningChatClient())
	h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "x"}) // close #alpha

	h.send(chatClientMessageMsg{ok: true, message: twitch.ChatMessage{
		ID: "late-1", Channel: "alpha", AuthorLogin: "someone", Text: "still in flight",
		Timestamp: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), Type: twitch.MessageTypeChat,
	}})

	if got := harnessChannelNames(h); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("open channels after a late #alpha message = %v, want [beta]", got)
	}
}

func TestManualReconnectGetsTheConnectBudget(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	client := &deadlineRecordingClient{Fake: livechattest.NewFake(1)}
	h := newLiveHarness(t, "alpha", cfg, client)

	h.run(h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}))

	if !client.hasDeadline {
		t.Fatal("Reconnect was given no deadline")
	}
	if client.remaining < 29*time.Second || client.remaining > reconnectTimeout {
		t.Fatalf("Reconnect had %v left, want at least 29s and at most %v", client.remaining, reconnectTimeout)
	}
}
