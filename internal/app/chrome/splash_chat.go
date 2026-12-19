package chrome

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// The splash shows a tiny chat of its own while twi starts up.
//
// A progress bar tells you something is happening; it does not tell you what
// the thing you are starting actually does. A few characters talking to each
// other does both, using the same per-author color hashing and the same
// right-of-name layout that real chat uses, so the splash is a preview rather
// than unrelated decoration.
//
// Everything here is a pure function of the splash fraction. No extra model
// state, no second clock, and every frame is reproducible in a test.

// SplashMascot is one participant in the startup chat.
type SplashMascot struct {
	Name string
	Face string
}

// splashMascots are deliberately kaomoji rather than emoji: they render at a
// predictable width in every terminal twi supports, including the ones that
// draw emoji at one cell and break alignment everywhere else.
var splashMascots = []SplashMascot{
	{Name: "bitbuddy", Face: "(•‿•)"},
	{Name: "pixelcat", Face: "(=^･ω･^=)"},
	{Name: "moddington", Face: "ʕ•ᴥ•ʔ"},
	{Name: "lurkbot", Face: "(¬‿¬)"},
	{Name: "raidgoose", Face: "(°□°)"},
}

// SplashChatLine is one scripted startup chat message.
type SplashChatLine struct {
	Mascot int
	Text   string
}

// SplashChatScript reads as a channel warming up: someone says hello, someone
// lurks, a raid lands. It is short enough to finish inside the splash and
// generic enough not to imply anything about the user's own channel.
var SplashChatScript = []SplashChatLine{
	{Mascot: 0, Text: "hey chat 👋"},
	{Mascot: 1, Text: "nyaa~ terminal gang"},
	{Mascot: 2, Text: "keeping it civil in here"},
	{Mascot: 3, Text: "just lurking, as is tradition"},
	{Mascot: 4, Text: "RAID INCOMING"},
	{Mascot: 0, Text: "gg that was fast"},
	{Mascot: 1, Text: "no browser tab in sight"},
}

const (
	// SplashChatStart and splashChatEnd bound the chat inside the splash, so
	// the logo lands first and the last line is readable before the dashboard
	// replaces it.
	SplashChatStart = 0.14
	splashChatEnd   = 0.94
	// splashChatTypeShare is how much of each message's slot is spent typing
	// it in. The remainder holds it steady, which is what makes the sequence
	// readable rather than a blur.
	splashChatTypeShare = 0.55
	// SplashChatMaxRows caps how much vertical room the chat may claim.
	SplashChatMaxRows = 5
)

// SplashChatRows renders the messages revealed by fraction, newest last,
// already styled on canvas and padded to width. It returns nothing when there
// is no room, so the caller can lay out around it.
func SplashChatRows(palette theme.Palette, canvas string, fraction float64, width, maxRows int) []string {
	if width < 18 || maxRows <= 0 {
		return nil
	}
	revealed, typing := SplashChatProgress(fraction)
	if revealed == 0 {
		return nil
	}

	// Show the tail: the chat scrolls like the real thing rather than
	// growing until it runs out of screen.
	first := 0
	if revealed > maxRows {
		first = revealed - maxRows
	}

	colors := splashChatColors{palette: palette, canvas: canvas}
	rows := make([]string, 0, revealed-first)
	for i := first; i < revealed; i++ {
		line := SplashChatScript[i]
		text := line.Text
		if i == revealed-1 && typing < 1 {
			text = termtext.TruncateToFraction(text, typing)
		}
		rows = append(rows, colors.row(splashMascots[line.Mascot], text, width, i == revealed-1 && typing < 1))
	}
	return rows
}

type splashChatColors struct {
	palette theme.Palette
	canvas  string
}

// row lays out one message as "face name: text", coloring the face and name
// with the same hash real chatters get, so a familiar chat line is what a new
// user sees first.
func (c splashChatColors) row(mascot SplashMascot, text string, width int, typing bool) string {
	color := theme.IdentityColor(mascot.Name, []string{c.palette.Background, c.palette.Surface}, c.palette.Accent)

	head := mascot.Face + " " + mascot.Name
	if typing {
		text += "▍"
	}

	// Drop the face first, before touching the message: what was said
	// matters more than who has room to be drawn.
	if termtext.Width(head+": "+text) > width {
		head = mascot.Name
	}

	styledHead := widget.StyledText(head, color, c.canvas, true)
	styledSep := widget.StyledText(": ", c.palette.Muted, c.canvas, false)
	body := termtext.Fit(text, max(width-termtext.Width(head)-2, 1))
	styledBody := widget.StyledText(body, c.palette.Foreground, c.canvas, false)

	plainWidth := termtext.Width(head) + 2 + termtext.Width(body)
	pad := ""
	if plainWidth < width {
		pad = widget.StyledText(strings.Repeat(" ", width-plainWidth), c.palette.Foreground, c.canvas, false)
	}
	return styledHead + styledSep + styledBody + pad
}

// SplashChatProgress maps the splash fraction onto how many scripted messages
// are visible and how far through typing the newest one is (within [0, 1]).
func SplashChatProgress(fraction float64) (revealed int, typing float64) {
	if fraction < SplashChatStart {
		return 0, 0
	}
	span := splashChatEnd - SplashChatStart
	if span <= 0 {
		return len(SplashChatScript), 1
	}
	progress := (fraction - SplashChatStart) / span
	if progress >= 1 {
		return len(SplashChatScript), 1
	}

	slot := 1.0 / float64(len(SplashChatScript))
	index := int(progress / slot)
	if index >= len(SplashChatScript) {
		return len(SplashChatScript), 1
	}
	within := (progress - float64(index)*slot) / slot
	typing = ClampFraction(within / splashChatTypeShare)
	return index + 1, typing
}
