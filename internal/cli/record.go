package cli

import (
	"context"
	"errors"
	"flag"
	"io"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

type recordOptions struct {
	dataOptions
	retention time.Duration
	maxBytes  int64
	transport automation.Transport
}

func parseRecordOptions(args []string, stdout, stderr io.Writer) (recordOptions, exitCode, bool) {
	o := recordOptions{}
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	parse.SetUsage(fs, recordSynopsis)
	dataflags.AddFlags(fs, &o.dataOptions, true)
	retention := fs.Duration("retention", history.DefaultRetentionAge, "delete records older than this age while recording")
	budget := fs.String("max-bytes", dataflags.DefaultHistoryBudget, "target store `size` including the WAL, such as 512MiB")
	transport := (*automation.Transport)(fs.String("transport", string(automation.TransportIRC), "live reader transport: irc or eventsub"))
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return o, parse.Exit(err), false
	}
	if err := dataflags.Validate(&o.dataOptions); err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return o, exitUsage, false
	}
	maxBytes, err := dataflags.ParseByteBudget(*budget)
	if err != nil || *retention <= 0 || len(o.Channels) == 0 || len(o.Channels) > twitch.MaxJoinedChannels || (*transport == automation.TransportEventSub && len(o.Channels) > twitch.MaxEventSubReadChannels) || fs.NArg() > 0 || !transport.IsReader() {
		dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", errors.New("explicit channels, valid transport, positive retention and byte budget required"))
		return o, exitUsage, false
	}
	o.retention, o.maxBytes, o.transport = *retention, maxBytes, *transport
	return o, exitOK, true
}

func (r *runner) runRecord(ctx context.Context, in invocation) exitCode {
	stdout, stderr := in.stdout, in.stderr
	o, code, ok := parseRecordOptions(in.args, stdout, stderr)
	if !ok {
		return code
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, stderr = dataflags.Streams(ctx, stdout, stderr)
	serviceCtx, cancelService := context.WithCancel(ctx)
	defer cancelService()
	service, err := r.openReader(serviceCtx, readerRequest(o.dataOptions, o.transport, false))
	if err != nil {
		return recordReaderFailure(ctx, stderr, o.dataOptions, "setup_failed", err)
	}
	events, err := service.Run(serviceCtx)
	if err != nil {
		return recordReaderFailure(ctx, stderr, o.dataOptions, "connection_failed", err)
	}
	defer drainChatService(cancelService, events)
	store, err := r.openHistoryWriter(ctx, o.HistoryPath)
	if err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "storage_failed", err)
		return exitLocalIO
	}
	defer func() {
		if store != nil {
			_ = store.Close()
		}
	}()
	policy := history.Retention{Age: o.retention, MaxBytes: o.maxBytes}
	if _, err = store.Prune(ctx, policy, false); err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "storage_failed", err)
		return exitLocalIO
	}
	rec, err := capture.Open(ctx, store, o.Selected, o.transport, capture.Options{
		Maintenance: &capture.Maintenance{Store: store, Retention: policy, Interval: recordMaintenanceInterval},
	})
	if err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return exitUsage
	}
	code = recordEvents(ctx, rec, events, o.dataOptions, stderr)
	drainChatService(cancelService, events)
	if err := rec.Close(); err != nil {
		recordShutdownDiagnostic(ctx, in.stderr, o.dataOptions, err)
		return exitLocalIO
	}
	closeErr := store.Close()
	store = nil
	if closeErr != nil && code == exitOK {
		recordShutdownDiagnostic(ctx, in.stderr, o.dataOptions, closeErr)
		return exitLocalIO
	}
	return code
}

// recordReaderFailure reports err, which kept the reader from starting, as
// a code diagnostic and returns the exit code. ctx's own cancellation is a
// normal stop, as in consume: exitOK without a diagnostic.
func recordReaderFailure(ctx context.Context, stderr io.Writer, o dataOptions, code string, err error) exitCode {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return exitOK
	}
	dataflags.Diagnostic(stderr, o, code, err)
	return classifyDataError(err)
}

func recordShutdownDiagnostic(ctx context.Context, w io.Writer, o dataOptions, err error) {
	diagCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	dataflags.Diagnostic(dataflags.ContextWriter{Ctx: diagCtx, Writer: w}, o, "storage_failed", err)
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
				dataflags.Diagnostic(stderr, o, "connection_failed", errors.New("reader stopped"))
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
		dataflags.Diagnostic(stderr, o, "connection_failed", e.Err)
		return classifyDataError(e.Err), true
	case chatservice.EventGap:
		dataflags.Diagnostic(stderr, o, "capture_gap", errors.New(string(e.Gap)))
	}
	return exitOK, false
}
