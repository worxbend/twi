package history

import (
	"time"
)

// Capture is one recorder session interval for one channel. Healthy means
// the interval is open and its heartbeat is at most 15 seconds old.
type Capture struct {
	Channel   string
	Session   string
	Transport string
	Started   time.Time
	Ended     *time.Time
	Heartbeat time.Time
	Clean     bool
	Healthy   bool
}

// StoreStatus describes the store files, policy, sequence water marks and
// the newest captures and gaps. automation.HistoryStatus publishes it.
type StoreStatus struct {
	DatabaseSchema    int
	Path              string
	PrivateFiles      bool
	Bytes             int64
	RetentionAge      string
	MaxBytes          int64
	UUID              string
	HighWater         int64
	LowWater          int64
	CapturesTruncated bool
	GapsTruncated     bool
	Captures          []Capture
	Gaps              []Gap
}
