package history

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestHeartbeatFreshnessSpansThreeHeartbeats pins the DATA-013 coupling: a
// live recorder may miss two heartbeats before its capture stops counting.
func TestHeartbeatFreshnessSpansThreeHeartbeats(t *testing.T) {
	if heartbeatFreshness < 3*HeartbeatInterval {
		t.Fatalf("heartbeatFreshness %v < 3 * HeartbeatInterval %v", heartbeatFreshness, HeartbeatInterval)
	}
}

// TestCoverageJudgesOpenCaptureByStoreClock extends an open capture to the
// store clock only while its last heartbeat is fresh.
func TestCoverageJudgesOpenCaptureByStoreClock(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	beat := start.Add(time.Minute)
	if err := s.BeginCapture(ctx, "alpha", "session", "irc", start); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "session", beat); err != nil {
		t.Fatal(err)
	}
	now := beat.Add(heartbeatFreshness)
	s.now = func() time.Time { return now }
	if err := s.CheckCoverage(ctx, []string{"alpha"}, start, now); err != nil {
		t.Fatalf("fresh heartbeat: %v", err)
	}
	now = beat.Add(heartbeatFreshness + time.Second)
	if err := s.CheckCoverage(ctx, []string{"alpha"}, start, now); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("stale heartbeat: %v, want ErrIncomplete", err)
	}
}
