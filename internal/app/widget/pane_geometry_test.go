package widget

import "testing"

func TestClampPaneWidthLeavesChatItsFloor(t *testing.T) {
	for _, test := range []struct {
		name                       string
		want, total, other, result int
	}{
		{name: "within bounds", want: 20, total: 200, result: 20},
		{name: "below minimum", want: 4, total: 200, result: 12},
		{name: "above maximum", want: 90, total: 200, result: 40},
		{name: "terminal cannot afford it", want: 30, total: 60, result: 60 - MinChatWidthAfterPanes},
		{name: "other pane takes the room", want: 30, total: 80, other: 30, result: 80 - 30 - MinChatWidthAfterPanes},
		{name: "not even the minimum fits", want: 30, total: 40, result: 12},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ClampPaneWidth(test.want, 12, 40, test.total, test.other); got != test.result {
				t.Fatalf("ClampPaneWidth(%d, 12, 40, %d, %d) = %d, want %d", test.want, test.total, test.other, got, test.result)
			}
		})
	}
}

func TestPaneWidthBoundsResolvePrefersOverride(t *testing.T) {
	bounds := PaneWidthBounds{Fallback: 18, Minimum: 12, Maximum: 40}
	if got := bounds.Resolve(200, 0); got != 18 {
		t.Fatalf("Resolve without override = %d, want the fallback 18", got)
	}
	bounds.Override = 30
	if got := bounds.Resolve(200, 0); got != 30 {
		t.Fatalf("Resolve with override = %d, want 30", got)
	}
	if got := bounds.Resolve(50, 0); got != 50-MinChatWidthAfterPanes {
		t.Fatalf("Resolve on a narrow terminal = %d, want %d", got, 50-MinChatWidthAfterPanes)
	}
}

func TestPaneContentSizeSubtractsTheFrame(t *testing.T) {
	for _, test := range []struct {
		size          int
		framed        bool
		height, width int
	}{
		{size: 10, framed: true, height: 8, width: 6},
		{size: 10, height: 10, width: 10},
		{size: 1, framed: true, height: 0, width: 1},
		{size: 0, height: 0, width: 1},
		{size: -3, framed: true, height: 0, width: 1},
	} {
		if got := PaneContentHeight(test.size, test.framed); got != test.height {
			t.Errorf("PaneContentHeight(%d, %v) = %d, want %d", test.size, test.framed, got, test.height)
		}
		if got := PaneContentWidth(test.size, test.framed); got != test.width {
			t.Errorf("PaneContentWidth(%d, %v) = %d, want %d", test.size, test.framed, got, test.width)
		}
	}
}

func TestOverlayPaneHeightLeavesChatARowAndCollapsesBelowThree(t *testing.T) {
	for _, test := range []struct {
		name                      string
		remaining, terminal, tall int
		want                      int
	}{
		{name: "short terminal", remaining: 20, terminal: 17, tall: 12, want: 5},
		{name: "tall terminal", remaining: 20, terminal: 18, tall: 12, want: 12},
		{name: "keeps a chat row", remaining: 8, terminal: 30, tall: 12, want: 7},
		{name: "too short to frame", remaining: 3, terminal: 30, tall: 12, want: 0},
		{name: "no room", remaining: 0, terminal: 30, tall: 12, want: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := OverlayPaneHeight(test.remaining, test.terminal, test.tall); got != test.want {
				t.Fatalf("OverlayPaneHeight(%d, %d, %d) = %d, want %d",
					test.remaining, test.terminal, test.tall, got, test.want)
			}
		})
	}
}
