package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// defaultFrameInterval is the shared animation clock's tick rate. ~10fps is
// enough for pulsing status indicators, flashes, the startup splash, and
// typewriter reveals without meaningful CPU overhead.
const defaultFrameInterval = 100 * time.Millisecond

// frameMsg is emitted by the shared animation clock. Unlike the reveal-queue
// tick (which only runs while chat rows are being typed in), the frame clock
// ticks continuously so every chrome animation effect can share one driver.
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
