package app

import (
	"context"

	"github.com/worxbend/twi/internal/debuglog"
)

// streamStatusPoll is the bookkeeping of the repeating stream-status poll.
type streamStatusPoll struct {
	// tickScheduled marks a poll tick already in flight, so only one is.
	tickScheduled bool
	// errorStreak counts consecutive failed polls, so only the first of a
	// streak is logged.
	errorStreak int
}

// onStreamStatusResolved applies one stream-status poll. Only the first
// failure of a consecutive streak is logged: the poll repeats every tick, so
// logging each one would flood the debug log with the same error until
// Twitch answers again.
func (m *shellModel) onStreamStatusResolved(msg streamStatusResolvedMsg) {
	if msg.err != nil {
		if m.streamStatus.errorStreak == 0 {
			m.debugLogger.Log(context.Background(), debugEventStreamStatusResolveFailed,
				debuglog.Err(debugKeyError, msg.err),
			)
		}
		m.streamStatus.errorStreak++
		return
	}
	m.streamStatus.errorStreak = 0
	m.applyStreamStatusResults(msg.results)
}
