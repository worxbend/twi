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

func TestComposerInputHighlightsWideGraphemeAtExactCell(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	const family = "\U0001F468\u200D\U0001F469\u200D\U0001F467"
	in := ComposerInput{
		Before:        "a日",
		After:         family + "b",
		Focused:       true,
		CursorVisible: true,
		Foreground:    tokens.Text,
		Muted:         tokens.MutedText,
		Surface:       tokens.Surface,
	}
	runs := ComposerInputRuns(in, 20)
	if len(runs) != 3 {
		t.Fatalf("runs = %+v, want 3 runs (before, cursor, after)", runs)
	}
	if runs[0].Text != "a日" || termtext.Width(runs[0].Text) != 3 {
		t.Fatalf("before run = %+v, want a日 (3 cells)", runs[0])
	}
	if runs[1].Text != family || runs[1].Background != tokens.Text || runs[1].Foreground != tokens.Surface {
		t.Fatalf("cursor run = %+v, want inverted %q", runs[1], family)
	}
	if termtext.Width(runs[1].Text) != 2 {
		t.Fatalf("cursor cell width = %d, want 2", termtext.Width(runs[1].Text))
	}
	if runs[2].Text != "b" {
		t.Fatalf("after run = %+v, want b", runs[2])
	}
	// Blinking off keeps exact cell width.
	in.CursorVisible = false
	offRuns := ComposerInputRuns(in, 20)
	if runsWidth(offRuns) != runsWidth(runs) {
		t.Fatalf("blink off width = %d, want %d", runsWidth(offRuns), runsWidth(runs))
	}
}

func TestComposerInputExactWidthSweepAcrossCursorPositions(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	draft := "hi 日本語 \U0001F468\u200D\U0001F469\u200D\U0001F467 1\uFE0F\u20E3 chat"
	ed := widget.LineEditor{Text: draft}
	for {
		in := ComposerInput{
			Before: ed.BeforeCursor(), After: ed.AfterCursor(),
			Focused: true, CursorVisible: true,
			Foreground: tokens.Text, Muted: tokens.MutedText, Surface: tokens.Surface,
		}
		for width := 0; width <= 36; width++ {
			card := ComposerCard{
				Rows:  [][]widget.Run{ComposerInputRuns(in, CardContentWidth(width))},
				Width: width, Top: true, Focused: true,
				Frame: tokens.Border, Canvas: tokens.Canvas, Surface: tokens.Surface,
			}
			for i, line := range strings.Split(RenderComposerCard(card), "\n") {
				if got := ansi.StringWidth(line); got != width {
					t.Fatalf("cursor %d width %d card row %d is %d cells: %q", ed.Cursor(), width, i, got, ansi.Strip(line))
				}
			}
			if plain := PlainComposerInput(in, width); ansi.StringWidth(plain) > width {
				t.Fatalf("cursor %d width %d plain input is %d cells: %q", ed.Cursor(), width, ansi.StringWidth(plain), ansi.Strip(plain))
			}
		}
		if ed.Cursor() == 0 {
			break
		}
		ed.MoveLeft()
	}
}
