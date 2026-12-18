package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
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
