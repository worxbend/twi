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
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

const messageRowGoldenText = "hello chat, how is everyone doing tonight? " +
	"this line is long enough to wrap at a narrow content width, again and again"

func TestMessageRowStringGolden(t *testing.T) {
	useUTCLocal(t)

	model := newMockModel("alpha", config.Default())
	model.frames.lastFrameAt = time.UnixMilli(1600).UTC()
	var out strings.Builder
	for _, width := range []int{10, 20, 60} {
		writeMessageRowGolden(t, &out, model, width)
	}
	assertViewGolden(t, filepath.Join("testdata", "message_row_string.golden"), out.String())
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
	block := chatRowBlock{message: &message, rows: rows, groupEnd: true}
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
		colors.muted = model.theme.Muted
		line := messageRowColored(tc.block, tc.index, tc.row, width, colors)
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
		muted:    h.m.theme.Muted,
	}
	first := styledChatLine(h.m, block, 0, partial, style)
	grown := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hello"}}}
	second := styledChatLine(h.m, block, 0, grown, style)
	if second == first || !strings.Contains(ansi.Strip(second), "hello") {
		t.Fatalf("animating row did not follow the grown text\nfirst %q\nsecond %q", first, second)
	}
}

func TestStyledRowCornerFollowsNewHead(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.ScrollbackLimit = 2
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(100, 40)
	h.channel("alpha").timeline.seedSettled(nil)
	h.send(chatArrived(namedChatMessage("alpha", "alice", "alice", "short")))
	h.send(chatArrived(namedChatMessage("alpha", "bob", "bob", "BOBSTART "+strings.Repeat("word ", 30))))
	before := chatRowContaining(t, h.chatRows(), "BOBSTART")
	if strings.Contains(before, "╭") {
		t.Fatalf("bob's first content row already opened the corner before trim: %q", ansi.Strip(before))
	}
	h.send(chatArrived(namedChatMessage("alpha", "cara", "cara", "tail")))
	after := chatRowContaining(t, h.chatRows(), "BOBSTART")
	if !strings.Contains(after, "╭") {
		t.Fatalf("bob's row kept the old rail after becoming the head\nbefore %q\nafter  %q",
			ansi.Strip(before), ansi.Strip(after))
	}
}

func namedChatMessage(channel, id, author, text string) twitch.ChatMessage {
	message := mockIncomingMessage(channel, id, text)
	message.AuthorLogin = author
	message.DisplayName = author
	return message
}

// TestPaintBlockTintsAuthoredBlocks pins an authored block's colors to the
// tint formula: its stripe mixed toward the author's identity color by
// messageGroupTint, and the border mixed toward it by messageRailTint. A
// shell with no channel open has no row cache and computes the mix
// directly. An open channel serves it from its cache, which must follow a
// theme change rather than return the old palette's mix.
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
			for index, base := range []string{palette.Background, palette.Surface} {
				want := blockColors{
					background:  theme.Mix(base, author, messageGroupTint),
					rail:        theme.Mix(palette.Border, author, messageRailTint),
					authorColor: author,
				}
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
