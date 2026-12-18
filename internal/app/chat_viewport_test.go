package app

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

func TestIdleChannelDefersViewport(t *testing.T) {
	set := newChannelStateSet([]string{"alpha", "beta"}, animationConfigFor("off"), nil, 4)
	beta := set.ensure("beta")
	if beta.timeline.viewport != nil {
		t.Fatal("idle channel allocated a viewport")
	}
	if (*channelState)(nil).ensureViewport() != nil {
		t.Fatal("nil state returned a viewport")
	}
	got := beta.ensureViewport()
	if got == nil || beta.timeline.viewport != got {
		t.Fatal("ensureViewport did not wire the timeline to one projection")
	}
	if beta.ensureViewport() != got {
		t.Fatal("ensureViewport allocated a second projection")
	}
}

// TestViewportMatchesFullRebuild pins the retained projection to the
// full-backlog walk it replaces. Append, trim, delete, filter, and resize
// have to leave the same rows the reference builder produces.
func TestViewportMatchesFullRebuild(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.MessageLayout = display.LayoutGrouped
	cfg.Chat.ScrollbackLimit = 24
	h := newMockHarness(t, "example", cfg, nil)
	h.resize(100, 24)

	rng := rand.New(rand.NewPCG(154, 1))
	authors := []string{"alpha", "alpha", "beta", "gamma"}
	for step := range 60 {
		switch rng.IntN(6) {
		case 0, 1, 2:
			author := authors[rng.IntN(len(authors))]
			message := mockIncomingMessage("example", fmt.Sprintf("m-%d", step), fmt.Sprintf("line %d from %s with enough text to wrap the column", step, author))
			message.AuthorLogin = author
			message.DisplayName = author
			h.send(chatArrived(message))
		case 3:
			h.send(tea.KeyPressMsg{Text: "1"})
		case 4:
			width := 70 + rng.IntN(50)
			height := 16 + rng.IntN(20)
			h.resize(width, height)
		default:
			messages := h.messages()
			if len(messages) == 0 {
				break
			}
			target := messages[rng.IntN(len(messages))]
			h.send(chatClientModerationMsg{
				event: twitch.ModerationEvent{
					Type:            twitch.ModerationMessageDeleted,
					Channel:         "example",
					TargetMessageID: target.ID,
				},
				ok: true,
			})
		}
		if step%5 == 4 {
			h.send(tea.KeyPressMsg{Code: tea.KeyPgUp})
		}
		assertViewportMatchesReference(t, h, step)
	}
}

func assertViewportMatchesReference(t *testing.T, h *shellHarness, step int) {
	t.Helper()
	layout := harnessLayout(h)
	rows := chatRows(h.m, layout)
	if got := chatRowCount(h.m, layout); got != len(rows) {
		t.Fatalf("step %d: chatRowCount = %d, full rebuild %d", step, got, len(rows))
	}

	offsets := []int{0, 1, 3, h.scroll(), len(rows)}
	seen := make(map[int]struct{}, len(offsets))
	for _, offset := range offsets {
		if _, ok := seen[offset]; ok {
			continue
		}
		seen[offset] = struct{}{}
		harnessSetScroll(h, offset)
		want := visibleRows(rows, layout.chat.contentHeight, offset)
		got := visibleChatRows(h.m, layout)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("step %d offset %d: viewport rows differ from the full rebuild (%d rows vs %d)", step, offset, len(got), len(want))
		}
	}
}

// TestAnimatingRowCountMatchesCollectedBlocks pins the count-only walk to the
// blocks visibleWindow draws while reveals are in flight, and keeps it free
// of allocations: chatRowCount runs it on several Update paths per message.
func TestAnimatingRowCountMatchesCollectedBlocks(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	h := newMockHarness(t, "example", cfg, nil)
	h.resize(100, 24)
	for i, author := range []string{"alpha", "alpha", "beta", "alpha", "gamma"} {
		message := mockIncomingMessage("example", fmt.Sprintf("m-%d", i), fmt.Sprintf("line %d from %s with enough text to wrap the column", i, author))
		message.AuthorLogin, message.DisplayName = author, author
		h.send(chatArrived(message))
	}
	state := h.channel("example")
	if len(state.timeline.activeOrder) == 0 {
		t.Fatal("no reveal in flight; the test needs animating messages")
	}
	viewport := state.ensureViewport()
	viewport.ensure(h.m, state, harnessLayout(h))
	if got, want := viewport.animatingRowCount(), animatingSpan(viewport.collectAnimating()); got != want {
		t.Fatalf("animatingRowCount = %d, collected blocks span %d", got, want)
	}
	if allocs := testing.AllocsPerRun(20, func() { _ = viewport.animatingRowCount() }); allocs != 0 {
		t.Fatalf("animatingRowCount allocs = %v, want 0", allocs)
	}
	layout := harnessLayout(h)
	want := visibleRows(chatRows(h.m, layout), layout.chat.contentHeight, state.timeline.scrollOffset)
	if got := visibleChatRows(h.m, layout); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("visible rows differ from the full rebuild while animating (%d rows vs %d)", len(got), len(want))
	}
}
