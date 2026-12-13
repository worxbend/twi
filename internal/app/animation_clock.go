package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/reveal"
)

// frameState holds animation-clock timestamps, splash timing, and palette reveal state.
type frameState struct {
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
	ticks := tickState(m)
	if ticks.frame {
		return nil
	}
	interval := m.frameInterval()
	if interval <= 0 {
		return nil
	}
	ticks.frame = true
	return scheduleFrame(interval)
}

// onFrame advances FPS sampling and palette reveal, then rearms one frame tick.
func onFrame(m *shellModel, msg frameMsg) tea.Cmd {
	tickState(m).frame = false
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
