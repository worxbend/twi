package capture

import (
	"context"
	"math"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

// writer is the capture state the run goroutine owns. It applies the ADR
// 0008 addendum: coverage is the capture interval, and gap rows name only
// ready channels.
type writer struct {
	store       history.CaptureWriter
	session     string
	transport   automation.Transport
	maintenance *Maintenance
	selected    map[string]bool
	ready       map[string]bool // channels with an open capture interval
	pending     []automation.Record
	// inflight is the batch a commit goroutine stores while pending fills.
	// A failed batch stays here for failureGaps.
	inflight     []automation.Record
	committing   bool
	cancelCommit context.CancelFunc
	committed    chan error // the in-flight commit's result
	lastDurable  time.Time
}

func newWriter(store history.CaptureWriter, transport automation.Transport, selected map[string]bool, opts Options) *writer {
	return &writer{
		store:       store,
		session:     newSessionID(opts.SessionPrefix),
		transport:   transport,
		maintenance: opts.Maintenance,
		selected:    selected,
		ready:       map[string]bool{},
		pending:     make([]automation.Record, 0, BatchSize),
		inflight:    make([]automation.Record, 0, BatchSize),
		committed:   make(chan error, 1),
		lastDurable: time.Now().UTC(),
	}
}

// loop applies commands and timed work until ctx ends or a write fails. A
// failure returns with no commit in flight: every store call settles first.
// Commands and record commits run without ctx's cancellation: a command cut
// short by Close would be lost, and an interrupted commit would read as a
// storage failure. Close waits for both through the drain.
func (w *writer) loop(ctx context.Context, queue <-chan command) error {
	commands := context.WithoutCancel(ctx)
	flush := time.NewTicker(FlushInterval)
	defer flush.Stop()
	heartbeat := time.NewTicker(history.HeartbeatInterval)
	defer heartbeat.Stop()
	var maintain <-chan time.Time
	if w.maintenance != nil {
		ticker := time.NewTicker(w.maintenance.Interval)
		defer ticker.Stop()
		maintain = ticker.C
	}
	for {
		var err error
		select {
		case <-ctx.Done():
			return nil
		case cmd := <-queue:
			err = cmd(commands, w)
		case err = <-w.committed:
			err = w.settled(err)
		case <-flush.C:
			if !w.committing {
				err = w.startCommit(commands)
			}
		case <-heartbeat.C:
			var at time.Time
			if at, err = w.storeHandedOver(commands, queue); err == nil {
				err = w.store.Heartbeat(ctx, w.session, at)
			}
		case <-maintain:
			if err = w.settle(commands); err == nil {
				_, err = w.maintenance.Store.Prune(ctx, w.maintenance.Retention, false)
			}
		}
		if err != nil {
			return err
		}
	}
}

// drain applies the commands still queued, then flushes.
func (w *writer) drain(ctx context.Context, queue <-chan command) error {
	for {
		select {
		case cmd := <-queue:
			if err := cmd(ctx, w); err != nil {
				return err
			}
		default:
			return w.flush(ctx)
		}
	}
}

func (w *writer) observe(ctx context.Context, e chatservice.Event) error {
	switch e.Kind {
	case chatservice.EventReady:
		return w.markReady(ctx, e.Channel, e.At)
	case chatservice.EventGap:
		return w.gap(ctx, e)
	case chatservice.EventFailed:
		return w.end(ctx, e.At)
	case chatservice.EventReceived:
		return w.received(ctx, e)
	}
	return nil
}

// received batches the event's record, and treats a room state as ready: a
// channel joined again at runtime gets no second EventReady.
func (w *writer) received(ctx context.Context, e chatservice.Event) error {
	if rec, ok := fromtwitch.Record(e.Twitch, e.At, w.transport); ok && w.captures(rec.Channel.Login) {
		w.pending = append(w.pending, rec)
		if len(w.pending) >= BatchSize {
			if err := w.startCommit(ctx); err != nil {
				return err
			}
		}
	}
	if kind := e.Twitch.Kind; kind == twitch.EventRoomState || kind == twitch.EventChannelReady {
		return w.markReady(ctx, e.Twitch.RoomState.Channel, e.At)
	}
	return nil
}

func (w *writer) captures(channel string) bool {
	return w.selected[channel]
}

// markReady opens channel's coverage once the transport has joined it.
func (w *writer) markReady(ctx context.Context, channel string, at time.Time) error {
	channel = twitch.ChannelKey(channel)
	if !w.captures(channel) || w.ready[channel] {
		return nil
	}
	if err := w.settle(ctx); err != nil {
		return err
	}
	if err := w.store.BeginCapture(ctx, channel, w.session, w.transport, orNow(at)); err != nil {
		return err
	}
	w.ready[channel] = true
	return nil
}

// gap stores what came before it, then records the loss.
func (w *writer) gap(ctx context.Context, e chatservice.Event) error {
	if err := w.flush(ctx); err != nil {
		return err
	}
	if e.Gap.InvalidatesReadiness() {
		return w.transportLoss(ctx, e)
	}
	return w.overflow(ctx, e)
}

// overflow applies addendum rule 3: coverage continues, each ready channel
// gets a gap, and the count is attached only when exactly one channel is
// ready, because an aggregate count belongs to none of several channels.
func (w *writer) overflow(ctx context.Context, e chatservice.Event) error {
	if e.Since.IsZero() || e.At.IsZero() || e.At.Before(e.Since) || e.Lost > math.MaxInt64 {
		return ErrInvalidLoss
	}
	for channel := range w.ready {
		gap := history.Gap{Channel: channel, Start: e.Since, End: e.At.Add(time.Nanosecond), Cause: string(e.Gap)}
		if len(w.ready) == 1 && e.Lost > 0 {
			gap.Lost = new(int64(e.Lost))
		}
		if err := w.store.AddGap(ctx, gap); err != nil {
			return err
		}
	}
	return nil
}

// transportLoss applies addendum rule 4: one gap with the reason per ready
// channel, then coverage ends unclean until the next ready event.
func (w *writer) transportLoss(ctx context.Context, e chatservice.Event) error {
	at := orNow(e.At)
	start := e.Since
	if start.IsZero() {
		start = at
	}
	for channel := range w.ready {
		if err := w.store.AddGap(ctx, history.Gap{Channel: channel, Start: start, End: at.Add(time.Nanosecond), Cause: string(e.Gap)}); err != nil {
			return err
		}
	}
	return w.end(ctx, at)
}

// end stores what it holds, then closes every open interval unclean.
func (w *writer) end(ctx context.Context, at time.Time) error {
	if err := w.flush(ctx); err != nil {
		return err
	}
	if err := w.store.EndCapture(ctx, w.session, orNow(at), false); err != nil {
		return err
	}
	clear(w.ready)
	return nil
}

func (w *writer) part(ctx context.Context, channel string, at time.Time) error {
	channel = twitch.ChannelKey(channel)
	if !w.selected[channel] {
		return nil
	}
	delete(w.selected, channel)
	if !w.ready[channel] {
		return nil
	}
	if err := w.flush(ctx); err != nil {
		return err
	}
	if err := w.store.EndChannelCapture(ctx, channel, w.session, orNow(at), false); err != nil {
		return err
	}
	delete(w.ready, channel)
	return nil
}

func (w *writer) join(channel string) {
	ch, err := twitch.ParseChannel(channel)
	if err != nil {
		return
	}
	key := ch.String()
	if w.selected[key] || len(w.selected) >= channelLimit(w.transport) {
		return
	}
	w.selected[key] = true
}

// storeHandedOver makes every record handed over before it started durable:
// it applies the commands already queued, then flushes. It returns when it
// started, the time a heartbeat may claim (ADR 0008): a follow that waits
// for a heartbeat past its until relies on it to miss no record received
// before the until. It applies only what was queued, so a busy queue cannot
// hold the heartbeat back.
func (w *writer) storeHandedOver(ctx context.Context, queue <-chan command) (time.Time, error) {
	at := time.Now().UTC()
	for range len(queue) {
		if err := (<-queue)(ctx, w); err != nil {
			return at, err
		}
	}
	return at, w.flush(ctx)
}

// flush makes every batched record durable before it returns.
func (w *writer) flush(ctx context.Context) error {
	if err := w.settle(ctx); err != nil {
		return err
	}
	if len(w.pending) == 0 {
		return nil
	}
	if _, err := w.store.AppendBatch(ctx, w.pending); err != nil {
		return err
	}
	clear(w.pending)
	w.pending = w.pending[:0]
	w.lastDurable = time.Now().UTC()
	return nil
}

// startCommit hands pending to a commit goroutine and keeps batching into
// the other buffer, so a slow commit no longer stops the queue from
// draining. It waits for the commit before it: one batch is in flight at a
// time, memory stays at two batches, and records commit in order.
func (w *writer) startCommit(ctx context.Context) error {
	if err := w.settle(ctx); err != nil {
		return err
	}
	if len(w.pending) == 0 {
		return nil
	}
	w.pending, w.inflight = w.inflight, w.pending
	commitCtx, cancelCommit := context.WithCancel(context.WithoutCancel(ctx))
	w.committing = true
	w.cancelCommit = cancelCommit
	go func(batch []automation.Record) {
		_, err := w.store.AppendBatch(commitCtx, batch)
		w.committed <- err
	}(w.inflight)
	return nil
}

// settle waits for the in-flight commit. Every other store call goes
// through it first, so store calls never overlap and keep event order.
// When ctx expires (such as ShutdownBudget during Close), the in-flight
// commit is cancelled so shutdown does not block indefinitely.
func (w *writer) settle(ctx context.Context) error {
	if !w.committing {
		return nil
	}
	stop := context.AfterFunc(ctx, w.cancelCommit)
	err := <-w.committed
	stop()
	return w.settled(err)
}

// settled takes the in-flight commit's result.
func (w *writer) settled(err error) error {
	w.committing = false
	if w.cancelCommit != nil {
		w.cancelCommit()
		w.cancelCommit = nil
	}
	if err != nil {
		return err
	}
	clear(w.inflight)
	w.inflight = w.inflight[:0]
	w.lastDurable = time.Now().UTC()
	return nil
}

// failureGaps applies addendum rule 5: one gap per ready channel from the
// earliest moment anything may have been lost to 1ns after ended.
func (w *writer) failureGaps(ctx context.Context, cause string, failedAt, ended time.Time) error {
	start := earliestReceivedAt(w.lastDurable, w.inflight)
	start = earliestReceivedAt(start, w.pending)
	if !failedAt.IsZero() && failedAt.Before(start) {
		start = failedAt
	}
	for channel := range w.ready {
		if err := w.store.AddGap(ctx, history.Gap{Channel: channel, Start: start, End: ended.Add(time.Nanosecond), Cause: cause}); err != nil {
			return err
		}
	}
	return nil
}

func earliestReceivedAt(start time.Time, records []automation.Record) time.Time {
	for i := range records {
		if at := records[i].ReceivedAt; !at.IsZero() && at.Before(start) {
			start = at
		}
	}
	return start
}

func orNow(at time.Time) time.Time {
	if at.IsZero() {
		return time.Now().UTC()
	}
	return at
}
