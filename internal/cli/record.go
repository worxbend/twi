package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
)

func parseByteBudget(s string) (int64, error) {
	for _, unit := range []struct {
		name string
		n    int64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"GB", 1000000000}, {"MB", 1000000}, {"KB", 1000}} {
		if strings.HasSuffix(s, unit.name) {
			n, e := strconv.ParseInt(strings.TrimSuffix(s, unit.name), 10, 64)
			if e != nil || n <= 0 || n > (1<<63-1)/unit.n {
				return 0, errors.New("invalid byte budget")
			}
			return n * unit.n, nil
		}
	}
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New("invalid byte budget")
	}
	return n, nil
}
func (r *runner) runRecord(ctx context.Context, args []string, stdout, stderr io.Writer) (result exitCode) {
	o := dataOptions{}
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addDataFlags(fs, &o, true)
	retention := fs.Duration("retention", history.DefaultRetentionAge, "retained age")
	budget := fs.String("max-bytes", defaultHistoryBudget, "target total store budget including WAL")
	transport := (*automation.Transport)(fs.String("transport", string(automation.TransportIRC), "irc or eventsub"))
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if err := validateDataOptions(&o); err != nil {
		dataDiagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	maxBytes, err := parseByteBudget(*budget)
	if err != nil || *retention <= 0 || len(o.channels) == 0 || len(o.channels) > twitch.MaxJoinedChannels || (*transport == automation.TransportEventSub && len(o.channels) > eventsub.MaxReadChannels) || fs.NArg() > 0 || (*transport != automation.TransportIRC && *transport != automation.TransportEventSub) {
		dataDiagnostic(stderr, o, "invalid_arguments", errors.New("explicit channels, valid transport, positive retention and byte budget required"))
		return exitUsage
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, stderr = dataStreams(ctx, stdout, stderr)
	service, err := r.recordReader(ctx, o, *transport)
	if err != nil {
		dataDiagnostic(stderr, o, "setup_failed", err)
		return classifyDataError(err)
	}
	events, err := service.Run(ctx)
	if err != nil {
		dataDiagnostic(stderr, o, "connection_failed", err)
		return classifyDataError(err)
	}
	store, err := history.OpenWriter(o.historyPath)
	if err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	defer store.Close()
	if _, err = store.Prune(ctx, history.Retention{Age: *retention, MaxBytes: maxBytes, Now: time.Now().UTC()}, false); err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	session := fmt.Sprintf("%d", time.Now().UnixNano())
	ready := map[string]bool{}
	selected := map[string]bool{}
	for _, channel := range o.channels {
		selected[channel] = true
	}
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := store.EndCapture(end, session, time.Now().UTC(), result == exitOK); err != nil && result == exitOK {
			dataDiagnostic(stderr, o, "storage_failed", err)
			result = exitLocalIO
		}
	}()
	heartbeat := time.NewTicker(history.HeartbeatInterval)
	defer heartbeat.Stop()
	maintenance := time.NewTicker(5 * time.Second)
	defer maintenance.Stop()
	pending := make([]automation.Record, 0, 100)
	lastDurable := time.Now().UTC()
	captureFailure := func(failure error) {
		bounded, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		since := lastDurable
		for _, rec := range pending {
			if !rec.ReceivedAt.IsZero() && rec.ReceivedAt.Before(since) {
				since = rec.ReceivedAt
			}
		}
		ended := time.Now().UTC().Add(time.Nanosecond)
		for channel := range ready {
			if gapErr := store.AddGap(bounded, history.Gap{Channel: channel, Start: since, End: ended, Cause: "recorder_storage_failure"}); gapErr != nil {
				dataDiagnostic(stderr, o, "capture_gap_failed", gapErr)
			}
		}
		dataDiagnostic(stderr, o, "storage_failed", failure)
	}
	flush := func(flushCtx context.Context) error {
		if len(pending) == 0 {
			return nil
		}
		if _, err := store.AppendBatch(flushCtx, pending); err != nil {
			return err
		}
		pending = pending[:0]
		lastDurable = time.Now().UTC()
		return nil
	}
	batchTimer := time.NewTicker(100 * time.Millisecond)
	defer batchTimer.Stop()
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := flush(end); err != nil {
			captureFailure(err)
			result = exitLocalIO
		}
	}()
	storageFail := func(err error) exitCode {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return exitOK
		}
		captureFailure(err)
		return exitLocalIO
	}
	for {
		select {
		case <-ctx.Done():
			return exitOK
		case <-batchTimer.C:
			if err = flush(ctx); err != nil {
				return storageFail(err)
			}
		case <-heartbeat.C:
			if err = store.Heartbeat(ctx, session, time.Now().UTC()); err != nil {
				return storageFail(err)
			}
		case <-maintenance.C:
			if _, err = store.Prune(ctx, history.Retention{Age: *retention, MaxBytes: maxBytes, Now: time.Now().UTC()}, false); err != nil {
				return storageFail(err)
			}
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return exitOK
				}
				dataDiagnostic(stderr, o, "connection_failed", errors.New("reader stopped"))
				return exitUnavailable
			}
			switch e.Kind {
			case chatservice.EventReady:
				if !ready[e.Channel] {
					if err = store.BeginCapture(ctx, e.Channel, session, *transport, e.At); err != nil {
						return storageFail(err)
					}
					ready[e.Channel] = true
				}
			case chatservice.EventFailed:
				if err = flush(ctx); err != nil {
					return storageFail(err)
				}
				dataDiagnostic(stderr, o, "connection_failed", e.Err)
				if isAuthDataError(e.Err) {
					return exitAuth
				}
				return exitUnavailable
			case chatservice.EventGap:
				if err = flush(ctx); err != nil {
					return storageFail(err)
				}
				if !e.Gap.InvalidatesReadiness() {
					if err = recordOverflow(ctx, store, e, ready); err != nil {
						return storageFail(err)
					}
					dataDiagnostic(stderr, o, "capture_gap", errors.New(string(e.Gap)))
					continue
				}
				if err = store.EndCapture(ctx, session, e.At, false); err != nil {
					return storageFail(err)
				}
				for _, ch := range o.channels {
					start := e.Since
					if start.IsZero() {
						start = e.At
					}
					g := history.Gap{Channel: ch, Start: start, End: e.At.Add(time.Nanosecond), Cause: string(e.Gap)}
					if err = store.AddGap(ctx, g); err != nil {
						return storageFail(err)
					}
				}
				clear(ready)
				dataDiagnostic(stderr, o, "capture_gap", errors.New(string(e.Gap)))
			case chatservice.EventReceived:
				rec, ok := fromtwitch.Record(e.Twitch, e.At, *transport)
				if !ok || !selected[rec.Channel.Login] {
					continue
				}
				pending = append(pending, rec)
				if len(pending) == cap(pending) {
					if err = flush(ctx); err != nil {
						return storageFail(err)
					}
				}
			}
		}
	}
}

// recordOverflow records counted upstream loss inside coverage, per the ADR
// 0008 addendum: coverage continues, each ready channel gets a gap, and the
// lost count is attached only when exactly one channel is ready, because an
// aggregate count over several channels belongs to none of them.
func recordOverflow(ctx context.Context, store *history.Store, e chatservice.Event, ready map[string]bool) error {
	start := e.Since
	if start.IsZero() {
		start = e.At
	}
	for channel := range ready {
		gap := history.Gap{Channel: channel, Start: start, End: e.At.Add(time.Nanosecond), Cause: string(e.Gap)}
		if len(ready) == 1 && e.Lost > 0 {
			lost := int64(e.Lost)
			gap.Lost = &lost
		}
		if err := store.AddGap(ctx, gap); err != nil {
			return err
		}
	}
	return nil
}
