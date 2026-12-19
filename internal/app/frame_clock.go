package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/app/chrome"
)

// defaultFrameInterval is the tick used when a caller does not name one,
// including the workload benchmark's simulated chrome step. The live clock
// waits frameInterval instead.
const defaultFrameInterval = 100 * time.Millisecond

const (
	gradientPeriodFast    = 200 * time.Millisecond
	gradientPeriodReduced = 400 * time.Millisecond
)

// frameMsg is emitted by the shared animation clock. Unlike the reveal-queue
// tick (which only runs while chat rows are being typed in), the frame clock
// ticks while some chrome motion is visible so those effects share one driver.
type frameMsg struct {
	At time.Time
}

// scheduleFrame returns a tea.Cmd that emits a frameMsg after interval.
func scheduleFrame(interval time.Duration) tea.Cmd {
	if interval <= 0 {
		interval = defaultFrameInterval
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return frameMsg{At: t}
	})
}

// frameInterval is the next chrome tick. It matches the fastest motion on
// screen, so an idle channel does not repaint a frame the gradient rail has
// not moved. Zero means the clock stays stopped.
func (m shellModel) frameInterval() time.Duration {
	switch {
	case m.motion.off():
		return 0
	case m.overlays.active == overlayPalette && !m.frames.paletteRevealSeq.Done():
		return animation.Step(animation.EffectTypewriter, m.motion.mode())
	case splashActive(m):
		// The tagline overrides the typewriter step so the line finishes
		// inside chrome.SplashDuration. Tick at that step, not the effect default.
		return chrome.SplashTaglineStep(m.motion.mode())
	case m.channels.empty():
		// The bouncing scanner is the fastest empty-state motion.
		return animation.Step(animation.EffectBounce, m.motion.mode())
	default:
		return gradientPeriod(m)
	}
}

func gradientPeriod(m shellModel) time.Duration {
	if m.motion.reduced() {
		return gradientPeriodReduced
	}
	return gradientPeriodFast
}
