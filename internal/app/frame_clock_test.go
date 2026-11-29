package app

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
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
