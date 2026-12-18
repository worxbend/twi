package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

const messageRowGoldenText = "hello chat, how is everyone doing tonight? " +
	"this line is long enough to wrap at a narrow content width, again and again"

func TestMessageRowStringGolden(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.frames.lastFrameAt = time.UnixMilli(1600).UTC()
	var out strings.Builder
	for _, width := range []int{10, 20, 60} {
		writeMessageRowGolden(t, &out, model, width)
	}
	goldentest.Assert(t, filepath.Join("testdata", "message_row_string.golden"), out.String())
}

func writeMessageRowGolden(t *testing.T, out *strings.Builder, model shellModel, width int) {
	t.Helper()
	message := mockIncomingMessage("alpha", "m-1", messageRowGoldenText)
	notice := raidSystemEventMessage("alpha")
	contentWidth := max(width-widget.MessageGutterWidth(width), 1)
	rows := render.Rows(message, renderOptions(model, contentWidth))
	noticeRows := render.Rows(notice, renderOptions(model, contentWidth))
	if len(rows) < 3 || len(noticeRows) == 0 {
		t.Fatalf("width %d: chat rows %d notice rows %d, want at least 3 and 1", width, len(rows), len(noticeRows))
	}
	block := chatRowBlock{message: &message, rows: rows}
	noticeBlock := chatRowBlock{message: &notice, rows: noticeRows}
	animating := block
	animating.animating = true
	cases := []struct {
		name  string
		block chatRowBlock
		index int
		row   render.Row
	}{
		{name: "first", block: block, index: 0, row: rows[0]},
		{name: "middle", block: block, index: len(rows) / 2, row: rows[len(rows)/2]},
		{name: "last", block: block, index: len(rows) - 1, row: rows[len(rows)-1]},
		{name: "animating", block: animating, index: 0, row: rows[0]},
		{name: "notice", block: noticeBlock, index: 0, row: noticeRows[0]},
	}
	phase := gradientPhase(model, railGradientSteps)
	for _, tc := range cases {
		colors := paintBlock(model, tc.block, tc.block.groupIndex, phase)
		line := messageRowColored(tc.block, tc.row, width, colors)
		fmt.Fprintf(out, "=== width %d %s\n%q\n", width, tc.name, line)
	}
}

func TestAnimatingStyledRowFollowsText(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	message := mockIncomingMessage("alpha", "m-anim", "hello there")
	full := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hello there"}}}
	h.channel("alpha").timeline.rowCache.seed(message, renderOptions(h.m, 36), []render.Row{full})
	h.m.frames.lastFrameAt = time.UnixMilli(1600)
	partial := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hel"}}}
	block := chatRowBlock{message: &message, rows: []render.Row{partial}, animating: true}
	style := chatLineStyle{
		rowWidth: 40,
		colors:   paintBlock(h.m, block, 0, gradientPhase(h.m, railGradientSteps)),
	}
	first := styledChatLine(h.m, block, 0, partial, style)
	grown := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hello"}}}
	second := styledChatLine(h.m, block, 0, grown, style)
	if second == first || !strings.Contains(ansi.Strip(second), "hello") {
		t.Fatalf("animating row did not follow the grown text\nfirst %q\nsecond %q", first, second)
	}
}

// TestTrimmedHeadDrawsItsAuthorAgain pins the inline group rhythm across a
// trim: a continuation draws no name while its group's first message is
// retained, and draws it again once that message is trimmed and it becomes
// the first message on screen.
func TestTrimmedHeadDrawsItsAuthorAgain(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.MessageLayout = display.LayoutInline
	cfg.Chat.ScrollbackLimit = 2
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(100, 40)
	harnessSeedSettled(h, nil)
	h.send(chatArrived(namedChatMessage("alpha", "alice-1", "alice", "first")))
	h.send(chatArrived(namedChatMessage("alpha", "alice-2", "alice", "SECOND")))
	if before := ansi.Strip(chatRowContaining(t, h.chatRows(), "SECOND")); strings.Contains(before, "alice") {
		t.Fatalf("a continuation repeats its author: %q", before)
	}
	h.send(chatArrived(namedChatMessage("alpha", "bob-1", "bob", "third")))
	if after := ansi.Strip(chatRowContaining(t, h.chatRows(), "SECOND")); !strings.Contains(after, "alice: SECOND") {
		t.Fatalf("the new head did not draw its author: %q", after)
	}
}

func namedChatMessage(channel, id, author, text string) twitch.ChatMessage {
	message := mockIncomingMessage(channel, id, text)
	message.AuthorLogin = author
	message.DisplayName = author
	return message
}

// TestPaintBlockTintsAuthoredBlocks pins an authored block's card colors:
// the pane surface tinted toward the author's identity color by
// widget.CardTint (less on odd groups), and an accent bar in
// that identity color. A shell with no channel open has
// no row cache and computes the mix directly. An open channel serves it from
// its cache, which must follow a theme change rather than return the old
// palette's mix.
func TestPaintBlockTintsAuthoredBlocks(t *testing.T) {
	message := namedChatMessage("alpha", "m-1", "alice", "hello")
	block := chatRowBlock{message: &message}
	rethemed := newMockModel("alpha", config.Default())
	paintBlock(rethemed, block, 0, 0)
	paintBlock(rethemed, block, 1, 0)
	rethemed.theme = newActiveTheme(theme.Resolve("dracula", theme.Palette{}))
	if rethemed.theme.Palette == theme.DefaultPalette() {
		t.Fatal("dracula resolved to the default palette; pick another preset")
	}
	for _, tc := range []struct {
		name   string
		model  shellModel
		cached bool
	}{
		{name: "nil cache", model: emptyChannelModel(t, livechattest.NewFake(1))},
		{name: "warm cache", model: newMockModel("alpha", config.Default()), cached: true},
		{name: "warm cache after a theme change", model: rethemed, cached: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache := rowCacheOf(tc.model)
			if (cache != nil) != tc.cached {
				t.Fatalf("row cache = %p, want cached=%v", cache, tc.cached)
			}
			palette := tc.model.theme.Palette
			author := theme.IdentityColor(message.AuthorKey(), []string{palette.Background, palette.Surface}, palette.Foreground)
			phase := gradientPhase(tc.model, railGradientSteps)
			for index := range 2 {
				want := blockColors{background: widget.CardTint(palette.Surface, author, index == 1), rail: author}
				// The first pass can fill the cache; the second reads it.
				for pass := range 2 {
					if got := paintBlock(tc.model, block, index, phase); got != want {
						t.Fatalf("block %d pass %d colors = %+v, want %+v", index, pass, got, want)
					}
				}
			}
			if tc.cached && len(cache.blockMixes) != 2 {
				t.Fatalf("cache holds %d block mixes, want one per stripe parity", len(cache.blockMixes))
			}
		})
	}
}
