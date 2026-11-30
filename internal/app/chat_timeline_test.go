package app

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// TestRevealOrderStaysConsistentAcrossClear pins the reveal bookkeeping
// invariant (SHELL-009): every id in activeOrder has an activeMessages entry
// and the two never differ in length, through enqueue, a partial settle, a
// CLEARCHAT and a second enqueue. It also pins that CLEARCHAT leaves the
// reveal queue alone, so a reveal it orphaned completes without reappearing.
func TestRevealOrderStaysConsistentAcrossClear(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	state := h.channel("example")
	tick := func() {
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
		assertRevealOrderConsistent(t, state)
	}

	h.send(chatArrived(mockIncomingMessage("example", "short", "hi")))
	h.send(chatArrived(mockIncomingMessage("example", "long", strings.Repeat("a long reveal ", 12))))
	assertRevealOrderConsistent(t, state)
	if got := len(state.timeline.activeOrder); got != 2 {
		t.Fatalf("reveals in flight after enqueue = %d, want 2", got)
	}

	for i := 0; len(state.timeline.activeOrder) == 2; i++ {
		if i > 1000 {
			t.Fatal("the short reveal never settled")
		}
		tick()
	}
	if got := len(state.timeline.activeOrder); got != 1 {
		t.Fatalf("reveals in flight after a partial settle = %d, want 1", got)
	}

	h.send(chatClientModerationMsg{ok: true, event: twitch.ModerationEvent{
		Type: twitch.ModerationChatCleared, Channel: "example",
	}})
	assertRevealOrderConsistent(t, state)
	if len(state.timeline.activeOrder) != 0 || len(state.timeline.messages) != 0 {
		t.Fatalf("after CLEARCHAT: %d reveals, %d messages, want none", len(state.timeline.activeOrder), len(state.timeline.messages))
	}
	if state.timeline.revealQueue.Len() == 0 {
		t.Fatal("CLEARCHAT emptied the reveal queue; it is pinned to leave it")
	}

	h.send(chatArrived(mockIncomingMessage("example", "after", "back again")))
	assertRevealOrderConsistent(t, state)
	if got := len(state.timeline.activeOrder); got != 1 {
		t.Fatalf("reveals in flight after the second enqueue = %d, want 1", got)
	}

	for i := 0; state.timeline.revealQueue.Len() > 0; i++ {
		if i > 1000 {
			t.Fatal("reveals never completed")
		}
		tick()
	}
	if got := len(state.timeline.messages); got != 1 || state.timeline.messages[0].ID != "after" {
		t.Fatalf("settled messages = %+v, want only the post-clear message", state.timeline.messages)
	}
}

func assertRevealOrderConsistent(t *testing.T, state *channelState) {
	t.Helper()
	order := len(state.timeline.activeOrder)
	if order != len(state.timeline.activeMessages) || order != len(state.timeline.activeTraits) {
		t.Fatalf("reveals: order %d, messages %d, traits %d, want equal",
			order, len(state.timeline.activeMessages), len(state.timeline.activeTraits))
	}
	if len(state.timeline.traits) != len(state.timeline.messages) {
		t.Fatalf("len(traits) = %d, len(messages) = %d, want equal", len(state.timeline.traits), len(state.timeline.messages))
	}
	for _, id := range state.timeline.activeOrder {
		if _, ok := state.timeline.activeMessages[id]; !ok {
			t.Fatalf("activeOrder id %q has no activeMessages entry", id)
		}
		if _, ok := state.timeline.activeTraits[id]; !ok {
			t.Fatalf("activeOrder id %q has no activeTraits entry", id)
		}
	}
}
