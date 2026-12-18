package chatservice

import (
	"context"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// runState is the mutable state of one Service.run loop. Only the run
// goroutine touches it. session, client and upstream always describe the
// current transport; reconnect replaces all three together.
type runState struct {
	output          chan Event
	channels        []twitch.Channel
	session         *Session
	client          Reader
	upstream        <-chan twitch.Event
	ready           map[string]bool
	excluded        map[string]bool
	initialDeadline time.Time
	initialComplete bool
	observed        bool
	retries         int
	deadline        *time.Timer
	loss            lossCounter
	malformed       malformedCounter
}

func newRunState(session *Session, upstream <-chan twitch.Event, output chan Event, channels []twitch.Channel) *runState {
	return &runState{
		output:   output,
		channels: channels,
		session:  session,
		client:   session.Reader,
		upstream: upstream,
		ready:    make(map[string]bool),
		excluded: make(map[string]bool),
	}
}

// emit delivers e unless ctx ends first. False means the run must stop.
func (st *runState) emit(ctx context.Context, e Event) bool {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	select {
	case st.output <- e:
		return true
	case <-ctx.Done():
		return false
	}
}

// startDeadline arms the initial readiness deadline. An empty selection has
// nothing to wait for, so its deadline is stopped at once.
func (st *runState) startDeadline(initialTimeout time.Duration) {
	st.initialDeadline = time.Now().Add(initialTimeout)
	st.initialComplete = len(st.channels) == 0
	st.deadline = time.NewTimer(initialTimeout)
	if st.initialComplete {
		st.deadline.Stop()
	}
}

// reportUnavailable excludes the channels the reader could not resolve.
func (st *runState) reportUnavailable(ctx context.Context) bool {
	if selection, ok := st.client.(UnavailableReporter); ok {
		for _, channel := range selection.UnavailableChannels() {
			channel = twitch.ChannelKey(channel)
			if !st.excluded[channel] {
				st.excluded[channel] = true
				if !st.emit(ctx, Event{Kind: EventUnavailable, Channel: channel, Reason: "channel identity unavailable"}) {
					return false
				}
			}
		}
	}
	return true
}

// excludeUnready excludes every selected channel that is neither ready nor
// already excluded when the readiness deadline passes.
func (st *runState) excludeUnready(ctx context.Context) bool {
	for _, channel := range st.channels {
		login := channel.String()
		if !st.ready[login] && !st.excluded[login] {
			st.excluded[login] = true
			if !st.emit(ctx, Event{Kind: EventUnavailable, Channel: login, Reason: "channel readiness timed out"}) {
				return false
			}
		}
	}
	return true
}

// unready returns, sorted, the selected channels that are neither ready nor
// excluded.
func (st *runState) unready() []string {
	var logins []string
	for _, channel := range st.channels {
		if login := channel.String(); !st.ready[login] && !st.excluded[login] {
			logins = append(logins, login)
		}
	}
	slices.Sort(logins)
	return logins
}

// markReady records readiness for a selected channel and completes startup
// once every selected channel is ready or excluded.
func (st *runState) markReady(ctx context.Context, roomChannel string) bool {
	channel := twitch.ChannelKey(roomChannel)
	for _, wanted := range st.channels {
		if wanted.String() == channel && !st.ready[channel] && !st.excluded[channel] {
			st.ready[channel] = true
			st.observed = true
			if !st.emit(ctx, Event{Kind: EventReady, Channel: channel}) {
				return false
			}
		}
	}
	if len(st.ready)+len(st.excluded) == len(st.channels) {
		st.initialComplete = true
		st.retries = 0
		st.deadline.Stop()
	}
	return true
}

// reportCounters reports what the reader dropped, then what it skipped as
// malformed, since the last check. False means the run must stop.
func (st *runState) reportCounters(ctx context.Context) bool {
	return st.reportLoss(ctx) && st.reportMalformed(ctx)
}

// reportLoss emits an overflow gap when the reader dropped events since the
// last check.
func (st *runState) reportLoss(ctx context.Context) bool {
	if gap, lost := st.loss.check(st.client); lost {
		return st.emit(ctx, gap)
	}
	return true
}

// lossCounter tracks a reader's cumulative drop count between checks.
type lossCounter struct {
	previous  uint64
	lastCheck time.Time
}

func newLossCounter() lossCounter { return lossCounter{lastCheck: time.Now().UTC()} }

// check reads client's drop counter. It returns the overflow gap covering the
// window since the previous check, and false when nothing was lost.
func (l *lossCounter) check(client Reader) (Event, bool) {
	if counter, ok := client.(twitch.EventDropCounter); ok {
		n := counter.DroppedEvents()
		checkedAt := time.Now().UTC()
		since := l.lastCheck
		l.lastCheck = checkedAt
		if n > l.previous {
			loss := n - l.previous
			l.previous = n
			return Event{Kind: EventGap, Gap: GapUpstreamOverflow, Lost: loss, At: checkedAt, Since: since}, true
		}
	}
	return Event{}, false
}

// reportMalformed emits EventMalformed when the reader skipped notifications
// since the last check.
func (st *runState) reportMalformed(ctx context.Context) bool {
	if skipped := st.malformed.check(st.client); skipped > 0 {
		return st.emit(ctx, Event{Kind: EventMalformed, Skipped: skipped})
	}
	return true
}

// malformedCounter tracks a reader's cumulative skipped-notification count
// between checks. A replacement reader counts from zero, so adopt resets it.
type malformedCounter struct{ previous uint64 }

// check returns how many notifications client skipped since the previous
// check, or zero when client cannot report them.
func (m *malformedCounter) check(client Reader) uint64 {
	reporter, ok := client.(MalformedReporter)
	if !ok {
		return 0
	}
	total := reporter.MalformedNotifications()
	if total <= m.previous {
		return 0
	}
	skipped := total - m.previous
	m.previous = total
	return skipped
}
