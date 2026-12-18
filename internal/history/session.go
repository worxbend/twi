package history

import (
	"context"
	"strings"
	"time"
)

// TUISessionPrefix starts the capture session id of `twi chat
// --record-history`; a `twi record` session id has no prefix.
const TUISessionPrefix = "tui-"

// MaxSessions is the most sessions one SessionQuery lists.
const MaxSessions = 1000

// SessionReader lists the recorder sessions a store's capture intervals
// describe. It reads only: a session is a view over its intervals, not a
// stored row (ADR 0008).
type SessionReader interface {
	// Sessions lists q's sessions, newest first.
	Sessions(ctx context.Context, q SessionQuery) ([]Session, error)
}

// SessionQuery selects sessions: those that captured any of Channels (every
// session when empty) and were still capturing at or after Since (any time
// when zero), at most Limit of them, 1 to MaxSessions.
type SessionQuery struct {
	Channels []string
	Since    time.Time
	Limit    int
}

// Session is one recorder session: the capture intervals that share its id.
// Ended is nil while an interval is open. Clean means every interval ended
// in an orderly stop; Healthy means an open interval's heartbeat is fresh.
// automation.HistorySession publishes it.
type Session struct {
	ID        string
	Transport string
	Started   time.Time
	Ended     *time.Time
	Clean     bool
	Healthy   bool
	Channels  []SessionChannel
}

// Origin is the command that recorded s: "tui" or "record".
func (s Session) Origin() string {
	if strings.HasPrefix(s.ID, TUISessionPrefix) {
		return "tui"
	}
	return "record"
}

// SessionChannel is one channel of a session. A part and rejoin gives it
// several intervals. Messages counts the visible messages it received within
// them. Partial means retention removed records from its first interval.
type SessionChannel struct {
	Channel   string
	Intervals []SessionInterval
	Messages  int64
	Partial   bool
}

// SessionInterval is one capture interval of a session's channel; Ended is
// nil while it is open.
type SessionInterval struct {
	Started time.Time
	Ended   *time.Time
	Clean   bool
}
