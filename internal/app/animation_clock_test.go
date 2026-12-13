package app

import (
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/reveal"
)

func TestScheduleFrameTickRunsContinuouslyWhenAnimationEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)

	cmd := scheduleFrameTick(&model)
	if cmd == nil {
		t.Fatal("scheduleFrameTick() = nil, want a tea.Cmd")
	}
	if !model.ticks.frame {
		t.Fatal("frame tick scheduled = false after scheduling, want true")
	}
	if second := scheduleFrameTick(&model); second != nil {
		t.Fatal("scheduleFrameTick() while already scheduled returned non-nil, want nil")
	}
}

func TestScheduleFrameTickDisabledWhenAnimationOff(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)

	if cmd := scheduleFrameTick(&model); cmd != nil {
		t.Fatal("scheduleFrameTick() with animation off returned non-nil, want nil")
	}
}

// The configured animation_mode is converted once, at the config boundary;
// anything but off or reduced keeps fast motion and the default timing.
func TestAnimationConfigForKeepsFastMotionForOtherValues(t *testing.T) {
	cases := map[display.MotionMode]display.MotionMode{
		"off":     display.MotionOff,
		"reduced": display.MotionReduced,
		"fast":    display.MotionFast,
		"":        display.MotionFast,
		"OFF":     display.MotionFast,
		"bogus":   display.MotionFast,
	}
	for value, want := range cases {
		got := animationConfigFor(value)
		wantCfg := reveal.DefaultConfig()
		wantCfg.Mode = want
		if got != wantCfg {
			t.Errorf("animationConfigFor(%q) = %+v, want %+v", value, got, wantCfg)
		}
	}
}

func TestUpdateFrameMsgAdvancesAndReschedules(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.ticks.frame = true

	now := time.Now()
	updated, cmd := model.Update(frameMsg{At: now})
	model = updated.(shellModel)

	if model.frames.lastFrameAt != now {
		t.Fatalf("lastFrameAt = %v, want %v", model.frames.lastFrameAt, now)
	}
	if cmd == nil {
		t.Fatal("Update(FrameMsg) returned nil cmd, want a re-scheduled frame tick")
	}
	if !model.ticks.frame {
		t.Fatal("frame tick scheduled = false after FrameMsg, want true")
	}
}

func TestInitPersistsTickScheduleState(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	useBroadcast(&model, "123", broadcast.Ports{
		Streams:   &recordingStreamLookup{},
		Followers: &appFakeFollowerLookup{page: broadcast.FollowersPage{Total: 1}},
	})

	if cmd := model.Init(); cmd == nil {
		t.Fatal("Init() = nil, want startup batch")
	}
	if cmd := scheduleFrameTick(&model); cmd != nil {
		t.Fatal("scheduleFrameTick immediately after Init() returned non-nil, want nil")
	}
	if cmd := scheduleStreamStatusTick(&model); cmd != nil {
		t.Fatal("scheduleStreamStatusTick immediately after Init() returned non-nil, want nil")
	}
	if cmd := scheduleChannelMetricsTick(&model); cmd != nil {
		t.Fatal("scheduleChannelMetricsTick immediately after Init() returned non-nil, want nil")
	}
}
