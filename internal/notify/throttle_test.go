package notify

import (
	"testing"
	"time"
)

const testWindow = 5 * time.Second

type fakeClock struct {
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func TestThrottleAdmitsTheFirstEventOfAKey(t *testing.T) {
	throttle := NewThrottle(testWindow, newFakeClock().Now)

	if got, want := throttle.Admit("gift #chan"), (Admission{Count: 1}); got != want {
		t.Fatalf("Admit = %+v, want %+v", got, want)
	}
}

func TestThrottleHoldsABurstAndFlushesItsCount(t *testing.T) {
	clock := newFakeClock()
	throttle := NewThrottle(testWindow, clock.Now)
	throttle.Admit("gift #chan")

	clock.advance(time.Second)
	if got, want := throttle.Admit("gift #chan"), (Admission{FlushAfter: 4 * time.Second}); got != want {
		t.Fatalf("first held Admit = %+v, want %+v", got, want)
	}
	clock.advance(time.Second)
	if got, want := throttle.Admit("gift #chan"), (Admission{}); got != want {
		t.Fatalf("second held Admit = %+v, want %+v (flush already scheduled)", got, want)
	}

	clock.advance(3 * time.Second)
	if got, want := throttle.Flush("gift #chan"), 2; got != want {
		t.Fatalf("Flush = %d, want %d", got, want)
	}
	if got := throttle.Flush("gift #chan"); got != 0 {
		t.Fatalf("second Flush = %d, want 0", got)
	}
}

func TestThrottleFlushOpensANewWindow(t *testing.T) {
	clock := newFakeClock()
	throttle := NewThrottle(testWindow, clock.Now)
	throttle.Admit("gift #chan")
	clock.advance(time.Second)
	throttle.Admit("gift #chan")
	clock.advance(4 * time.Second)
	throttle.Flush("gift #chan")

	clock.advance(time.Second)
	if got, want := throttle.Admit("gift #chan"), (Admission{FlushAfter: 4 * time.Second}); got != want {
		t.Fatalf("Admit after flush = %+v, want %+v", got, want)
	}
}

func TestThrottleAdmitsAgainOnceTheWindowHasPassed(t *testing.T) {
	clock := newFakeClock()
	throttle := NewThrottle(testWindow, clock.Now)
	throttle.Admit("raid #chan")

	clock.advance(testWindow)
	if got, want := throttle.Admit("raid #chan"), (Admission{Count: 1}); got != want {
		t.Fatalf("Admit at window end = %+v, want %+v", got, want)
	}
}

func TestThrottleKeysAreIndependent(t *testing.T) {
	throttle := NewThrottle(testWindow, newFakeClock().Now)
	throttle.Admit("gift #alpha")

	if got, want := throttle.Admit("gift #beta"), (Admission{Count: 1}); got != want {
		t.Fatalf("Admit other channel = %+v, want %+v", got, want)
	}
	if got, want := throttle.Admit("raid #alpha"), (Admission{Count: 1}); got != want {
		t.Fatalf("Admit other kind = %+v, want %+v", got, want)
	}
}

// A flush that has not run yet when the window passes is folded into the
// next admitted event, so no held event goes uncounted.
func TestThrottleCountsUnflushedEventsInTheNextAdmission(t *testing.T) {
	clock := newFakeClock()
	throttle := NewThrottle(testWindow, clock.Now)
	throttle.Admit("gift #chan")
	clock.advance(time.Second)
	throttle.Admit("gift #chan")

	clock.advance(testWindow)
	if got, want := throttle.Admit("gift #chan"), (Admission{Count: 2}); got != want {
		t.Fatalf("Admit = %+v, want %+v", got, want)
	}
	if got := throttle.Flush("gift #chan"); got != 0 {
		t.Fatalf("late Flush = %d, want 0", got)
	}
}
