package app

import (
	"time"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
)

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
// passes shellModel.now, so the splash never reads the wall clock either.
func splashViewAt(m shellModel, now time.Time) string {
	width := max(m.width, 1)
	height := max(m.height, 1)
	fraction := splashFraction(m, now)
	canvas := canvasBackground(m)

	contentWidth := chrome.SplashContentWidth(width)
	logo := chrome.SplashLogoForSize(width, height)
	logoWidth := chrome.WidestLine(logo)
	phase := gradientPhase(m, max(logoWidth, 1))

	logoLines := make([]string, 0, len(logo))
	for row, line := range logo {
		centered := chrome.CenteredFittedLine(line, contentWidth)
		logoLines = append(logoLines, chrome.GradientText(centered, chrome.Gradient{
			Start: m.theme.Accent, End: chrome.GradientEndFor(m.theme.Palette), Background: canvas,
			Phase: phase + row*2, Bold: true,
		}))
	}

	elapsed := splashElapsed(m, now)
	taglineLine := splashTaglineLine(m, contentWidth, elapsed, canvas)
	decorativeLine := splashDecorativeLine(m, contentWidth, elapsed, canvas)
	blankLine := widget.StyledText(chrome.CenteredFittedLine("", contentWidth), m.theme.Muted, canvas, false)
	progressWidth := min(chrome.SplashProgressWidth, max(contentWidth-2, 0))
	// The boot meter is the design system's sub-cell progress bar: a gradient
	// fill in eighth-cell steps over a dim track, bracketed in mute if it fits.
	meter := chrome.ProgressBar(chrome.ProgressBarSpec{
		Palette: m.theme.Palette, Tokens: tokens(m), Width: progressWidth,
		Fraction: fraction, Background: canvas, Phase: phase,
	})
	if contentWidth >= progressWidth+2 {
		meter = widget.StyledText("[", m.theme.Muted, canvas, false) + meter + widget.StyledText("]", m.theme.Muted, canvas, false)
	}
	progressLine := centeredEffectLine(meter, contentWidth, canvas)
	phaseLine := chrome.SplashPhaseLine(fraction, activeChannelName(m), contentWidth, m.theme.Muted, canvas)
	// The chat gets whatever vertical room is left after everything else has
	// been placed, so it never pushes the logo or the progress bar off a
	// short terminal.
	chatRows := chrome.SplashChatRows(m.theme.Palette, canvas, fraction, contentWidth, chrome.SplashChatBudget(height, len(logo)))
	lines := chrome.SplashLinesForHeight(height, chrome.SplashParts{
		Logo: logoLines, Tagline: taglineLine, Decorative: decorativeLine,
		Blank: blankLine, Progress: progressLine, Phase: phaseLine, Chat: chatRows,
	})
	return chrome.RenderSplashCanvas(width, height, canvas, lines)
}

// splashTaglineLine types the tagline in behind a caret. The label is
// animated at its own width and centered afterward, so the words settle into
// their final position instead of sliding left as characters land.
//
// The step is set explicitly rather than taken from the effect default
// because the tagline has to finish inside chrome.SplashDuration in every
// animation mode; a reduced-motion default would still be typing when the
// splash lifts.
func splashTaglineLine(m shellModel, contentWidth int, elapsed time.Duration, canvas string) string {
	cfg := textEffectConfig(m, animation.EffectTypewriter)
	cfg.Bold = true
	cfg.Step = chrome.SplashTaglineStep(m.motion.mode())
	frame := animatedText(termtext.Take(chrome.SplashTaglineText, contentWidth), cfg, elapsed-chrome.SplashTaglineDelay, canvas)
	return centeredEffectLine(frame, contentWidth, canvas)
}

// splashDecorativeLine sweeps a highlight across the strapline while the
// tagline types, so the boot sequence has motion on both lines without two
// competing reveals.
func splashDecorativeLine(m shellModel, contentWidth int, elapsed time.Duration, canvas string) string {
	cfg := textEffectConfig(m, animation.EffectShimmer)
	cfg.Base = m.theme.Muted
	frame := animatedText(termtext.Take(chrome.SplashDecorativeText, contentWidth), cfg, elapsed, canvas)
	return centeredEffectLine(frame, contentWidth, canvas)
}

// splashElapsed returns how long the splash has been on screen at now.
func splashElapsed(m shellModel, now time.Time) time.Duration {
	if m.frames.splashUntil.IsZero() {
		return 0
	}
	return chrome.SplashDuration - m.frames.splashUntil.Sub(now)
}

func splashFraction(m shellModel, now time.Time) float64 {
	return chrome.ClampFraction(float64(splashElapsed(m, now)) / float64(chrome.SplashDuration))
}

// splashDeadline returns when the startup splash should end, or the zero
// time when animation is disabled (splashActive treats a zero deadline as
// "no splash").
func splashDeadline(mode display.MotionMode) time.Time {
	if mode == display.MotionOff {
		return time.Time{}
	}
	return time.Now().Add(chrome.SplashDuration)
}
