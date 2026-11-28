package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// PERF-013: a group's stripe comes from its place in arrival order, so
// dropping or hiding older groups must not flip it.

func TestGroupStripeSurvivesTrimmingAnOddNumberOfOlderGroups(t *testing.T) {
	h := newStripeHarness(t, 10)
	// anna's two messages form one group; trimming to 10 of 12 drops exactly it.
	authors := []string{"anna", "anna", "bert", "cara", "bert", "cara", "bert", "cara", "bert", "cara", "dora"}
	for index, author := range authors {
		h.send(mockIncomingMessageMsg{message: stripeMessage(index, author)})
	}
	before := chatRowContaining(t, h.chatRows(), "message 10")

	h.send(mockIncomingMessageMsg{message: stripeMessage(11, "erik")})

	if got := len(h.messages()); got != 10 {
		t.Fatalf("retained %d messages after the trim, want 10", got)
	}
	if after := chatRowContaining(t, h.chatRows(), "message 10"); after != before {
		t.Fatalf("dora's row changed when anna's group was trimmed:\nbefore %q\nafter  %q", before, after)
	}
}

func TestGroupStripeSurvivesFilterHidingAnOlderGroup(t *testing.T) {
	h := newStripeHarness(t, 0)
	h.send(mockIncomingMessageMsg{message: stripeNotice(0)})
	h.send(mockIncomingMessageMsg{message: stripeMessage(1, "anna")})
	h.send(mockIncomingMessageMsg{message: stripeNotice(2)})
	before := chatRowContaining(t, h.chatRows(), "message 2")

	h.channel("alpha").messageFilters.toggle(messageFilterNotices)

	if got := len(h.chatRows()); got != 3 {
		t.Fatalf("filtered chat has %d rows, want 3 (two notices and one separator)", got)
	}
	if after := chatRowContaining(t, h.chatRows(), "message 2"); after != before {
		t.Fatalf("the notice's row changed when anna's group was hidden:\nbefore %q\nafter  %q", before, after)
	}
}

// newStripeHarness starts a mock shell on an empty "alpha" channel with
// animation off, so every message settles at once. A limit of 0 keeps the
// default scrollback.
func newStripeHarness(t *testing.T, scrollbackLimit int) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	if scrollbackLimit > 0 {
		cfg.Features.ScrollbackLimit = scrollbackLimit
	}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(100, 60)
	h.channel("alpha").messages = nil
	return h
}

func stripeMessage(index int, author string) twitch.ChatMessage {
	message := mockIncomingMessage("alpha", fmt.Sprintf("stripe-%d", index), fmt.Sprintf("message %d", index))
	message.AuthorLogin = author
	message.DisplayName = author
	return message
}

func stripeNotice(index int) twitch.ChatMessage {
	notice := raidSystemEventMessage("alpha")
	notice.ID = fmt.Sprintf("stripe-%d", index)
	notice.Text = fmt.Sprintf("message %d", index)
	notice.DisplayName = fmt.Sprintf("raider-%d", index)
	return notice
}

func chatRowContaining(t *testing.T, rows []string, text string) string {
	t.Helper()
	for _, row := range rows {
		if strings.Contains(ansi.Strip(row), text) {
			return row
		}
	}
	t.Fatalf("no chat row contains %q", text)
	return ""
}
