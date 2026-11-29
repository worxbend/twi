package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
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
func (r *runner) runRecord(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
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
	service, err := r.dataReader(ctx, o, *transport)
	if err != nil {
		dataDiagnostic(stderr, o, "setup_failed", err)
		return classifyDataError(err)
	}
	events, err := service.Run(ctx)
	if err != nil {
		dataDiagnostic(stderr, o, "connection_failed", err)
		return classifyDataError(err)
	}
	store, err := sqlite.OpenWriter(o.historyPath)
	if err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	defer store.Close()
	policy := history.Retention{Age: *retention, MaxBytes: maxBytes}
	if _, err = store.Prune(ctx, policy, false); err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	rec, err := capture.Open(ctx, store, o.channels, *transport, capture.Options{
		Maintenance: &capture.Maintenance{Store: store, Retention: policy, Interval: recordMaintenanceInterval},
	})
	if err != nil {
		dataDiagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	code := recordEvents(ctx, rec, events, o, stderr)
	if err := rec.Close(); err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	return code
}

// recordMaintenanceInterval is how often `twi record` applies retention.
const recordMaintenanceInterval = 5 * time.Second

// recordEvents hands the reader's events to rec until capture ends, and
// returns the exit code for how it ended. The caller reports a recorder
// failure from Close.
func recordEvents(ctx context.Context, rec *capture.Recorder, events <-chan chatservice.Event, o dataOptions, stderr io.Writer) exitCode {
	for {
		select {
		case <-ctx.Done():
			return exitOK
		case _, failed := <-rec.Errors():
			if !failed {
				return exitOK // the recorder stopped with ctx
			}
			return exitLocalIO
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return exitOK
				}
				rec.Stop(time.Now().UTC())
				dataDiagnostic(stderr, o, "connection_failed", errors.New("reader stopped"))
				return exitUnavailable
			}
			if err := rec.Observe(ctx, e); err != nil {
				if ctx.Err() != nil {
					return exitOK
				}
				return exitLocalIO
			}
			if code, done := reportRecordEvent(e, o, stderr); done {
				return code
			}
		}
	}
}

// reportRecordEvent prints what the user must see about e, and reports
// whether e ends the command.
func reportRecordEvent(e chatservice.Event, o dataOptions, stderr io.Writer) (exitCode, bool) {
	switch e.Kind {
	case chatservice.EventFailed:
		dataDiagnostic(stderr, o, "connection_failed", e.Err)
		if isAuthDataError(e.Err) {
			return exitAuth, true
		}
		return exitUnavailable, true
	case chatservice.EventGap:
		dataDiagnostic(stderr, o, "capture_gap", errors.New(string(e.Gap)))
	}
	return exitOK, false
}
