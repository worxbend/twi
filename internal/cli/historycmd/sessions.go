package historycmd

import (
	"context"
	"errors"
	"io"
	"syscall"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// historySessionsSynopsis heads `twi history sessions --help`.
const historySessionsSynopsis = "history sessions [--channel name] [--since TIME] [--limit N] [--history PATH]"

// runHistorySessions lists the store's recorder sessions, newest first, as
// history_session records: a read-only view over the capture intervals.
func (h Hooks) runHistorySessions(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	var o dataflags.Options
	fs := historyFlags("sessions", historySessionsSynopsis, &o)
	fs.Var(&o.Channels, "channel", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(&o.Channels, "t", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(parse.CSV(&o.Channels), "channels", "comma-separated channel `logins`; adds to --channel")
	since := fs.String("since", "", "only sessions capturing at or after this `time`: RFC3339, now, or a duration before now")
	limit := fs.Int("limit", 100, "maximum sessions `N`, newest first, 1 to 1000")
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return parse.Exit(err)
	}
	q := history.SessionQuery{Limit: *limit}
	err := dataflags.Validate(&o)
	if err == nil && *since != "" {
		q.Since, err = dataflags.ParseTime(*since, time.Now().UTC())
	}
	if err == nil && (fs.NArg() != 0 || *limit < 1 || *limit > history.MaxSessions) {
		err = errors.New("limit between 1 and 1000 and no positional arguments required")
	}
	if err != nil {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	q.Channels = o.Channels
	store, err := h.OpenSessions(ctx, o.HistoryPath)
	if err != nil {
		return dataflags.HistoryFailure(ctx, stderr, o, "history_unavailable", err)
	}
	defer store.Close()
	sessions, err := store.Sessions(ctx, q)
	if err != nil {
		return dataflags.HistoryFailure(ctx, stderr, o, "storage_failed", err)
	}
	for _, s := range sessions {
		if err := output.WriteHistorySession(stdout, historySessionV1(s), o.Format); err != nil {
			if errors.Is(err, syscall.EPIPE) || ctx.Err() != nil {
				return exitOK
			}
			dataflags.Diagnostic(stderr, o, "output_failed", err)
			return exitLocalIO
		}
	}
	return exitOK
}

// historySessionV1 publishes s as a history_session record.
func historySessionV1(s history.Session) automation.HistorySession {
	v := automation.HistorySession{Type: automation.RecordTypeHistorySession, SchemaVersion: 1, Session: s.ID, Origin: s.Origin(),
		Transport: s.Transport, Started: s.Started, Ended: s.Ended, Clean: s.Clean, Healthy: s.Healthy}
	for _, c := range s.Channels {
		channel := automation.HistorySessionChannel{Channel: c.Channel, MessageCount: c.Messages, Partial: c.Partial}
		for _, interval := range c.Intervals {
			channel.Intervals = append(channel.Intervals, automation.HistoryInterval(interval))
		}
		v.Channels = append(v.Channels, channel)
	}
	return v
}
