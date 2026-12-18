package chrome

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

func textSeg(text string, priority int, zone Zone) Segment {
	return Segment{Runs: []widget.Run{{Text: text}}, Priority: priority, Zone: zone}
}

func placedTexts(placed []Placed) []string {
	texts := make([]string, 0, len(placed))
	for _, p := range placed {
		texts = append(texts, p.Drawn())
	}
	return texts
}

// TestFitStripDropsLowestPriorityWholeSegmentsFirst: segments go whole,
// lowest priority first, and a lower one never stays once a higher one went.
func TestFitStripDropsLowestPriorityWholeSegmentsFirst(t *testing.T) {
	segments := []Segment{
		textSeg("connected", 100, ZoneLeft),
		textSeg("7 unread", 70, ZoneLeft),
		textSeg("mem 0MB", 14, ZoneRight),
		textSeg("focus chat", 18, ZoneRight),
	}
	cases := []struct {
		width int
		want  string
	}{
		// 2 pads + 9 + 3 + 8 + 2 gap + 7 + 3 + 10 = 44
		{44, "connected|7 unread|mem 0MB|focus chat"},
		{43, "connected|7 unread|focus chat"},
		{34, "connected|7 unread|focus chat"},
		// mem 0MB would fit beside the rest here, but it ranks below focus,
		// which did not: the kept set is always the highest priorities.
		{33, "connected|7 unread"},
		{22, "connected|7 unread"},
		{21, "connected"},
		{11, "connected"},
		{10, "connect…"},
		{4, "c…"},
		{3, ""},
	}
	for _, c := range cases {
		got := strings.Join(placedTexts(FitStrip(segments, c.width)), "|")
		if got != c.want {
			t.Errorf("width %d: placed %q, want %q", c.width, got, c.want)
		}
	}
}

func TestFitStripCutsAnElasticSegmentBeforeDroppingIt(t *testing.T) {
	segments := []Segment{
		textSeg("connected", 100, ZoneLeft),
		{Runs: []widget.Run{{Text: "mock source ready: no network"}}, Priority: 20, Elastic: true},
	}
	// 2 pads + 9 + 3 + 29 = 43
	if got := placedTexts(FitStrip(segments, 43)); got[1] != "mock source ready: no network" {
		t.Fatalf("width 43 = %q, want the notice whole", got)
	}
	if got := placedTexts(FitStrip(segments, 30)); got[1] != "mock source rea…" {
		t.Fatalf("width 30 = %q, want the notice cut with the ellipsis", got)
	}
	if got := placedTexts(FitStrip(segments, 27)); got[1] != "mock source… " {
		t.Fatalf("width 27 = %q, want the cut to end on a word and keep its width", got)
	}
	if got := placedTexts(FitStrip(segments, 25)); len(got) != 1 {
		t.Fatalf("width 25 = %q, want the notice dropped below its 12-cell floor", got)
	}
}

func TestRenderStripDrawsExactWidthAtEveryWidth(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	snapshot := StatusSnapshot{
		History: History{Recording: true, Err: errors.New("disk full")},
		Stream:  Stream{Known: true, Live: true, Viewers: 1284},
		Channel: StatusChannel{Open: true, Status: livechat.ConnectionConnected, Count: 3, Unread: 4},
		Alerts:  StatusAlerts{Dropped: 2, PendingClear: true},
		Focus:   "chat",
	}
	segments := StatusSegments(snapshot, tokens)
	for width := -1; width <= 220; width++ {
		line := RenderStrip(FitStrip(segments, width), width, StripStyle{Background: tokens.Surface, Separator: tokens.Faint})
		if got := ansi.StringWidth(line); got != max(width, 0) {
			t.Fatalf("width %d: strip is %d cells: %q", width, got, ansi.Strip(line))
		}
	}
}

func TestStatusSegmentsRedactHistoryErrors(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	snapshot := StatusSnapshot{History: History{Recording: true, Err: errors.New("write \x1boauth:secret-token")}}
	for _, segment := range StatusSegments(snapshot, tokens) {
		if text := segment.Text(); strings.Contains(text, "secret-token") || strings.Contains(text, "\x1b") {
			t.Fatalf("history segment leaked a secret or control: %q", text)
		}
	}
}

func TestStatusSegmentsFormatCountsAndLabels(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	snapshot := StatusSnapshot{
		Stream:  Stream{Known: true, Live: true, Viewers: 1284},
		Account: Account{Followers: 12000, FollowersKnown: true},
		Vitals:  Vitals{MemoryMB: 88, ChatKBps: 1.25},
		Channel: StatusChannel{Open: true, Status: livechat.ConnectionReconnecting, Count: 2},
		Focus:   "composer",
	}
	line := ansi.Strip(RenderStatusBar(snapshot, 240, tokens))
	for _, want := range []string{"● LIVE", "1,284 viewers", "12,000 followers", "● reconnecting", "mem 88MB", "chat 1.2KB/s", "channels 2", "focus composer"} {
		if !strings.Contains(line, want) {
			t.Errorf("status bar %q is missing %q", line, want)
		}
	}
	if strings.Contains(line, "=") {
		t.Errorf("status bar %q still draws key=value telemetry", line)
	}
}
