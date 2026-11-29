package history

import "time"

// Gap is a span of one channel's chat that a recorder knows it missed.
type Gap struct {
	Channel string
	Start   time.Time
	End     time.Time
	Cause   string
	Lost    *int64
}
