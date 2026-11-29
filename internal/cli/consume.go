package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/output"
	"io"
	"syscall"
	"time"
)

func (r *runner) runConsume(ctx context.Context, in invocation) exitCode {
	start := time.Now()
	stdout, stderr := in.stdout, in.stderr
	o, err := parseConsume(in.args, stdout, stderr)
	if err != nil {
		if !errors.Is(err, errHelp) {
			dataDiagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		}
		return parseExit(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if o.duration > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, o.duration)
		defer stop()
	}
	stdout, stderr = dataStreams(ctx, stdout, stderr)
	if o.historical {
		return r.consumeHistory(ctx, o, start, stdout, stderr)
	}
	service, err := r.openReader(ctx, o.readerRequest(o.transport, o.allowPartial))
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return exitOK
		}
		code := classifyDataError(err)
		dataDiagnostic(stderr, o.dataOptions, "connection_failed", err)
		return code
	}
	events, err := service.Run(ctx)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return exitOK
	}
	if err != nil {
		dataDiagnostic(stderr, o.dataOptions, "connection_failed", err)
		return classifyDataError(err)
	}
	return consumeLive(ctx, o, events, stdout, stderr)
}
func consumeLive(ctx context.Context, o consumeOptions, events <-chan chatservice.Event, stdout, stderr io.Writer) exitCode {
	ready := map[string]bool{}
	excluded := map[string]bool{}
	selected := make(map[string]bool, len(o.channels))
	for _, ch := range o.channels {
		selected[ch] = true
	}
	wanted := len(o.channels)
	pending := []automation.Record{}
	emitted := 0
	var idle *time.Timer
	var idleC <-chan time.Time
	defer func() {
		if idle != nil {
			idle.Stop()
		}
	}()
	emit := func(r automation.Record) (exitCode, bool) {
		if !o.eventsAll() && r.Type != automation.RecordTypeMessage {
			return exitOK, false
		}
		if err := output.Write(stdout, r, o.format, o.textOnly); err != nil {
			if ctx.Err() != nil {
				return exitOK, true
			}
			if errors.Is(err, syscall.EPIPE) {
				return exitOK, true
			}
			dataDiagnostic(stderr, o.dataOptions, "output_failed", err)
			return exitLocalIO, true
		}
		emitted++
		if idle != nil {
			idle.Reset(o.idle)
		}
		return exitOK, o.count > 0 && emitted >= o.count
	}
	flush := func() (exitCode, bool) {
		if len(ready) < wanted {
			return exitOK, false
		}

		if o.idle > 0 && idle == nil {
			idle = time.NewTimer(o.idle)
			idleC = idle.C
		}
		for _, r := range pending {
			if code, done := emit(r); done {
				return code, true
			}
		}
		pending = nil

		return exitOK, false
	}

	for {
		select {
		case <-ctx.Done():
			return exitOK
		case <-idleC:
			return exitOK
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return exitOK
				}
				dataDiagnostic(stderr, o.dataOptions, "connection_failed", errors.New("reader stopped"))
				return exitUnavailable
			}
			switch e.Kind {
			case chatservice.EventFailed:
				if ctx.Err() != nil {
					return exitOK
				}
				dataDiagnostic(stderr, o.dataOptions, "channel_unavailable", e.Err)
				return classifyDataError(e.Err)
			case chatservice.EventGap:
				if isAuthDataError(e.Err) {
					dataDiagnostic(stderr, o.dataOptions, "auth_failed", e.Err)
					return exitAuth
				}
				dataDiagnostic(stderr, o.dataOptions, "capture_gap", errors.New(string(e.Gap)))
				// Validation failures carry their terminal auth/network class in the next event.
				if e.Gap == chatservice.GapAuthorizationFailed {
					continue
				}
				if !o.allowPartial {
					return exitCoverage
				}
				if e.Gap.InvalidatesReadiness() {
					clear(ready)
				}
			case chatservice.EventUnavailable:
				if !excluded[e.Channel] {
					excluded[e.Channel] = true
					wanted--
					delete(ready, e.Channel)
				}
				dataDiagnostic(stderr, o.dataOptions, "channel_unavailable", fmt.Errorf("#%s excluded: %s", e.Channel, e.Reason))
				filtered := pending[:0]
				for _, r := range pending {
					if !excluded[r.Channel.Login] {
						filtered = append(filtered, r)
					}
				}
				pending = filtered
				if code, done := flush(); done {
					return code
				}
			case chatservice.EventReady:
				if excluded[e.Channel] {
					continue
				}
				ready[e.Channel] = true
				if code, done := flush(); done {
					return code
				}
			case chatservice.EventReceived:
				r, ok := fromtwitch.Record(e.Twitch, e.At, o.transport)
				if !ok {
					continue
				}
				if !selected[r.Channel.Login] || excluded[r.Channel.Login] {
					continue
				}
				if len(ready) < wanted {
					if len(pending) >= liveStartupBufferLimit {
						dataDiagnostic(stderr, o.dataOptions, "capture_gap", errors.New("startup buffer full"))
						if !o.allowPartial {
							return exitCoverage
						}
						continue
					}
					pending = append(pending, r)
					continue
				}
				if code, done := emit(r); done {
					return code
				}
			}
		}
	}
}
func (o consumeOptions) eventsAll() bool { return o.events == "all" }
