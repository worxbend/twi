package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// TestMessageAtVisibleChatRowMatchesFullWalk pins the click hit-test, which
// indexes the viewport window the renderer draws, to the full-backlog walk
// it replaced. Every content row resolves to the same message, or to
// nothing, across backlog lengths, scroll offsets (past the top included),
// both layouts, an active filter, and reveals still in flight.
func TestMessageAtVisibleChatRowMatchesFullWalk(t *testing.T) {
	variants := []struct {
		name    string
		layout  display.LayoutMode
		filter  bool
		reveals bool
	}{
		{name: "inline", layout: display.LayoutInline},
		{name: "grouped", layout: display.LayoutGrouped},
		{name: "inline/filtered", layout: display.LayoutInline, filter: true},
		{name: "grouped/filtered", layout: display.LayoutGrouped, filter: true},
		{name: "grouped/revealing", layout: display.LayoutGrouped, reveals: true},
	}
	for _, variant := range variants {
		t.Run(variant.name, func(t *testing.T) {
			hits, misses := 0, 0
			for _, count := range []int{0, 1, 7, 300} {
				for _, scroll := range []int{0, 3, 50, 100000} {
					for _, drawn := range []bool{false, true} {
						h := hitTestHarness(t, variant.layout, count, variant.reveals)
						if variant.filter {
							h.filters().Toggle(timeline.MessageFilterNotices)
						}
						harnessSetScroll(h, scroll)
						if drawn {
							_ = harnessDraw(h)
						}
						name := fmt.Sprintf("count=%d scroll=%d drawn=%v", count, scroll, drawn)
						rowHits, rowMisses := assertHitTestMatchesFullWalk(t, h, name)
						hits, misses = hits+rowHits, misses+rowMisses
					}
				}
			}
			if hits == 0 || misses == 0 {
				t.Fatalf("hits=%d misses=%d, want rows of both kinds so the comparison is not vacuous", hits, misses)
			}
		})
	}
}

func TestMessageAtVisibleChatRowWithNoChannelOpen(t *testing.T) {
	h := newHarness(t, emptyChannelModel(t, livechattest.NewFake(1)))
	_ = harnessDraw(h)
	if hits, _ := assertHitTestMatchesFullWalk(t, h, "no channel"); hits != 0 {
		t.Fatalf("%d rows hit a message with no channel open, want 0", hits)
	}
}

// assertHitTestMatchesFullWalk compares every content row of the current
// window and counts the rows that resolved to a message and the ones that
// did not.
func assertHitTestMatchesFullWalk(t *testing.T, h *shellHarness, name string) (hits, misses int) {
	t.Helper()
	layout := harnessLayout(h)
	for row := range layout.chat.contentHeight {
		want, wantOK := fullWalkMessageAtRow(h.m, layout, h.scroll(), row)
		got, gotOK := messageAtVisibleChatRow(h.m, layout, row)
		if gotOK != wantOK || got.ID != want.ID {
			t.Fatalf("%s row %d: viewport hit (%q, %v), full walk (%q, %v)", name, row, got.ID, gotOK, want.ID, wantOK)
		}
		if gotOK {
			hits++
		} else {
			misses++
		}
	}
	return hits, misses
}

// fullWalkMessageAtRow is messageAtVisibleChatRow as it was before clicks
// went through the viewport: build a block for every visible message, count
// the rows, and window that total, where a gap row atop the window gives its
// place to the row above it. It is the reference the viewport hit-test is
// checked against.
func fullWalkMessageAtRow(m shellModel, layout shellLayout, scrollOffset, contentRow int) (twitch.ChatMessage, bool) {
	if chatContentTooNarrow(layout) {
		return twitch.ChatMessage{}, false
	}
	blocks := visibleChatRowBlocks(m, layout)
	total := chatRowBlockCount(blocks)
	target := chatWindowStart(total, layout.chat.contentHeight, scrollOffset) + contentRow
	if target < 0 || target >= total {
		return twitch.ChatMessage{}, false
	}
	if _, gap := fullWalkRowAt(blocks, target); gap && contentRow == 0 && target > 0 {
		target--
	}
	if block, gap := fullWalkRowAt(blocks, target); block != nil && !gap {
		return selectableMessage(blockMessage(*block))
	}
	return twitch.ChatMessage{}, false
}

// fullWalkRowAt is the block that draws row of the whole backlog, and
// whether row is the gap row above it.
func fullWalkRowAt(blocks []chatRowBlock, row int) (block *chatRowBlock, gap bool) {
	cursor := 0
	for index := range blocks {
		if blocks[index].separatorBefore {
			if row == cursor {
				return &blocks[index], true
			}
			cursor++
		}
		next := cursor + chatRowBlockRowCount(blocks[index])
		if row >= cursor && row < next {
			return &blocks[index], false
		}
		cursor = next
	}
	return nil, false
}

// hitTestHarness opens a channel holding count settled messages. With
// reveals, animation is on and three more messages are still revealing.
func hitTestHarness(t *testing.T, layout display.LayoutMode, count int, reveals bool) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	if reveals {
		cfg.UI.AnimationMode = "fast"
	}
	cfg.UI.MessageLayout = layout
	h := newMockHarness(t, "example", cfg, &appFakeClock{now: time.Date(2026, 7, 2, 21, 0, 0, 0, time.UTC)})
	h.resize(100, 30)
	harnessDropReveals(h)
	harnessSeedSettled(h, hitTestMessages(count))
	if reveals {
		for i := range 3 {
			h.send(chatArrived(namedChatMessage("example", fmt.Sprintf("live-%d", i), "chatter0", "still arriving")))
		}
		if h.revealLen() == 0 {
			t.Fatal("no reveal in flight, want the revealing variant to cover animating blocks")
		}
	}
	return h
}

// hitTestMessages mixes runs of one author (grouped continuations), author
// changes (separator rows), wrapped text, notices the Notices filter keeps,
// and messages with no ID, which are drawn but not selectable.
func hitTestMessages(count int) []twitch.ChatMessage {
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	messages := make([]twitch.ChatMessage, count)
	for i := range messages {
		author := fmt.Sprintf("chatter%d", (i/3)%4)
		message := twitch.ChatMessage{
			ID:          fmt.Sprintf("hit-%d", i),
			Channel:     "example",
			AuthorLogin: author,
			DisplayName: author,
			Text:        strings.Repeat("a chat line long enough to wrap ", 1+i%4),
			Timestamp:   base.Add(time.Duration(i) * time.Second),
			Type:        twitch.MessageTypeChat,
		}
		if i%5 == 3 {
			message.Type, message.AuthorLogin, message.DisplayName = twitch.MessageTypeNotice, "", ""
			message.Text = fmt.Sprintf("notice %d", i)
		}
		if i%7 == 6 {
			message.ID = ""
		}
		messages[i] = message
	}
	return messages
}
