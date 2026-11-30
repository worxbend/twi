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
	if beta.viewport != nil || beta.timeline.viewport != nil {
		t.Fatal("idle channel allocated a viewport")
	}
	if (&channelState{}).ensureViewport() != nil {
		t.Fatal("bare timeline allocated a viewport")
	}
	got := beta.ensureViewport()
	if got == nil || beta.viewport != got || beta.timeline.viewport != got {
		t.Fatal("ensureViewport did not wire the channel and the timeline to one projection")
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
			state := activeChannelState(h.m)
			if len(state.timeline.messages) == 0 {
				break
			}
			target := state.timeline.messages[rng.IntN(len(state.timeline.messages))]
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
		assertViewportMatchesReference(t, h.m, step)
	}
}

func assertViewportMatchesReference(t *testing.T, model shellModel, step int) {
	t.Helper()
	layout := model.layout()
	rows := chatRows(model, layout)
	if got := chatRowCount(model, layout); got != len(rows) {
		t.Fatalf("step %d: chatRowCount = %d, full rebuild %d", step, got, len(rows))
	}

	active := activeChannelState(model)
	offsets := []int{0, 1, 3, active.timeline.scrollOffset, len(rows)}
	seen := make(map[int]struct{}, len(offsets))
	for _, offset := range offsets {
		if _, ok := seen[offset]; ok {
			continue
		}
		seen[offset] = struct{}{}
		active.timeline.scrollOffset = offset
		want := visibleRows(rows, layout.chat.contentHeight, offset)
		got := visibleChatRows(model, layout)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("step %d offset %d: viewport rows differ from the full rebuild (%d rows vs %d)", step, offset, len(got), len(want))
		}
	}
}
