package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
)

func TestClampScrollKeepsOffsetInsideBacklog(t *testing.T) {
	cases := []struct {
		name   string
		offset int
		want   func(maxScroll int) int
	}{
		{"live tail stays at zero", 0, func(int) int { return 0 }},
		{"negative offset resets to zero", -3, func(int) int { return 0 }},
		{"offset inside backlog is kept", 2, func(int) int { return 2 }},
		{"offset past backlog stops at the oldest row", 10_000, func(maxScroll int) int { return maxScroll }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.channel("example").timeline.seedSettled(numberedMockMessages("example", 30))
			h.resize(72, 12)
			maxScroll := h.m.maxScrollOffset()
			if maxScroll <= 2 {
				t.Fatalf("test setup failed: maxScrollOffset = %d, want > 2", maxScroll)
			}

			h.channel("example").timeline.scrollOffset = tc.offset
			h.m.clampScroll()

			if got, want := h.scroll(), tc.want(maxScroll); got != want {
				t.Fatalf("scroll() after clamp = %d, want %d", got, want)
			}
		})
	}
}

func TestCompletingRevealBatchWhileScrolledKeepsViewport(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", config.Default(), clock)
	h.channel("example").timeline.seedSettled(numberedMockMessages("example", 30))
	h.resize(72, 12)
	const batch = 3
	for i := range batch {
		h.send(chatArrived(mockIncomingMessage("example", fmt.Sprintf("batch-%d", i), "reveal settles in a batch while scrolled")))
	}
	queueLen := func() int { return h.channel("example").timeline.revealQueue.Len() }
	if got := queueLen(); got != batch {
		t.Fatalf("reveal queue len = %d, want %d", got, batch)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("test setup failed: scroll() = 0 after page up")
	}
	beforeView, beforeOffset := h.view(), h.scroll()

	for ticks := 0; queueLen() > 0; ticks++ {
		if ticks > 1000 {
			t.Fatal("reveals did not complete")
		}
		clock.Add(revealTickInterval)
		h.send(revealTickMsg{})
		if got := queueLen(); got != 0 && got != batch {
			t.Fatalf("reveal queue len = %d mid-run, want the batch to finish in one tick", got)
		}
	}

	if got := h.scroll(); got != beforeOffset {
		t.Fatalf("scroll() after batch completion = %d, want %d", got, beforeOffset)
	}
	if afterView := h.view(); afterView != beforeView {
		t.Fatalf("batch completion changed visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeView, afterView)
	}
}

func TestMockShellPageKeysScrollViewport(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.activeChannelState().timeline.seedSettled(numberedMockMessages("example", 12))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 72, Height: 13})
	model = updated.(shellModel)
	bottom := ansi.Strip(model.View().Content)
	if !strings.Contains(bottom, "message-11") {
		t.Fatalf("bottom viewport missing latest message:\n%s", bottom)
	}
	if strings.Contains(bottom, "message-00") {
		t.Fatalf("bottom viewport unexpectedly contains oldest message:\n%s", bottom)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	scrolled := ansi.Strip(model.View().Content)
	if !strings.Contains(scrolled, "message-04") {
		t.Fatalf("page up viewport missing previous page message:\n%s", scrolled)
	}
	if model.activeChannelState().timeline.scrollOffset == 0 {
		t.Fatal("scrollOffset = 0 after page up, want non-zero")
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	model = updated.(shellModel)
	if !strings.Contains(ansi.Strip(model.View().Content), "message-00") {
		t.Fatalf("second page up viewport missing oldest message:\n%s", ansi.Strip(model.View().Content))
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	model = updated.(shellModel)
	if model.activeChannelState().timeline.scrollOffset == 0 {
		t.Fatal("scrollOffset after one page down = 0, want still scrolled")
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	model = updated.(shellModel)
	if model.activeChannelState().timeline.scrollOffset != 0 {
		t.Fatalf("scrollOffset after second page down = %d, want 0", model.activeChannelState().timeline.scrollOffset)
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "message-11") {
		t.Fatalf("second page down viewport missing latest message:\n%s", ansi.Strip(model.View().Content))
	}
}
