package chrome

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func testCard(width int, top bool) ComposerCard {
	tokens := theme.For(theme.DefaultPalette())
	return ComposerCard{
		Rows: [][]widget.Run{
			{{Text: "Replying to someone with a fairly long excerpt", Foreground: tokens.Text}},
			{{Text: "draft", Foreground: tokens.Text}, {Text: "█", Foreground: tokens.Text}},
		},
		Footer: []widget.Run{{Text: "#pixelforge", Bold: true}, {Text: " · "}, {Text: "ready"}},
		Width:  width, Top: top,
		Frame: tokens.Border, Canvas: tokens.Canvas, Surface: tokens.Surface,
	}
}

// TestComposerCardDrawsExactWidthAtEveryWidth sweeps the card from too narrow
// to frame up to wide: every line is exactly the card's width, the frame is
// whole wherever it is drawn, and a row or footer that does not fit ends
// with the ellipsis instead of stopping mid-word.
func TestComposerCardDrawsExactWidthAtEveryWidth(t *testing.T) {
	for _, top := range []bool{true, false} {
		for width := 0; width <= 80; width++ {
			card := testCard(width, top)
			lines := strings.Split(RenderComposerCard(card), "\n")
			want := len(card.Rows) + 1
			if top {
				want++
			}
			if len(lines) != want {
				t.Fatalf("width %d top %v drew %d lines, want %d", width, top, len(lines), want)
			}
			for index, line := range lines {
				if got := ansi.StringWidth(line); got != width {
					t.Fatalf("width %d top %v line %d is %d cells: %q", width, top, index, got, ansi.Strip(line))
				}
			}
			if width <= cardInset {
				continue
			}
			last := ansi.Strip(lines[len(lines)-1])
			if !strings.HasPrefix(last, "╰") || !strings.HasSuffix(last, "╯") {
				t.Fatalf("width %d bottom border = %q", width, last)
			}
			if footer := "#pixelforge · ready"; !strings.Contains(last, footer) && CardFooterRoom(width) >= termtext.Width(footer) {
				t.Fatalf("width %d bottom border lost a footer that fits: %q", width, last)
			}
			if first := ansi.Strip(lines[len(lines)-len(card.Rows)-1]); top && !strings.Contains(first, "Replying") && !strings.Contains(first, "…") {
				t.Fatalf("width %d cut a row without an ellipsis: %q", width, first)
			}
		}
	}
}

func TestComposerCardEdgeShowsFocusByGlyph(t *testing.T) {
	card := testCard(40, true)
	idle := ansi.Strip(RenderComposerCard(card))
	card.Focused = true
	focused := ansi.Strip(RenderComposerCard(card))
	if !strings.HasPrefix(strings.Split(idle, "\n")[1], "│ ") || !strings.HasPrefix(strings.Split(focused, "\n")[1], "┃ ") {
		t.Fatalf("focus edge did not change:\nidle:\n%s\nfocused:\n%s", idle, focused)
	}
}

// TestReplyChipCutsTheExcerptAndKeepsEsc narrows the reply chip: the
// excerpt is cut with the ellipsis while the esc keycap stays, and only a
// room too small for a readable chip gives the keycap up.
func TestReplyChipCutsTheExcerptAndKeepsEsc(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	full := " ↩ Replying to @viewer · question for chat    esc "
	for room := 1; room <= 70; room++ {
		runs := ReplyChip("viewer", "question for chat", room, tokens)
		text := runsText(runs)
		switch {
		case room >= termtext.Width(full):
			if text != full {
				t.Fatalf("room %d chip = %q, want %q", room, text, full)
			}
		case room-termtext.Width("   esc ") >= replyChipMinCells:
			_, tail, cut := strings.Cut(text, "…")
			if !cut || strings.TrimLeft(tail, " ") != "esc " || termtext.Width(text) != room {
				t.Fatalf("room %d chip = %q, want a %d-cell cut that keeps esc", room, text, room)
			}
		default:
			if strings.Contains(text, "esc") || termtext.Width(text) > max(room, 2) {
				t.Fatalf("room %d chip = %q, want the chip alone in the room", room, text)
			}
		}
	}
	if got := runsText(ReplyChip("viewer", "", 80, tokens)); got != " ↩ Replying to @viewer    esc " {
		t.Fatalf("chip without an excerpt = %q", got)
	}
}
