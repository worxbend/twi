package app

import (
	"testing"
	"time"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/config"
)

func TestScheduleFrameTickRunsContinuouslyWhenAnimationEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)

	cmd := model.scheduleFrameTick()
	if cmd == nil {
		t.Fatal("scheduleFrameTick() = nil, want a tea.Cmd")
	}
	if !model.frames.frameTickScheduled {
		t.Fatal("frameTickScheduled = false after scheduling, want true")
	}
	if second := model.scheduleFrameTick(); second != nil {
		t.Fatal("scheduleFrameTick() while already scheduled returned non-nil, want nil")
	}
}

func TestScheduleFrameTickDisabledWhenAnimationOff(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	model := newMockModel("alpha", cfg)

	if cmd := model.scheduleFrameTick(); cmd != nil {
		t.Fatal("scheduleFrameTick() with animation off returned non-nil, want nil")
	}
}

func TestUpdateFrameMsgAdvancesAndReschedules(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.frames.frameTickScheduled = true

	now := time.Now()
	updated, cmd := model.Update(animation.FrameMsg{At: now})
	model = updated.(shellModel)

	if model.frames.lastFrameAt != now {
		t.Fatalf("lastFrameAt = %v, want %v", model.frames.lastFrameAt, now)
	}
	if cmd == nil {
		t.Fatal("Update(FrameMsg) returned nil cmd, want a re-scheduled frame tick")
	}
	if !model.frames.frameTickScheduled {
		t.Fatal("frameTickScheduled = false after FrameMsg, want true")
	}
}
