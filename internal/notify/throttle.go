package notify

import "time"

// Throttle lets one notification per key through each window and counts the
// events it holds back. A burst, such as a gift bomb's dozens of gift
// subscriptions, becomes one notification at once and one summary when the
// window closes, instead of one OS notification process per event.
//
// It keeps no timer: the caller schedules Flush when Admit asks it to. It is
// not safe for concurrent use.
type Throttle struct {
	window  time.Duration
	now     func() time.Time
	last    map[string]time.Time
	pending map[string]int
}

// Admission is Throttle's answer for one event.
type Admission struct {
	// Count is how many events to notify about now: this one plus any held
	// back before it. Zero means this event is held back.
	Count int
	// FlushAfter is set on the first event held back in a window: the caller
	// calls Flush for the key once it has passed.
	FlushAfter time.Duration
}

// NewThrottle returns a Throttle that admits one event per key per window,
// reading the time from now.
func NewThrottle(window time.Duration, now func() time.Time) *Throttle {
	return &Throttle{
		window:  window,
		now:     now,
		last:    make(map[string]time.Time),
		pending: make(map[string]int),
	}
}

// Admit records one event for key.
func (t *Throttle) Admit(key string) Admission {
	now := t.now()
	last, seen := t.last[key]
	if elapsed := now.Sub(last); seen && elapsed < t.window {
		t.pending[key]++
		if t.pending[key] == 1 {
			return Admission{FlushAfter: t.window - elapsed}
		}
		return Admission{}
	}
	t.last[key] = now
	count := 1 + t.pending[key]
	delete(t.pending, key)
	return Admission{Count: count}
}

// Flush returns how many events are held back for key and starts a new
// window for the notification that reports them. It returns zero, and
// changes nothing, when none are held.
func (t *Throttle) Flush(key string) int {
	count := t.pending[key]
	if count == 0 {
		return 0
	}
	delete(t.pending, key)
	t.last[key] = t.now()
	return count
}
