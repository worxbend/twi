package app

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

// TestViewIsPureWithoutFrameTicks pins View to model state. With motion off
// no frame tick lands, and production injects no clock, so chat ages are
// measured from the last Update. Time passing alone must not change a frame;
// the next Update must.
func TestViewIsPureWithoutFrameTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useUTCLocal(t)
		cfg := config.Default()
		cfg.UI.AnimationMode = display.MotionOff
		h := newLiveHarness(t, "example", cfg, nil)
		sent := time.Now().Add(-30 * time.Second)
		harnessSeedSettled(h, []twitch.ChatMessage{{
			ID: "m1", Channel: "example", AuthorLogin: "viewer", DisplayName: "viewer",
			Type: twitch.MessageTypeChat, Text: "hello there", Timestamp: sent,
		}})
		h.resize(80, 24)
		first := h.view()
		// The inline clock is right-aligned in a clock time's width.
		if !strings.Contains(first, "  now viewer") {
			t.Fatalf("a 30-second-old message is not drawn as now:\n%s", first)
		}

		time.Sleep(5 * time.Minute)
		if again := h.view(); again != first {
			t.Fatalf("View changed with no Update in between:\nbefore:\n%s\nafter:\n%s", first, again)
		}

		h.resize(80, 24)
		clock := sent.Format("15:04") + " viewer"
		if updated := h.view(); !strings.Contains(updated, clock) {
			t.Fatalf("after an Update five minutes later the message does not show %q:\n%s", clock, updated)
		}
	})
}
