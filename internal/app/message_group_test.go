package app

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestChatRowsGroupConsecutiveAuthorsAndSeparateChanges(t *testing.T) {
	h := groupedChatTestHarness(t)
	layout := harnessLayout(h)
	blocks := visibleChatRowBlocks(h.m, layout)

	wantGroups := []int{0, 0, 1, 1, 2}
	wantSeparators := []bool{false, false, true, false, true}
	if len(blocks) != len(wantGroups) {
		t.Fatalf("visible block count = %d, want %d", len(blocks), len(wantGroups))
	}
	for index, block := range blocks {
		if block.groupIndex != wantGroups[index] || block.separatorBefore != wantSeparators[index] {
			t.Errorf(
				"block %d group/separator = (%d, %v), want (%d, %v)",
				index,
				block.groupIndex,
				block.separatorBefore,
				wantGroups[index],
				wantSeparators[index],
			)
		}
		if got := chatRowBlockRowCount(block); got != 1 {
			t.Fatalf("test message block %d row count = %d, want 1", index, got)
		}
	}

	rows := chatRows(h.m, layout)
	if got, want := len(rows), 7; got != want {
		t.Fatalf("rendered row count = %d, want %d (5 messages + 2 author gaps)", got, want)
	}
	// Each author's group opens with its name, continuations draw none, and
	// a blank gap row separates one author's card from the next.
	for index, want := range []string{"Alice", "", "gap", "Bob", "", "gap", "Alice"} {
		row := ansi.Strip(rows[index])
		switch {
		case want == "gap":
			if strings.TrimSpace(row) != "" {
				t.Fatalf("row %d = %q, want the blank gap between author groups", index, row)
			}
		case !strings.HasPrefix(row, "▎ "):
			t.Fatalf("row %d = %q, want the group's accent bar", index, row)
		case want == "" && (strings.Contains(row, "Alice") || strings.Contains(row, "Bob")):
			t.Fatalf("continuation row %d repeats its author: %q", index, row)
		case want != "" && !strings.Contains(row, want+":"):
			t.Fatalf("row %d = %q, want it to open %s's group", index, row, want)
		}
	}
}

func TestAuthorSeparatorRowsAreNotMouseSelectable(t *testing.T) {
	h := groupedChatTestHarness(t)
	layout := harnessLayout(h)

	for _, test := range []struct {
		row    int
		wantID string
		wantOK bool
	}{
		{row: 1, wantID: "alice-2", wantOK: true},
		{row: 2, wantOK: false},
		{row: 3, wantID: "bob-1", wantOK: true},
		{row: 5, wantOK: false},
		{row: 6, wantID: "alice-3", wantOK: true},
	} {
		message, ok := messageAtVisibleChatRow(h.m, layout, test.row)
		if ok != test.wantOK || message.ID != test.wantID {
			t.Errorf("message at visible row %d = (%q, %v), want (%q, %v)", test.row, message.ID, ok, test.wantID, test.wantOK)
		}
	}
}

func TestAuthorGroupingPrefersStableUserIDOverSharedDisplayName(t *testing.T) {
	blocks := []chatRowBlock{
		{message: &twitch.ChatMessage{AuthorID: "user-1", DisplayName: "Viewer", Type: twitch.MessageTypeChat}},
		{message: &twitch.ChatMessage{AuthorID: "user-2", DisplayName: "Viewer", Type: twitch.MessageTypeChat}},
	}
	assignChatAuthorGroups(blocks)
	if !blocks[1].separatorBefore || blocks[1].continuesGroup {
		t.Fatalf("different author IDs with the same display name were grouped together: %#v", blocks)
	}
}

func TestAuthorlessEventsRemainSeparateGroups(t *testing.T) {
	blocks := []chatRowBlock{
		{message: &twitch.ChatMessage{ID: "notice-1", Type: twitch.MessageTypeNotice, SystemEventID: "raid"}},
		{message: &twitch.ChatMessage{ID: "notice-2", Type: twitch.MessageTypeNotice, SystemEventID: "raid"}},
		{message: &twitch.ChatMessage{Type: twitch.MessageTypeSystem, SystemEventID: "status"}},
		{message: &twitch.ChatMessage{Type: twitch.MessageTypeSystem, SystemEventID: "status"}},
	}
	assignChatAuthorGroups(blocks)
	var groups chatGroupCounter
	for index, block := range blocks {
		if got := groups.next(blockMessage(block)); got != index {
			t.Errorf("authorless block %d group = %d, want its own group %d", index, got, index)
		}
		if block.continuesGroup {
			t.Errorf("authorless block %d continues the previous group", index)
		}
		if index > 0 && !block.separatorBefore {
			t.Errorf("authorless block %d has no separator", index)
		}
	}
}

func TestAuthorSeparatorsParticipateInScrollAccounting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 12)
	harnessSeedSettled(h, make([]twitch.ChatMessage, 10))
	messages := h.messages()
	for index := range messages {
		author := fmt.Sprintf("viewer-%d", index%2)
		messages[index] = twitch.ChatMessage{
			ID:          fmt.Sprintf("message-%d", index),
			Channel:     "alpha",
			AuthorLogin: author,
			DisplayName: author,
			Type:        twitch.MessageTypeChat,
			Text:        "short",
		}
	}
	harnessDropReveals(h)

	layout := harnessLayout(h)
	rows := chatRows(h.m, layout)
	want := len(rows) - layout.chat.contentHeight
	if want <= 0 {
		t.Fatalf("test setup produced max scroll %d from %d rows and %d visible rows", want, len(rows), layout.chat.contentHeight)
	}
	if got := maxScrollOffset(h.m); got != want {
		t.Fatalf("max scroll offset = %d, want %d including author separators", got, want)
	}
	scrollBy(&h.m, want+10)
	if got := h.scroll(); got != want {
		t.Fatalf("clamped scroll offset = %d, want %d", got, want)
	}
}

func TestDifferentAuthorAppendPreservesScrolledViewport(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	harnessSeedSettled(h, numberedMockMessages("example", 30))

	h.resize(72, 12)
	h.press(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("test setup failed: expected a scrolled viewport")
	}
	// Compare the visible chat rows rather than the whole view: the chat pane
	// title carries a live active-chatter count, which correctly changes when
	// a new author speaks even though the scrolled page must not move.
	beforeVisible := visibleChatPage(h)
	beforeRows := len(h.chatRows())
	beforeOffset := h.scroll()

	message := mockIncomingMessage("example", "different-author", "off-screen different author")
	message.AuthorLogin = "another-viewer"
	message.DisplayName = "another-viewer"
	cmd := h.send(chatArrived(message))
	if cmd != nil {
		t.Fatalf("scrolled append returned command %#v, want no reveal tick", cmd)
	}
	afterRows := len(h.chatRows())
	wantOffset := beforeOffset + afterRows - beforeRows
	if got := h.scroll(); got != wantOffset {
		t.Fatalf("scroll offset after different-author append = %d, want %d including separator delta", got, wantOffset)
	}
	if afterVisible := visibleChatPage(h); afterVisible != beforeVisible {
		t.Fatalf("different-author append changed the visible scrolled page:\nbefore:\n%s\nafter:\n%s", beforeVisible, afterVisible)
	}
}

func TestMessageGroupGapIsABlankRowOfExactWidth(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	for width := 1; width <= 60; width++ {
		gap := rowCacheOf(model).gapLine(width, model.theme.Surface)
		if got := lipgloss.Width(gap); got != width {
			t.Fatalf("gap width at %d cells = %d: %q", width, got, ansi.Strip(gap))
		}
		if strings.TrimSpace(ansi.Strip(gap)) != "" {
			t.Fatalf("gap at %d cells draws a mark: %q", width, ansi.Strip(gap))
		}
	}
}

func groupedChatTestHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 22)
	harnessSeedSettled(h, []twitch.ChatMessage{
		{ID: "alice-1", Channel: "alpha", AuthorLogin: "Alice", DisplayName: "Alice", Type: twitch.MessageTypeChat, Text: "first"},
		{ID: "alice-2", Channel: "alpha", AuthorLogin: "alice", DisplayName: "Alice", Type: twitch.MessageTypeChat, Text: "second"},
		{ID: "bob-1", Channel: "alpha", AuthorLogin: "bob", DisplayName: "Bob", Type: twitch.MessageTypeChat, Text: "third"},
		{ID: "bob-2", Channel: "alpha", AuthorLogin: "BOB", DisplayName: "Bob", Type: twitch.MessageTypeChat, Text: "fourth"},
		{ID: "alice-3", Channel: "alpha", AuthorLogin: "alice", DisplayName: "Alice", Type: twitch.MessageTypeChat, Text: "fifth"},
	})
	harnessDropReveals(h)
	return h
}
