package sendquota

import (
	"errors"
	"time"
)

var ErrLimited = errors.New("local Twitch send quota exhausted")

// LimitReason says which limit refused a send permit. The zero value is not
// a reason.
type LimitReason int

const (
	// AccountWindow is the account's shared 30-second window: 20 permits for
	// a normal sender, 100 for a privileged one.
	AccountWindow LimitReason = iota + 1
	// ChannelPace is the gap between sends to one channel: one second for a
	// normal sender, or a caller's longer explicit interval.
	ChannelPace
)

func (r LimitReason) String() string {
	switch r {
	case AccountWindow:
		return "account 30-second window"
	case ChannelPace:
		return "per-channel pace"
	default:
		return "unknown limit"
	}
}

// LimitError reports a FailFast send permit refused by Reason, which frees
// after RetryAfter. It matches ErrLimited.
type LimitError struct {
	Reason     LimitReason
	RetryAfter time.Duration
}

func (e *LimitError) Error() string { return ErrLimited.Error() + ": " + e.Detail() }

// Is reports whether target is ErrLimited.
func (e *LimitError) Is(target error) bool { return target == ErrLimited }

// Detail names the limit and the wait, rounded up to whole seconds, for a
// caller that words the refusal itself.
func (e *LimitError) Detail() string {
	return e.Reason.String() + "; retry in " + ceilSecond(e.RetryAfter).String()
}

// ceilSecond rounds d up to a whole number of seconds, at least one.
func ceilSecond(d time.Duration) time.Duration {
	whole := d.Truncate(time.Second)
	if whole < d {
		whole += time.Second
	}
	return max(whole, time.Second)
}
