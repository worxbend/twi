package chatservice

import (
	"context"
	"time"
)

// GapReason is the typed cause of an EventGap. The values are wire strings:
// recorders persist them as history gap causes and consumers print them in
// diagnostics, so they must never change.
type GapReason string

const (
	// GapUpstreamOverflow reports events the reader dropped while its
	// connection stayed up.
	GapUpstreamOverflow GapReason = "upstream_overflow"
	// GapAuthorizationFailed reports a failed periodic token validation. A
	// terminal EventFailed carrying the same error follows it.
	GapAuthorizationFailed GapReason = "authorization_failed"
	// GapDisconnected reports a lost transport, before a reconnect.
	GapDisconnected GapReason = "disconnected"
	// GapReconnecting reports a reconnect the server requested.
	GapReconnecting GapReason = "reconnecting"
)

// InvalidatesReadiness reports whether the gap ended capture coverage, so
// every channel must become ready again before capture resumes. Only an
// overflow keeps the connection, and with it channel readiness.
func (r GapReason) InvalidatesReadiness() bool { return r != GapUpstreamOverflow }

// observedGap reports a gap with reason, but only once capture was observed:
// before any readiness or chat traffic there is no coverage to interrupt. A
// zero at means now. False means the run must stop.
func (st *runState) observedGap(ctx context.Context, reason GapReason, at time.Time) bool {
	if !st.observed {
		return true
	}
	return st.emit(ctx, Event{Kind: EventGap, Gap: reason, At: at})
}
