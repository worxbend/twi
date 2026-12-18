package chrome

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// previewChannel is the sample channel the theme preview card shows.
const previewChannel = "pixelforge"

// previewMessage is one sample chat message on the preview card.
type previewMessage struct {
	login, name, clock, mention, text string
}

// previewChat is the preview card's conversation: two authors, so their
// identity colors and card tints show side by side, and a mention.
var previewChat = [...]previewMessage{
	{login: "nova_dev", name: "nova_dev", clock: "20:15", text: "finally a chat client that lives in my terminal"},
	{login: "syntaxerror", name: "SyntaxError", clock: "20:17", mention: "@nova_dev", text: " agreed, the swatches sold me"},
}

// previewSwatchNames are the nine palette colors in Palette field order,
// named as the theme_custom_* settings name them.
var previewSwatchNames = [...]string{"background", "foreground", "accent", "muted", "border", "surface", "warning", "error", "success"}

// The swatch grid lays out entries of " ██ name #rrggbb" in as many columns
// as fit, two cells apart; a grid too narrow for one named column drops the
// names.
const (
	swatchChipCells = 4
	swatchHexCells  = 7
	swatchColumnGap = 2
)

// themePreview is one palette drawn as a small sample of the shell.
type themePreview struct {
	name    string
	palette theme.Palette
	tokens  theme.Tokens
}

// previewLines is the preview card of the highlighted theme, exactly width
// cells by height rows on background. Its colors come from the highlighted
// palette, which is the live one except while the live theme is not in the
// list.
func (p ThemePicker) previewLines(width, height int, background string) []string {
	preview := themePreview{palette: p.Palette, tokens: p.Tokens}
	if len(p.Names) > 0 {
		preview.name = p.Names[widget.DrawnSelection(p.Selected, len(p.Names))]
		preview.palette = theme.Resolve(preview.name, p.Custom)
	}
	if preview.palette != p.Palette {
		preview.tokens = theme.For(preview.palette)
	}
	return preview.lines(width, height, background)
}

// lines frames the card in a rounded border titled with the theme's name
// and tone, its sections inside on the palette's surface. A card too small
// to frame is blank.
func (v themePreview) lines(width, height int, background string) []string {
	lines := make([]string, 0, height)
	if width < 8 || height < 3 {
		for range height {
			lines = append(lines, widget.BackgroundSpaces(width, background))
		}
		return lines
	}
	frame, title := v.tokens.Border, "Preview"
	for _, part := range [...]string{v.name, themeTone(v.palette)} {
		if part != "" {
			title += " · " + part
		}
	}
	lines = append(lines, PaneTitleLine(PaneTitle{
		Title: title, Width: width, Rail: frame, Frame: frame, Canvas: background, Accent: v.tokens.AccentText,
	}))
	edge := widget.StyledText(frameVertical, frame, background, false)
	pad := widget.BackgroundSpaces(1, v.tokens.Surface)
	for _, row := range v.body(width-4, height-2) {
		lines = append(lines, edge+pad+row+pad+edge)
	}
	bottom := frameBottomLeft + strings.Repeat(frameHorizontal, width-2) + frameBottomRight
	return append(lines, widget.StyledText(bottom, frame, background, false))
}

// body is the card's inside, rows rows of inner cells: the tab and status
// strips, the chat, an activity row, the composer and the swatches, in that
// order. Short of rows, the card keeps the chat first, then the swatches,
// the composer, the strips and the activity row; a blank row separates
// sections while rows are left over.
func (v themePreview) body(inner, rows int) []string {
	sections := [...][]string{v.strips(inner), v.chat(inner), v.activity(inner), v.composer(inner), v.swatches(inner)}
	keep := [len(sections)]bool{}
	used := 0
	for _, index := range [...]int{1, 4, 3, 0, 2} {
		if used+len(sections[index]) <= rows {
			keep[index] = true
			used += len(sections[index])
		}
	}
	blank := widget.BackgroundSpaces(inner, v.tokens.Surface)
	out := make([]string, 0, rows)
	for index, section := range sections {
		if !keep[index] {
			continue
		}
		if len(out) > 0 && used < rows {
			out = append(out, blank)
			used++
		}
		out = append(out, section...)
	}
	for len(out) < rows {
		out = append(out, blank)
	}
	return out
}

// strips are the tab strip and the status bar.
func (v themePreview) strips(inner int) []string {
	bar := TabBar{Labels: []string{"Chat", "Stream Info", "Misc"}, Channel: "#" + previewChannel}
	pillFG := theme.ContrastCorrectedForeground(v.palette.Background, v.palette.Accent, v.tokens.OnAccent)
	status := StatusSnapshot{
		Stream:  Stream{Known: true, Live: true, Uptime: 97 * time.Minute, Viewers: 1284},
		Channel: StatusChannel{Open: true, Status: livechat.ConnectionConnected},
		Vitals:  Vitals{MemoryMB: 38, FPS: 60, ChatKBps: 1.4},
		Pulse:   true,
	}
	return []string{
		RenderTabBar(bar, LayoutTabBar(bar, inner), v.tokens, pillFG),
		RenderStatusBar(status, inner, v.tokens),
	}
}

// chat is two message cards, each a name row over a text row in its
// author's identity color and tint, a blank row between them.
func (v themePreview) chat(inner int) []string {
	room := inner - widget.MessageGutterWidth(inner)
	rows := make([]string, 0, 3*len(previewChat))
	for index, message := range previewChat {
		if index > 0 {
			rows = append(rows, widget.BackgroundSpaces(inner, v.tokens.Surface))
		}
		author := theme.IdentityColor(message.login, []string{v.palette.Background, v.palette.Surface}, v.palette.Foreground)
		colors := widget.CardColors{Bar: author, Background: widget.CardTint(v.palette.Surface, author, index%2 == 1)}
		rows = append(rows,
			widget.MessageCardRuns(inner, colors,
				widget.Run{Text: widget.Cut(message.name, room), Foreground: author, Bold: true},
				widget.Run{Text: "  " + message.clock, Foreground: v.tokens.MutedText}),
			widget.MessageCardRuns(inner, colors,
				widget.Run{Text: widget.Cut(message.mention, room), Foreground: v.tokens.AccentText, Bold: true},
				widget.Run{Text: widget.Cut(message.text, room-termtext.Width(message.mention)), Foreground: v.tokens.Text}),
		)
	}
	return rows
}

// activity is one loud activity row, a raid.
func (v themePreview) activity(inner int) []string {
	inks := widget.NewActivityInks(&v.tokens)
	look := widget.ActivityLook{Inks: &inks, Width: inner, ActiveChannel: previewChannel}
	raid := widget.ActivityEntry{
		Kind: widget.ActivityIRCEvent, Channel: previewChannel, Actor: "synthwave",
		Text: "synthwave raided with 42 viewers", At: time.Date(2026, 8, 1, 20, 20, 0, 0, time.Local),
	}
	return []string{look.Line(widget.ActivityRow{Entry: raid, Count: 1}, "")}
}

// composer is the focused input card with a draft, its frame in the accent.
func (v themePreview) composer(inner int) []string {
	card := ComposerCard{
		Rows: [][]widget.Run{{
			{Text: "gg, that palette is clean", Foreground: v.palette.Foreground},
			{Text: "█", Foreground: v.palette.Foreground, Bold: true},
		}},
		Footer: []widget.Run{
			{Text: "#" + previewChannel, Foreground: v.tokens.Text, Bold: true},
			{Text: " · ", Foreground: v.tokens.Faint},
			{Text: "ready", Foreground: v.tokens.SuccessText},
		},
		Width: inner, Top: true, Focused: true,
		Frame: v.palette.Accent, Canvas: v.tokens.Surface, Surface: v.tokens.Surface,
	}
	return strings.Split(RenderComposerCard(card), "\n")
}

// swatches is the palette's nine colors with their hex values, in a grid
// as many columns wide as fit.
func (v themePreview) swatches(inner int) []string {
	colors := [len(previewSwatchNames)]string{
		v.palette.Background, v.palette.Foreground, v.palette.Accent, v.palette.Muted, v.palette.Border,
		v.palette.Surface, v.palette.Warning, v.palette.Error, v.palette.Success,
	}
	nameCells := 0
	for _, name := range previewSwatchNames {
		nameCells = max(nameCells, termtext.Width(name))
	}
	entryCells := swatchChipCells + 1 + nameCells + 1 + swatchHexCells
	if entryCells > inner {
		nameCells, entryCells = 0, swatchChipCells+1+swatchHexCells
	}
	columns := max((inner+swatchColumnGap)/(entryCells+swatchColumnGap), 1)
	rows := make([]string, 0, (len(colors)+columns-1)/columns)
	for start := 0; start < len(colors); start += columns {
		line := widget.StyledLine{Width: inner, Background: v.tokens.Surface}
		for index := start; index < min(start+columns, len(colors)); index++ {
			if index > start {
				line.Write(widget.BlankCells(swatchColumnGap), "", false)
			}
			v.writeSwatch(&line, colors[index], previewSwatchNames[index], nameCells)
		}
		line.Write(widget.BlankCells(inner-line.Used), "", false)
		rows = append(rows, line.String())
	}
	return rows
}

// writeSwatch writes one grid entry: the color as a block on a raised chip,
// so a color equal to the card's surface still shows, then its name padded
// to nameCells (none when 0) and its hex value. An unset color is dotted
// and reads "unset".
func (v themePreview) writeSwatch(line *widget.StyledLine, color, name string, nameCells int) {
	hex, block, blockColor := color, themeSwatchCell, color
	if strings.TrimSpace(color) == "" {
		hex, block, blockColor = "unset", themeSwatchEmptyCell, v.tokens.MutedText
	}
	chip := widget.NewInk("", v.tokens.SurfaceHi, false)
	line.WriteInk(" ", chip)
	line.WriteInk(block, widget.NewInk(blockColor, v.tokens.SurfaceHi, false))
	line.WriteInk(" ", chip)
	if nameCells > 0 {
		line.Write(" "+termtext.Fit(name, nameCells), v.tokens.MutedText, false)
	}
	line.Write(" "+termtext.Fit(hex, swatchHexCells), v.tokens.Text, false)
}
