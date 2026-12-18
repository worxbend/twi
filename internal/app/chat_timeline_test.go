package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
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

func TestTimelineZeroAndNilReceiverSafety(t *testing.T) {
	acceptAll := func(twitch.ChatMessage, timeline.MessageTraits) bool { return true }

	var nilTimeline *chatTimeline
	nilTimeline.QueueReveal("r/1", twitch.ChatMessage{ID: "m1"})
	nilTimeline.removeMessageAt(0)
	if _, ok := nilTimeline.last(acceptAll); ok {
		t.Fatal("nil timeline last = true, want false")
	}
	if got := nilTimeline.replyable(acceptAll); len(got) != 0 {
		t.Fatalf("nil timeline replyable = %v, want empty", got)
	}

	var zero chatTimeline
	zero.QueueReveal("r/1", twitch.ChatMessage{ID: "a1", Text: "animating"})
	if got := zero.activeMessages["r/1"].ID; got != "a1" {
		t.Fatalf("QueueReveal on zero timeline stored %q, want a1", got)
	}

	bare := chatTimeline{
		messages: []twitch.ChatMessage{
			{ID: "s1", AuthorLogin: "alice", Text: "one"},
			{ID: "s2", AuthorLogin: "bob", Text: "two"},
		},
	}
	if msg, ok := bare.last(acceptAll); !ok || msg.ID != "s2" {
		t.Fatalf("bare last = (%q, %v), want (s2, true)", msg.ID, ok)
	}
	if got := bare.replyable(acceptAll); len(got) != 2 {
		t.Fatalf("bare replyable len = %d, want 2", len(got))
	}
	bare.traits = nil
	bare.removeMessageAt(0)
	if len(bare.messages) != 1 || bare.messages[0].ID != "s2" || len(bare.traits) != 1 {
		t.Fatalf("after removeMessageAt: messages=%d traits=%d", len(bare.messages), len(bare.traits))
	}
}

func TestChannelLookupNilSafety(t *testing.T) {
	var nilSet *channelStateSet
	if got := nilSet.applyConnectionState(livechat.ConnectionState{Status: livechat.ConnectionConnected}); got != nil {
		t.Fatalf("nil applyConnectionState = %v, want nil", got)
	}
	if got := nilSet.statusOf(""); got != (livechat.ConnectionState{}) {
		t.Fatalf("nil statusOf(\"\") = %+v, want zero", got)
	}
	if got := nilSet.statusOf("alpha"); got != (livechat.ConnectionState{}) {
		t.Fatalf("nil statusOf(alpha) = %+v, want zero", got)
	}
}

// TestBareChannelStateDrawsThroughViewport covers a channelState built
// without newState: no row cache and no reveal queue. ensureViewport gives
// it both a cache and a projection, so its one queued reveal is counted and
// drawn like any other channel's.
func TestBareChannelStateDrawsThroughViewport(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 80, 20
	bare := &channelState{name: "alpha"}
	bare.timeline.QueueReveal("r/1", twitch.ChatMessage{ID: "m1", Text: "hi"})
	model.channels.states[twitch.ChannelKey("alpha")] = bare
	layout := model.layout()

	if got := chatRowCount(model, layout); got != 1 {
		t.Fatalf("chatRowCount with a bare state = %d, want 1", got)
	}
	if got := visibleChatRows(model, layout); len(got) != 1 {
		t.Fatalf("visibleChatRows with a bare state drew %d rows, want 1: %q", len(got), got)
	}
	if bare.timeline.rowCache == nil || bare.timeline.viewport == nil {
		t.Fatal("a bare state drew without a row cache and viewport")
	}
}

func TestRawTagRingBufferPreservesOrderEvictionAndZeroWarmAllocs(t *testing.T) {
	var tl chatTimeline
	total := retainedRawTagMessages + 50
	for i := range total {
		msg := twitch.ChatMessage{ID: fmt.Sprintf("m-%d", i), RawTags: map[string]string{"k": fmt.Sprintf("%d", i)}}
		parkRawTags(&tl, &msg)
		if msg.RawTags != nil {
			t.Fatalf("message %d retained RawTags on struct", i)
		}
	}
	if len(tl.rawTags) != retainedRawTagMessages || tl.rawTagCount != retainedRawTagMessages {
		t.Fatalf("retained=%d count=%d, want %d", len(tl.rawTags), tl.rawTagCount, retainedRawTagMessages)
	}
	if tl.tagsForInspect(twitch.ChatMessage{ID: "m-49"}) != nil || tl.tagsForInspect(twitch.ChatMessage{ID: "m-50"})["k"] != "50" {
		t.Fatal("ring evicted wrong boundary IDs")
	}
	// Duplicate ID overwrites map without shifting count or order.
	dup := twitch.ChatMessage{ID: "m-50", RawTags: map[string]string{"k": "updated"}}
	parkRawTags(&tl, &dup)
	if tl.rawTagCount != retainedRawTagMessages || tl.tagsForInspect(twitch.ChatMessage{ID: "m-50"})["k"] != "updated" {
		t.Fatal("duplicate ID update corrupted ring state")
	}
	// Middle drop removes target and preserves remaining eviction order.
	dropRawTags(&tl, "m-60")
	if tl.tagsForInspect(twitch.ChatMessage{ID: "m-60"}) != nil || tl.rawTagCount != retainedRawTagMessages-1 {
		t.Fatal("middle drop failed")
	}
	// Warm parking allocates zero times (reusing prebuilt IDs and tag maps).
	warmIDs := make([]string, 32)
	warmTags := map[string]string{"a": "b"}
	for i := range warmIDs {
		warmIDs[i] = fmt.Sprintf("warm-%d", i)
	}
	idx := 0
	allocs := testing.AllocsPerRun(20, func() {
		msg := twitch.ChatMessage{ID: warmIDs[idx%len(warmIDs)], RawTags: warmTags}
		idx++
		parkRawTags(&tl, &msg)
	})
	if allocs != 0 {
		t.Fatalf("warm parkRawTags allocated %.1f times/op, want 0", allocs)
	}
}
