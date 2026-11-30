package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/reveal"
)

// frameState is the animation clock: what is currently being animated, and
// which timers are already in flight.
//
// The "scheduled" flags matter more than they look. Bubble Tea timers are
// commands, not a running loop, so scheduling one twice makes animation run
// at double speed and burn processor twice over; these flags are what make
// scheduling idempotent. frameTimestamps is the sliding window the status
// line's frame rate is measured over.
type frameState struct {
	frameTickScheduled  bool
	lastFrameAt         time.Time
	splashUntil         time.Time
	splashSkipped       bool
	frameTimestamps     []time.Time
	revealTickScheduled bool
	paletteRevealSeq    reveal.Sequence
	paletteRevealKey    string
}

// scheduleFrameTick arms one chrome tick at the current frameInterval. A tick
// already in flight is left alone, so the clock cannot run twice.
func scheduleFrameTick(m *shellModel) tea.Cmd {
	if m.frames.frameTickScheduled {
		return nil
	}
	interval := m.frameInterval()
	if interval <= 0 {
		return nil
	}
	m.frames.frameTickScheduled = true
	return scheduleFrame(interval)
}

// onFrame runs once per animation-clock tick. It records the frame for
// FPS measurement and advances the command-palette typewriter reveal. The
// splash expires when now() passes splashUntil, and this tick is what now()
// prefers, so the splash needs no other per-tick bookkeeping. The tick
// clears the "already scheduled" flag it was armed with and asks for the
// next one, so only one is ever in flight.
func onFrame(m *shellModel, msg frameMsg) tea.Cmd {
	m.frames.frameTickScheduled = false
	now := msg.At
	m.frames.lastFrameAt = now
	m.frames.frameTimestamps = append(m.frames.frameTimestamps, now)
	cutoff := now.Add(-time.Second)
	trimmed := m.frames.frameTimestamps[:0]
	for _, ts := range m.frames.frameTimestamps {
		if ts.After(cutoff) {
			trimmed = append(trimmed, ts)
		}
	}
	m.frames.frameTimestamps = trimmed
	sampleResourceUsage(m, now)
	if m.overlays.active == overlayPalette {
		refreshPaletteReveal(m, visibleCommandPaletteCommands(*m), now)
	}
	return scheduleFrameTick(m)
}

// now is the clock splash expiry and chat-rate sampling share. A frame tick
// wins, then an injected clock, then the wall clock. Once a frame has
// landed, View follows that tick instead of reading the wall clock.
func (m shellModel) now() time.Time {
	if !m.frames.lastFrameAt.IsZero() {
		return m.frames.lastFrameAt
	}
	if m.channels != nil && m.channels.clock != nil {
		return m.channels.clock.Now()
	}
	return time.Now()
}

// motionSetting is the motion mode and reveal timing the shell was built with.
// A zero value reads as fast motion, as a zero reveal.Config does.
type motionSetting struct{ config reveal.Config }

func (s motionSetting) mode() display.MotionMode { return s.config.Mode }
func (s motionSetting) off() bool                { return s.config.Mode == display.MotionOff }
func (s motionSetting) reduced() bool            { return s.config.Mode == display.MotionReduced }

// animationConfigFor reads the configured animation_mode at the config
// boundary. Any value but off or reduced keeps the default, fast motion.
func animationConfigFor(mode display.MotionMode) reveal.Config {
	cfg := reveal.DefaultConfig()
	if mode == display.MotionOff || mode == display.MotionReduced {
		cfg.Mode = mode
	}
	return cfg
}
