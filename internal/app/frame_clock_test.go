package app

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
)

func TestScheduleFrameEmitsFrameMsg(t *testing.T) {
	cmd := scheduleFrame(time.Millisecond)
	if cmd == nil {
		t.Fatal("scheduleFrame returned nil command")
	}
	msg := cmd()
	frame, ok := msg.(frameMsg)
	if !ok {
		t.Fatalf("scheduleFrame command produced %T, want frameMsg", msg)
	}
	if frame.At.IsZero() {
		t.Fatal("frameMsg.At is zero")
	}
}

func TestScheduleFrameDefaultsNonPositiveInterval(t *testing.T) {
	cmd := scheduleFrame(0)
	if cmd == nil {
		t.Fatal("scheduleFrame returned nil command")
	}
	if _, ok := cmd().(frameMsg); !ok {
		t.Fatal("scheduleFrame(0) did not produce a frameMsg")
	}
}

var _ tea.Cmd = scheduleFrame(defaultFrameInterval)

func TestFrameIntervalFollowsVisibleMotion(t *testing.T) {
	tests := []struct {
		name  string
		model shellModel
		want  time.Duration
	}{
		{name: "open channel fast", model: frameMotionModel(display.MotionFast), want: 200 * time.Millisecond},
		{name: "open channel reduced", model: frameMotionModel(display.MotionReduced), want: 400 * time.Millisecond},
		{name: "motion off", model: frameMotionModel(display.MotionOff), want: 0},
		{name: "motion off during splash", model: frameSplashModel(display.MotionOff), want: 0},
		{name: "palette mid-reveal", model: framePaletteModel(display.MotionFast, false), want: 45 * time.Millisecond},
		{name: "palette mid-reveal reduced", model: framePaletteModel(display.MotionReduced, false), want: 90 * time.Millisecond},
		{name: "palette reveal finished", model: framePaletteModel(display.MotionFast, true), want: 200 * time.Millisecond},
		{name: "palette mid-reveal beats empty state", model: framePaletteOn(frameEmptyModel(display.MotionFast), false), want: 45 * time.Millisecond},
		{name: "splash", model: frameSplashModel(display.MotionFast), want: 30 * time.Millisecond},
		{name: "splash reduced", model: frameSplashModel(display.MotionReduced), want: 55 * time.Millisecond},
		{name: "empty state", model: frameEmptyModel(display.MotionFast), want: 90 * time.Millisecond},
		{name: "empty state reduced", model: frameEmptyModel(display.MotionReduced), want: 180 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.model.frameInterval(); got != tt.want {
				t.Errorf("frameInterval() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestFrameTickRearmsAtTheVisibleInterval(t *testing.T) {
	model := framePaletteModel(display.MotionFast, false)
	model.frames.frameTickScheduled = true

	updated, cmd := model.Update(frameMsg{At: time.Unix(10, 0)})
	if cmd == nil {
		t.Fatal("FrameMsg returned nil cmd, want the next tick")
	}
	if got := updated.(shellModel).frameInterval(); got != 45*time.Millisecond {
		t.Fatalf("re-armed interval = %s, want 45ms", got)
	}
}

func TestFrameRateFollowsGradientCadence(t *testing.T) {
	model := frameMotionModel(display.MotionFast)
	start := time.Unix(1_700_000_000, 0)
	for i := range 5 {
		onFrame(&model, frameMsg{At: start.Add(time.Duration(i) * gradientPeriodFast)})
	}
	if got := fps(model); got != 5 {
		t.Fatalf("fps = %v, want 5 over the last second at 200ms", got)
	}
}

func frameMotionModel(mode display.MotionMode) shellModel {
	cfg := config.Default()
	cfg.UI.AnimationMode = mode
	return newMockModel("alpha", cfg)
}

func frameSplashModel(mode display.MotionMode) shellModel {
	model := frameMotionModel(mode)
	model.frames.splashUntil = time.Now().Add(time.Hour)
	return model
}

func frameEmptyModel(mode display.MotionMode) shellModel {
	cfg := config.Default()
	cfg.UI.AnimationMode = mode
	cfg.Chat.DefaultChannels = nil
	return newShellModel("", cfg, nil)
}

func framePaletteModel(mode display.MotionMode, done bool) shellModel {
	return framePaletteOn(frameMotionModel(mode), done)
}

func framePaletteOn(model shellModel, done bool) shellModel {
	model.overlays.active = overlayPalette
	seq := reveal.NewSequence([]render.Row{{
		Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "alpha"}},
	}}, model.motion.config, time.Unix(0, 0))
	if done {
		seq.Complete()
	}
	model.frames.paletteRevealSeq = seq
	return model
}
