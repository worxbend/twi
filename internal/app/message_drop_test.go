package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

type fakeDropCounter struct {
	livechat.Source
	dropped uint64
}

func (f *fakeDropCounter) DroppedMessages() uint64 { return f.dropped }

// TestStatusLineShowsDroppedMessages keeps the loss visible. Dropping is only
// an acceptable trade if the user finds out from the UI rather than from a
// viewer asking why their message was ignored.
func TestStatusLineShowsDroppedMessages(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg.Shell(), &appFakeClock{now: time.Now()})
	model.services.client = &fakeDropCounter{dropped: 143}

	status := ansi.Strip(statusLine(model, 120))
	if !strings.Contains(status, " 143 dropped ") {
		t.Fatalf("status line = %q, want it to report 143 dropped", status)
	}
}

func TestStatusLineOmitsDropCounterWhenNothingDropped(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg.Shell(), &appFakeClock{now: time.Now()})
	model.services.client = &fakeDropCounter{dropped: 0}

	if status := ansi.Strip(statusLine(model, 120)); strings.Contains(status, "dropped") {
		t.Fatalf("status line = %q, want no drop counter when nothing was dropped", status)
	}
}

// TestStatusLineHandlesSourcesThatCannotDrop covers mock mode and fakes, which
// do not implement the capability at all.
func TestStatusLineHandlesSourcesThatCannotDrop(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg.Shell(), &appFakeClock{now: time.Now()})

	if got := droppedMessageCount(model); got != 0 {
		t.Fatalf("droppedMessageCount = %d for a source with no counter, want 0", got)
	}
	if status := ansi.Strip(statusLine(model, 120)); strings.Contains(status, "dropped") {
		t.Fatalf("status line = %q, want no drop counter in mock mode", status)
	}
}

// malformedCountingClient is a live client whose transport skipped malformed
// notifications.
type malformedCountingClient struct {
	*livechattest.Fake
	malformed uint64
}

func (c *malformedCountingClient) MalformedNotifications() uint64 { return c.malformed }

// TestStatusLineShowsMalformedNotifications (T-198): a Twitch schema change
// that makes notifications unparseable must be visible even when the notice
// for each one never reached the chat pane.
func TestStatusLineShowsMalformedNotifications(t *testing.T) {
	tests := []struct {
		name        string
		malformed   uint64
		wantCounter string
	}{
		{name: "skipped notifications are shown", malformed: 4, wantCounter: "4 malformed"},
		{name: "nothing skipped shows no counter", malformed: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &malformedCountingClient{Fake: livechattest.NewFake(1), malformed: tt.malformed}
			h := newLiveHarness(t, "example", config.Default(), client)
			h.resize(120, 24)

			view := h.view()
			if strings.Contains(view, "malformed") != (tt.wantCounter != "") || !strings.Contains(view, tt.wantCounter) {
				t.Fatalf("status bar want counter %q, got:\n%s", tt.wantCounter, view)
			}
		})
	}
}
