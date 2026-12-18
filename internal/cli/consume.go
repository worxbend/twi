package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/output"
)

func (r *runner) runConsume(ctx context.Context, in invocation) exitCode {
	start := time.Now()
	stdout, stderr := in.stdout, in.stderr
	o, err := parseConsume(in.args, stdout, stderr)
	if err != nil {
		if !errors.Is(err, parse.ErrHelp) && !errors.Is(err, parse.ErrUsage) {
			dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		}
		return parse.Exit(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if o.duration > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, o.duration)
		defer stop()
	}
	stdout, stderr = dataflags.Streams(ctx, stdout, stderr)
	if o.historical {
		return r.consumeHistory(ctx, o, start, stdout, stderr)
	}
	service, err := r.openReader(ctx, readerRequest(o.dataOptions, o.transport, o.allowPartial))
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return exitOK
		}
		code := classifyDataError(err)
		dataflags.Diagnostic(stderr, o.dataOptions, "connection_failed", err)
		return code
	}
	events, err := service.Run(ctx)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return exitOK
	}
	if err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "connection_failed", err)
		return classifyDataError(err)
	}
	defer drainChatService(cancel, events)
	return consumeLive(ctx, o, events, stdout, stderr)
}

// drainChatService cancels the reader's context and drains its event channel
// so chatservice.Service.run closes its transport and channel lease before
// the command returns.
func drainChatService(cancel context.CancelFunc, events <-chan chatservice.Event) {
	cancel()
	for range events {
	}
}

type liveConsumer struct {
	o        consumeOptions
	stdout   io.Writer
	stderr   io.Writer
	ready    map[string]bool
	excluded map[string]bool
	selected map[string]bool
	wanted   int
	pending  []automation.Record
	emitted  int
	idle     *time.Timer
	idleC    <-chan time.Time
}

func newLiveConsumer(o consumeOptions, stdout, stderr io.Writer) *liveConsumer {
	selected := make(map[string]bool, len(o.Channels))
	for _, ch := range o.Channels {
		selected[ch] = true
	}
	return &liveConsumer{
		o:        o,
		stdout:   stdout,
		stderr:   stderr,
		ready:    map[string]bool{},
		excluded: map[string]bool{},
		selected: selected,
		wanted:   len(o.Channels),
	}
}

func (c *liveConsumer) stop() {
	if c.idle != nil {
		c.idle.Stop()
	}
}

func (c *liveConsumer) emit(ctx context.Context, r automation.Record) (exitCode, bool) {
	if !c.o.eventsAll() && r.Type != automation.RecordTypeMessage {
		return exitOK, false
	}
	if err := output.Write(c.stdout, r, c.o.Format, c.o.textOnly); err != nil {
		if ctx.Err() != nil || errors.Is(err, syscall.EPIPE) {
			return exitOK, true
		}
		dataflags.Diagnostic(c.stderr, c.o.dataOptions, "output_failed", err)
		return exitLocalIO, true
	}
	c.emitted++
	if c.idle != nil {
		c.idle.Reset(c.o.idle)
	}
	return exitOK, c.o.count > 0 && c.emitted >= c.o.count
}

func (c *liveConsumer) flush(ctx context.Context) (exitCode, bool) {
	if len(c.ready) < c.wanted {
		return exitOK, false
	}
	if c.o.idle > 0 && c.idle == nil {
		c.idle = time.NewTimer(c.o.idle)
		c.idleC = c.idle.C
	}
	for _, r := range c.pending {
		if code, done := c.emit(ctx, r); done {
			return code, true
		}
	}
	c.pending = nil
	return exitOK, false
}

func (c *liveConsumer) handleEvent(ctx context.Context, e chatservice.Event) (exitCode, bool) {
	switch e.Kind {
	case chatservice.EventFailed:
		if ctx.Err() != nil {
			return exitOK, true
		}
		dataflags.Diagnostic(c.stderr, c.o.dataOptions, "channel_unavailable", e.Err)
		return classifyDataError(e.Err), true
	case chatservice.EventGap:
		return c.onGap(e)
	case chatservice.EventUnavailable:
		return c.onUnavailable(ctx, e)
	case chatservice.EventReady:
		if c.excluded[e.Channel] {
			return exitOK, false
		}
		c.ready[e.Channel] = true
		return c.flush(ctx)
	case chatservice.EventReceived:
		return c.onReceived(ctx, e)
	default:
		return exitOK, false
	}
}

func (c *liveConsumer) onGap(e chatservice.Event) (exitCode, bool) {
	if isAuthDataError(e.Err) {
		dataflags.Diagnostic(c.stderr, c.o.dataOptions, "auth_failed", e.Err)
		return exitAuth, true
	}
	dataflags.Diagnostic(c.stderr, c.o.dataOptions, "capture_gap", errors.New(string(e.Gap)))
	// A validation gap that is not an auth failure, such as a refresh the
	// credential store could not save, carries its terminal class in the next event.
	if e.Gap == chatservice.GapAuthorizationFailed {
		return exitOK, false
	}
	if !c.o.allowPartial {
		return exitCoverage, true
	}
	if e.Gap.InvalidatesReadiness() {
		clear(c.ready)
	}
	return exitOK, false
}

func (c *liveConsumer) onUnavailable(ctx context.Context, e chatservice.Event) (exitCode, bool) {
	if !c.excluded[e.Channel] {
		c.excluded[e.Channel] = true
		c.wanted--
		delete(c.ready, e.Channel)
	}
	dataflags.Diagnostic(c.stderr, c.o.dataOptions, "channel_unavailable", fmt.Errorf("#%s excluded: %s", e.Channel, e.Reason))
	filtered := c.pending[:0]
	for _, r := range c.pending {
		if !c.excluded[r.Channel.Login] {
			filtered = append(filtered, r)
		}
	}
	c.pending = filtered
	return c.flush(ctx)
}

func (c *liveConsumer) onReceived(ctx context.Context, e chatservice.Event) (exitCode, bool) {
	r, ok := fromtwitch.Record(e.Twitch, e.At, c.o.transport)
	if !ok || !c.selected[r.Channel.Login] || c.excluded[r.Channel.Login] {
		return exitOK, false
	}
	if len(c.ready) < c.wanted {
		if len(c.pending) >= liveStartupBufferLimit {
			dataflags.Diagnostic(c.stderr, c.o.dataOptions, "capture_gap", errors.New("startup buffer full"))
			if !c.o.allowPartial {
				return exitCoverage, true
			}
			return exitOK, false
		}
		c.pending = append(c.pending, r)
		return exitOK, false
	}
	return c.emit(ctx, r)
}

func consumeLive(ctx context.Context, o consumeOptions, events <-chan chatservice.Event, stdout, stderr io.Writer) exitCode {
	c := newLiveConsumer(o, stdout, stderr)
	defer c.stop()
	for {
		select {
		case <-ctx.Done():
			return exitOK
		case <-c.idleC:
			return exitOK
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return exitOK
				}
				dataflags.Diagnostic(stderr, o.dataOptions, "connection_failed", errors.New("reader stopped"))
				return exitUnavailable
			}
			if code, done := c.handleEvent(ctx, e); done {
				return code
			}
		}
	}
}
func (o consumeOptions) eventsAll() bool { return o.events == "all" }
