package irc

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time      { return c.now }
func (c *stepClock) add(d time.Duration) { c.now = c.now.Add(d) }

// TestDuplicateGuardRejectsCommittedRepeats covers Twitch's msg_duplicate
// rule, which silently drops an identical repeat.
func TestDuplicateGuardRejectsCommittedRepeats(t *testing.T) {
	clock := &stepClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	guard := newDuplicateGuard(clock.Now)

	if err := guard.check("example", "gg"); err != nil {
		t.Fatalf("first check returned %v, want nil", err)
	}
	guard.commit("example", "gg")
	if err := guard.check("example", "gg"); !errors.Is(err, twitch.ErrDuplicateMessage) {
		t.Fatalf("error = %v, want ErrDuplicateMessage", err)
	}
	// A different channel is not a duplicate.
	if err := guard.check("other", "gg"); err != nil {
		t.Fatalf("same text in another channel returned %v, want nil", err)
	}
	// Neither is the same text once Twitch has forgotten it.
	clock.add(duplicateWindow + time.Second)
	if err := guard.check("example", "gg"); err != nil {
		t.Fatalf("repeat after the duplicate window returned %v, want nil", err)
	}
}

// TestDuplicateGuardCheckRecordsNothing pins the NET-004 split: only commit
// records, so a send that fails after check can be retried.
func TestDuplicateGuardCheckRecordsNothing(t *testing.T) {
	guard := newDuplicateGuard(nil)

	for range 2 {
		if err := guard.check("example", "gg"); err != nil {
			t.Fatalf("check without commit returned %v, want nil", err)
		}
	}
}

func TestDuplicateGuardAllowsDistinctMessages(t *testing.T) {
	clock := &stepClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	guard := newDuplicateGuard(clock.Now)
	for _, text := range []string{"gg", "wp", "nice play", "gg"} {
		clock.add(duplicateWindow + time.Second)
		if err := guard.check("example", text); err != nil {
			t.Fatalf("send %q returned %v, want nil", text, err)
		}
		guard.commit("example", text)
	}
}

func TestDuplicateGuardIsSafeForConcurrentUse(t *testing.T) {
	guard := newDuplicateGuard(time.Now)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			text := fmt.Sprintf("a%d", i)
			_ = guard.check("example", text)
			guard.commit("example", text)
		}
	}()
	for i := range 100 {
		text := fmt.Sprintf("b%d", i)
		_ = guard.check("other", text)
		guard.commit("other", text)
	}
	<-done
}
