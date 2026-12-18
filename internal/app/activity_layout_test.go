package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

func TestActivityLogColumnAppearsAboveMinWidthAndRenders(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("example", cfg)
	model.width, model.height = 140, 20
	model.activity.Add(widget.ActivityEntry{Kind: widget.ActivityFollow, Text: "NewViewer followed"})

	layout := model.layout()
	if layout.activityWidth != activityLogWideSize {
		t.Fatalf("activityWidth = %d, want %d at width 140", layout.activityWidth, activityLogWideSize)
	}
	view := model.View().Content
	if !strings.Contains(view, "Activity") || !strings.Contains(view, "NewViewer followed") {
		t.Fatalf("view missing activity log content:\n%s", view)
	}
	assertViewFits(t, view, model.width, 0)
}

func TestActivityLogColumnHiddenBelowMinWidth(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 88, 20

	layout := model.layout()
	if layout.activityWidth != 0 {
		t.Fatalf("activityWidth = %d at width 88, want 0 (below activityLogMinWidth)", layout.activityWidth)
	}
	if strings.Contains(model.View().Content, " Activity") {
		t.Fatalf("narrow view unexpectedly shows the activity log column:\n%s", model.View().Content)
	}
}

func TestActivityLogColumnHiddenOnStreamInfoAndMiscTabs(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("example", cfg)
	model.width, model.height = 140, 20

	model.activeTab = tabStreamInfo
	if layout := model.layout(); layout.activityWidth != 0 {
		t.Fatalf("activityWidth on Stream Info tab = %d, want 0", layout.activityWidth)
	}

	model.activeTab = tabMarkers
	if layout := model.layout(); layout.activityWidth != 0 {
		t.Fatalf("activityWidth on Misc tab = %d, want 0", layout.activityWidth)
	}
}

func TestMouseInChatRegionExcludesActivityLogColumn(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("example", cfg)
	model.width, model.height = 140, 20
	layout := model.layout()
	if layout.activityWidth <= 0 {
		t.Fatal("test setup: expected a visible activity log column")
	}

	insideActivity := tea.Mouse{
		X:      layout.sidebarWidth + layout.chatWidth + 1,
		Y:      layout.tabBarHeight + layout.statusHeight + 1,
		Button: tea.MouseLeft,
	}
	if mouseInChatRegion(insideActivity, layout) {
		t.Fatal("mouseInChatRegion = true for a point inside the activity log column, want false")
	}

	insideChat := tea.Mouse{
		X:      layout.sidebarWidth + 1,
		Y:      layout.tabBarHeight + layout.statusHeight + 1,
		Button: tea.MouseLeft,
	}
	if !mouseInChatRegion(insideChat, layout) {
		t.Fatal("mouseInChatRegion = false for a point inside chat, want true")
	}
}

// TestSidePanesNeverStarveChatBelowFloor sweeps every terminal width at which
// a side pane can be drawn and checks the chat column keeps
// widget.MinChatWidthAfterPanes. Turning the activity column on explicitly
// used to draw it at its responsive default (28) on terminals as narrow as
// 48, where the visibility guard had only reserved room for activityMinSize
// (16), squeezing chat to 20 cells.
func TestSidePanesNeverStarveChatBelowFloor(t *testing.T) {
	for width := widget.MinChatWidthAfterPanes + activityMinSize; width <= 200; width++ {
		for _, visibility := range []activityVisibility{activityAuto, activityShown} {
			for _, sidebar := range []sidebarVisibility{sidebarAuto, sidebarShown} {
				cfg := config.Default()
				cfg.UI.AnimationMode = "off"
				model := newMockModel("example", cfg)
				model.width, model.height = width, 30
				model.panes.activityVisibility = visibility
				model.panes.sidebarVisibility = sidebar

				layout := model.layout()
				if layout.activityWidth == 0 && layout.sidebarWidth == 0 {
					continue
				}
				if layout.chatWidth < widget.MinChatWidthAfterPanes {
					t.Fatalf("width=%d activityVisibility=%d sidebarVisibility=%d: sidebar=%d activity=%d leaves chat=%d, want >= %d",
						width, visibility, sidebar,
						layout.sidebarWidth, layout.activityWidth, layout.chatWidth, widget.MinChatWidthAfterPanes)
				}
			}
		}
	}
}

// TestActivityColumnCollapsesRunsOnlyInTheView drives the column through
// Update. The five #pixelforge joins the screenshot scene seeds draw as one
// row and three leaves as another, while the title still counts every entry
// the log holds. Rows from #pixelforge, the channel chat shows, carry no
// tag; a cheer from #synthwave carries a cut tag.
func TestActivityColumnCollapsesRunsOnlyInTheView(t *testing.T) {
	useUTCLocal(t)
	h := newScreenshotHarness(t, "claude", "grouped", 160, 30)
	at := time.Date(2026, 8, 1, 20, 23, 0, 0, time.UTC)
	for _, login := range []string{"a1", "b2", "c3"} {
		h.send(chatClientMembershipMsg{ok: true, membership: twitch.MembershipEvent{
			Type: twitch.MembershipPart, Channel: "pixelforge", Login: login, At: at,
		}})
	}
	h.send(chatClientMessageMsg{ok: true, message: twitch.ChatMessage{
		ID: "cheer-1", Channel: "synthwave", AuthorLogin: "ada", DisplayName: "ada", Bits: 100,
		Text: "Cheer100", Timestamp: at, Type: twitch.MessageTypeChat,
	}})

	width := harnessLayout(h).activityWidth
	var rows []string
	for line := range strings.SplitSeq(h.view(), "\n") {
		if tail := termtext.TakeTail(line, width); strings.HasPrefix(tail, "│") || strings.HasPrefix(tail, "╭") {
			rows = append(rows, strings.TrimRight(strings.Trim(tail, "│"), " "))
		}
	}
	want := []string{
		"╭─ ↯ Activity · 12 ──────────────╮",
		" 20:14 → +5 joined",
		" 20:19 ♥ chatfan22 followed",
		" 20:20 ★ raid from synthwave",
		" 20:21 ◈ nova_dev cheered 500 b…",
		" 20:23 ← −3 left",
		" 20:23 ◈ #synthw… ada cheered 1…",
	}
	if len(rows) < len(want) || !slices.Equal(rows[:len(want)], want) {
		t.Fatalf("activity column =\n%s\nwant it to start\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
}
