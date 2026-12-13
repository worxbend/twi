package app

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	splashProgressWidth  = 28
	splashTaglineText    = "twi // terminal Twitch chat"
	splashDecorativeText = "✦  expressive chat, zero browser chrome  ✦"
	// splashTaglineDelay holds the tagline blank long enough for the logo
	// to register before the typing starts.
	splashTaglineDelay = 240 * time.Millisecond
	// splashDuration is long enough for the startup chat to play through.
	// Any keypress skips it, so the wait is never something a user is stuck
	// with once they know it is there.
	splashDuration = 10 * time.Second
)

var splashLogo = []string{
	"████████╗██╗    ██╗██╗",
	"╚══██╔══╝██║    ██║██║",
	"   ██║   ██║ █╗ ██║██║",
	"   ██║   ██║███╗██║██║",
	"   ╚═╝   ╚══╝╚══╝╚═╝╚═╝",
}

// splashActive reports whether the animated startup splash should still cover
// the normal dashboard. Any keypress sets splashSkipped so users are never
// trapped waiting it out.
func splashActive(m shellModel) bool {
	if m.frames.splashUntil.IsZero() || m.frames.splashSkipped {
		return false
	}
	return m.now().Before(m.frames.splashUntil)
}

func splashView(m shellModel) string {
	return splashViewAt(m, m.now())
}

// splashViewAt renders a staged, terminal-native boot sequence. The logo's
// accent gradient shimmers with the shared frame clock while the tagline types
// in and the progress head moves through named initialization phases. Keeping
// now explicit makes every animation state deterministic in tests. splashView
// passes the shell clock so production does not read the wall clock itself.
func splashViewAt(m shellModel, now time.Time) string {
	width := clampMin(m.width, 1)
	height := clampMin(m.height, 1)
	fraction := splashFraction(m, now)
	canvas := canvasBackground(m)

	contentWidth := splashContentWidth(width)
	logo := splashLogo
	if width < 38 || height < 13 {
		logo = []string{"╭── ✦ twi ✦ ──╮"}
	}
	logoWidth := widestLine(logo)
	phase := gradientPhase(m, clampMin(logoWidth, 1))

	logoLines := make([]string, 0, len(logo))
	for row, line := range logo {
		centered := centeredFittedLine(line, contentWidth)
		logoLines = append(logoLines, gradientForegroundText(centered, gradientStyle{
			start: m.theme.Accent, end: gradientEndColor(m), background: canvas,
			phase: phase + row*2, bold: true,
		}))
	}

	elapsed := splashElapsed(m, now)
	taglineLine := splashTaglineLine(m, contentWidth, elapsed, canvas)
	decorativeLine := splashDecorativeLine(m, contentWidth, elapsed, canvas)
	blankLine := styledText(centeredFittedLine("", contentWidth), m.theme.Muted, canvas, false)
	progressWidth := min(splashProgressWidth, clampMin(contentWidth-2, 0))
	// The boot meter is the design system's sub-cell progress bar: a gradient
	// fill advancing in eighth-cell steps over a dim track, bracketed in mute.
	progressLine := centeredEffectLine(
		styledText("[", m.theme.Muted, canvas, false)+progressBar(m, progressWidth, fraction, canvas, phase)+
			styledText("]", m.theme.Muted, canvas, false),
		contentWidth,
		canvas,
	)
	phaseLabel := splashPhaseLabel(fraction, activeChannelName(m))
	if hint := splashSkipHint(fraction); hint != "" && contentWidth >= termtext.Width(phaseLabel)+termtext.Width(hint)+5 {
		phaseLabel += "   ·   " + hint
	}
	phaseLine := styledText(centeredFittedLine(phaseLabel, contentWidth), m.theme.Muted, canvas, false)
	// The chat gets whatever vertical room is left after everything else has
	// been placed, so it never pushes the logo or the progress bar off a
	// short terminal.
	chatRows := splashChatRows(m, fraction, contentWidth, splashChatBudget(height, len(logo)))
	lines := splashLinesForHeight(height, splashParts{
		logo: logoLines, tagline: taglineLine, decorative: decorativeLine,
		blank: blankLine, progress: progressLine, phase: phaseLine, chat: chatRows,
	})

	content := strings.Join(lines, "\n")
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Align(lipgloss.Center, lipgloss.Center).
		Background(lipgloss.Color(canvas)).
		Render(content)
}

// splashChatBudget returns how many chat rows the terminal can spare once
// the logo, tagline, decorative line, spacer, progress bar and phase label
// have taken theirs. Returning zero simply omits the chat.
func splashChatBudget(height, logoLines int) int {
	const fixedRows = 5 // tagline, decorative, blank, progress, phase
	spare := height - logoLines - fixedRows - 1
	if spare < 1 {
		return 0
	}
	return min(spare, splashChatMaxRows)
}

type splashParts struct {
	logo, chat                                  []string
	tagline, decorative, blank, progress, phase string
}

func splashLinesForHeight(height int, parts splashParts) []string {
	switch {
	case height <= 1:
		return parts.logo[:1]
	case height == 2:
		return []string{parts.logo[0], parts.phase}
	case height == 3:
		return []string{parts.logo[0], parts.progress, parts.phase}
	case height == 4:
		return []string{parts.logo[0], parts.tagline, parts.progress, parts.phase}
	case height == 5:
		return []string{parts.logo[0], parts.tagline, parts.decorative, parts.progress, parts.phase}
	}
	lines := make([]string, 0, len(parts.logo)+5+len(parts.chat))
	lines = append(lines, parts.logo...)
	lines = append(lines, parts.tagline, parts.decorative)
	if len(parts.chat) > 0 {
		lines = append(lines, parts.blank)
		lines = append(lines, parts.chat...)
	}
	lines = append(lines, parts.blank, parts.progress, parts.phase)
	return lines
}

// splashTaglineLine types the tagline in behind a caret. The label is
// animated at its own width and centered afterward, so the words settle into
// their final position instead of sliding left as characters land.
//
// The step is set explicitly rather than taken from the effect default
// because the tagline has to finish inside splashDuration in every animation
// mode; a reduced-motion default would still be typing when the splash lifts.
func splashTaglineLine(m shellModel, contentWidth int, elapsed time.Duration, canvas string) string {
	cfg := textEffectConfig(m, animation.EffectTypewriter)
	cfg.Bold = true
	cfg.Step = splashTaglineStep(m.motion.mode())
	frame := animatedText(termtext.Take(splashTaglineText, contentWidth), cfg, elapsed-splashTaglineDelay, canvas)
	return centeredEffectLine(frame, contentWidth, canvas)
}

// splashDecorativeLine sweeps a highlight across the strapline while the
// tagline types, so the boot sequence has motion on both lines without two
// competing reveals.
func splashDecorativeLine(m shellModel, contentWidth int, elapsed time.Duration, canvas string) string {
	cfg := textEffectConfig(m, animation.EffectShimmer)
	cfg.Base = m.theme.Muted
	frame := animatedText(termtext.Take(splashDecorativeText, contentWidth), cfg, elapsed, canvas)
	return centeredEffectLine(frame, contentWidth, canvas)
}

func splashTaglineStep(mode display.MotionMode) time.Duration {
	if mode == display.MotionReduced {
		return 55 * time.Millisecond
	}
	return 30 * time.Millisecond
}

// splashElapsed returns how long the splash has been on screen at now.
func splashElapsed(m shellModel, now time.Time) time.Duration {
	if m.frames.splashUntil.IsZero() {
		return 0
	}
	return splashDuration - m.frames.splashUntil.Sub(now)
}

func splashFraction(m shellModel, now time.Time) float64 {
	return clampFraction(float64(splashElapsed(m, now)) / float64(splashDuration))
}

func splashContentWidth(width int) int {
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

func widestLine(lines []string) int {
	widest := 0
	for _, line := range lines {
		widest = max(widest, termtext.Width(line))
	}
	return widest
}

func clampFraction(value float64) float64 {
	return min(max(value, 0), 1)
}

// centeredPlainLine center-pads plain (non-ANSI) text to width with spaces.
// Callers style the complete padded result so every cell carries the active
// terminal background instead of exposing transparent gaps after ANSI resets.
func centeredPlainLine(text string, width int) string {
	textWidth := lipgloss.Width(text)
	if textWidth >= width {
		return text
	}
	total := width - textWidth
	left := total / 2
	right := total - left
	return strings.Repeat(" ", left) + text + strings.Repeat(" ", right)
}

func centeredFittedLine(text string, width int) string {
	return centeredPlainLine(strings.TrimRight(termtext.Fit(text, width), " "), width)
}

// splashDeadline returns when the startup splash should end, or the zero
// time when animation is disabled (splashActive treats a zero deadline as
// "no splash").
func splashDeadline(mode display.MotionMode) time.Time {
	if mode == display.MotionOff {
		return time.Time{}
	}
	return time.Now().Add(splashDuration)
}
