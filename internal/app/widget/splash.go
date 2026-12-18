package widget

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// SplashProgressWidth is the maximum width in cells of the startup progress
	// bar inside its brackets.
	SplashProgressWidth = 28
	// SplashTaglineText is the primary startup tagline typed below the logo.
	SplashTaglineText = "twi // terminal Twitch chat"
	// SplashDecorativeText is the strapline rendered below the tagline.
	SplashDecorativeText = "✦  expressive chat, zero browser chrome  ✦"
	// SplashTaglineDelay holds the tagline blank long enough for the logo
	// to register before the typing starts.
	SplashTaglineDelay = 240 * time.Millisecond
	// SplashDuration is long enough for the logo, the tagline and the startup
	// chat to play through without holding up the dashboard. Any keypress
	// skips it, so the wait is never something a user is stuck with once they
	// know it is there.
	SplashDuration = 2500 * time.Millisecond
)

// splashLogo is the full-size startup wordmark.
var splashLogo = []string{
	"████████╗██╗    ██╗██╗",
	"╚══██╔══╝██║    ██║██║",
	"   ██║   ██║ █╗ ██║██║",
	"   ██║   ██║███╗██║██║",
	"   ╚═╝   ╚══╝╚══╝╚═╝╚═╝",
}

// SplashParts groups the pre-rendered lines of one startup splash frame.
type SplashParts struct {
	Logo, Chat                                  []string
	Tagline, Decorative, Blank, Progress, Phase string
}

// SplashLogoForSize selects the full wordmark when the viewport has room and a
// compact single-line fallback on narrow or short terminals.
func SplashLogoForSize(width, height int) []string {
	if width < 38 || height < 13 {
		return []string{"╭── ✦ twi ✦ ──╮"}
	}
	return splashLogo
}

// SplashChatBudget returns how many chat rows the terminal can spare once
// the logo, tagline, decorative line, spacer, progress bar and phase label
// have taken theirs. Returning zero simply omits the chat.
func SplashChatBudget(height, logoLines int) int {
	const fixedRows = 5 // tagline, decorative, blank, progress, phase
	spare := height - logoLines - fixedRows - 1
	if spare < 1 {
		return 0
	}
	return min(spare, SplashChatMaxRows)
}

// SplashLinesForHeight selects and orders the visible splash lines so short
// terminals degrade gracefully without overflowing height.
func SplashLinesForHeight(height int, parts SplashParts) []string {
	firstLogo := ""
	if len(parts.Logo) > 0 {
		firstLogo = parts.Logo[0]
	}
	switch {
	case height <= 1:
		return []string{firstLogo}
	case height == 2:
		return []string{firstLogo, parts.Phase}
	case height == 3:
		return []string{firstLogo, parts.Progress, parts.Phase}
	case height == 4:
		return []string{firstLogo, parts.Tagline, parts.Progress, parts.Phase}
	case height == 5:
		return []string{firstLogo, parts.Tagline, parts.Decorative, parts.Progress, parts.Phase}
	}
	lines := make([]string, 0, len(parts.Logo)+5+len(parts.Chat))
	lines = append(lines, parts.Logo...)
	lines = append(lines, parts.Tagline, parts.Decorative)
	if len(parts.Chat) > 0 {
		lines = append(lines, parts.Blank)
		lines = append(lines, parts.Chat...)
	}
	lines = append(lines, parts.Blank, parts.Progress, parts.Phase)
	return lines
}

// SplashTaglineStep returns the per-character typewriter step so the tagline
// finishes before SplashDuration ends in every motion mode.
func SplashTaglineStep(mode display.MotionMode) time.Duration {
	if mode == display.MotionReduced {
		return 55 * time.Millisecond
	}
	return 30 * time.Millisecond
}

// SplashContentWidth returns the inner splash column width clamped to the
// readable maximum for the terminal width.
func SplashContentWidth(width int) int {
	if width <= 2 {
		return width
	}
	return min(width-2, 54)
}

// splashSkipHint tells the user the splash is optional. Ten seconds is a
// long time to look at a progress bar without knowing you can leave, and a
// skippable wait nobody knows is skippable is just a wait.
func splashSkipHint(fraction float64) string {
	if fraction < 0.12 {
		return ""
	}
	return "press any key to skip"
}

// splashPhaseLabel returns the boot stage label for fraction and channel.
func splashPhaseLabel(fraction float64, channel string) string {
	switch {
	case fraction < 0.22:
		return "◌ twi · loading palette"
	case fraction < 0.48:
		return "◐ warming animation clock"
	case fraction < 0.76:
		return "◓ composing chat surfaces"
	default:
		return "● ready for #" + twitch.NormalizeChannel(channel)
	}
}

// SplashPhaseLine formats and styles the centered phase status line, appending
// the skip hint when it fits within contentWidth.
func SplashPhaseLine(fraction float64, channel string, contentWidth int, muted, canvas string) string {
	phaseLabel := splashPhaseLabel(fraction, channel)
	if hint := splashSkipHint(fraction); hint != "" && contentWidth >= termtext.Width(phaseLabel)+termtext.Width(hint)+5 {
		phaseLabel += "   ·   " + hint
	}
	return StyledText(CenteredFittedLine(phaseLabel, contentWidth), muted, canvas, false)
}

// RenderSplashCanvas centers lines inside a width-by-height viewport painted
// with canvas. Lines past either edge are clipped, never wrapped.
func RenderSplashCanvas(width, height int, canvas string, lines []string) string {
	content := ClipBlock(strings.Join(lines, "\n"), width, height)
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Align(lipgloss.Center, lipgloss.Center).
		Background(lipgloss.Color(canvas)).
		Render(content)
}

// WidestLine returns the maximum terminal cell width across lines.
func WidestLine(lines []string) int {
	widest := 0
	for _, line := range lines {
		widest = max(widest, termtext.Width(line))
	}
	return widest
}

// ClampFraction clamps value into the closed unit interval [0, 1].
func ClampFraction(value float64) float64 {
	return min(max(value, 0), 1)
}

// CenteredPlainLine center-pads plain (non-ANSI) text to width with spaces.
// Callers style the complete padded result so every cell carries the active
// terminal background instead of exposing transparent gaps after ANSI resets.
func CenteredPlainLine(text string, width int) string {
	textWidth := lipgloss.Width(text)
	if textWidth >= width {
		return text
	}
	total := width - textWidth
	left := total / 2
	right := total - left
	return strings.Repeat(" ", left) + text + strings.Repeat(" ", right)
}

// CenteredFittedLine fits plain text to width, trims trailing pad spaces, and
// centers the result within width cells.
func CenteredFittedLine(text string, width int) string {
	return CenteredPlainLine(strings.TrimRight(termtext.Fit(text, width), " "), width)
}
