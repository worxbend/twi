package historycmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// Run runs `twi history` with in's arguments: status, prune, upgrade,
// search, sessions or backup.
func (h Hooks) Run(ctx context.Context, in Invocation) exitCode {
	stdout, stderr := dataflags.Streams(ctx, in.Stdout, in.Stderr)
	if len(in.Args) == 0 {
		fmt.Fprintln(stderr, "Usage: twi "+Synopsis)
		return exitUsage
	}
	if in.Args[0] == "--help" || in.Args[0] == "-h" {
		fmt.Fprintln(stdout, "Usage: twi "+Synopsis)
		return exitOK
	}
	switch in.Args[0] {
	case "search":
		return h.runHistorySearch(ctx, in.Args[1:], stdout, stderr)
	case "sessions":
		return h.runHistorySessions(ctx, in.Args[1:], stdout, stderr)
	case "backup":
		return h.runHistoryBackup(ctx, in.Args[1:], stdout, stderr)
	}
	if in.Args[0] != "status" && in.Args[0] != "prune" && in.Args[0] != "upgrade" {
		fmt.Fprintln(stderr, "unknown history command")
		return exitUsage
	}
	req, code, ok := parseHistoryMaintenance(in.Args[0], in.Args[1:], stdout, stderr)
	if !ok {
		return code
	}
	return h.executeHistoryMaintenance(ctx, req, stdout, stderr)
}

type historyMaintenanceRequest struct {
	subcmd string
	o      dataflags.Options
	policy history.Retention
	dry    bool
}

// historyFlags is the flag set of `twi history name`, with the flags every
// history subcommand shares bound to o and o's defaults set.
func historyFlags(name, synopsis string, o *dataflags.Options) *flag.FlagSet {
	*o = dataflags.Options{Format: "jsonl", DiagnosticFormat: "text", ConnectTimeout: dataflags.DefaultConnectTimeout}
	fs := flag.NewFlagSet("history "+name, flag.ContinueOnError)
	fs.StringVar(&o.HistoryPath, "history", "", "history database `path`; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi")
	fs.StringVar(&o.Format, "format", "jsonl", "stdout format: jsonl or text, whatever the terminal")
	fs.StringVar(&o.DiagnosticFormat, "diagnostic-format", "text", "stderr diagnostic format: text or jsonl")
	parse.SetUsage(fs, synopsis)
	return fs
}

func addChannelFlags(fs *flag.FlagSet, o *dataflags.Options) {
	fs.Var(&o.Channels, "channel", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(&o.Channels, "t", "channel `login`, # optional; repeatable, duplicates dropped")
	fs.Var(parse.CSV(&o.Channels), "channels", "comma-separated channel `logins`; adds to --channel")
}

func parseHistoryMaintenance(subcmd string, args []string, stdout, stderr io.Writer) (historyMaintenanceRequest, exitCode, bool) {
	var o dataflags.Options
	fs := historyFlags(subcmd, "history "+subcmd+" [--history PATH]", &o)
	age := history.DefaultRetentionAge
	budget := dataflags.DefaultHistoryBudget
	dry := false
	if subcmd == "prune" {
		fs.DurationVar(&age, "retention", age, "delete records older than this age")
		fs.StringVar(&budget, "max-bytes", budget, "target store `size` including the WAL, such as 512MiB")
		fs.BoolVar(&dry, "dry-run", false, "report what pruning would delete, without deleting or upgrading")
	}
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return historyMaintenanceRequest{}, parse.Exit(err), false
	}
	if err := dataflags.Validate(&o); err != nil {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", err)
		return historyMaintenanceRequest{}, exitUsage, false
	}
	if fs.NArg() > 0 {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", errors.New("unexpected positional arguments"))
		return historyMaintenanceRequest{}, exitUsage, false
	}
	maxBytes, err := dataflags.ParseByteBudget(budget)
	if err != nil || age <= 0 {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", errors.New("invalid retention arguments"))
		return historyMaintenanceRequest{}, exitUsage, false
	}
	return historyMaintenanceRequest{
		subcmd: subcmd,
		o:      o,
		policy: history.Retention{Age: age, MaxBytes: maxBytes},
		dry:    dry,
	}, exitOK, true
}

func (h Hooks) executeHistoryMaintenance(ctx context.Context, req historyMaintenanceRequest, stdout, stderr io.Writer) exitCode {
	var (
		store historyMaintainer
		err   error
	)
	// Maintenance requires an existing database. Upgrade never changes retention
	// policy or starts network recording; dry-run pruning remains read-only.
	writer := req.subcmd == "upgrade" || req.subcmd == "prune" && !req.dry
	if writer {
		store, err = h.OpenExistingWriter(ctx, req.o.HistoryPath)
	} else {
		store, err = h.OpenReader(ctx, req.o.HistoryPath)
	}
	if err != nil {
		dataflags.Diagnostic(stderr, req.o, "history_unavailable", err)
		return dataflags.ClassifyHistoryError(err)
	}
	defer func() {
		if store != nil {
			_ = store.Close()
		}
	}()
	if code := maintainHistory(ctx, store, req, stdout, stderr); code != exitOK {
		return code
	}
	closeErr := store.Close()
	store = nil
	if writer && closeErr != nil {
		dataflags.Diagnostic(stderr, req.o, "storage_failed", closeErr)
		return exitLocalIO
	}
	return exitOK
}

// maintainHistory runs req's status or prune on store and writes the result
// to stdout. A store failure is storage_failed and a failure to write the
// result output_failed; both exit as local failures.
func maintainHistory(ctx context.Context, store historyMaintainer, req historyMaintenanceRequest, stdout, stderr io.Writer) exitCode {
	var storeErr, outputErr error
	if req.subcmd == "status" || req.subcmd == "upgrade" {
		var result history.StoreStatus
		if result, storeErr = store.Status(ctx); storeErr == nil {
			outputErr = output.WriteHistoryStatus(stdout, historyStatusV1(result), req.o.Format)
		}
	} else {
		req.policy.Now = time.Now().UTC()
		var result history.PruneReport
		if result, storeErr = store.Prune(ctx, req.policy, req.dry); storeErr == nil {
			outputErr = output.WriteHistoryPrune(stdout, historyPruneV1(result), req.o.Format)
		}
	}
	switch {
	case storeErr != nil:
		dataflags.Diagnostic(stderr, req.o, "storage_failed", storeErr)
		return exitLocalIO
	case outputErr != nil:
		dataflags.Diagnostic(stderr, req.o, "output_failed", outputErr)
		return exitLocalIO
	}
	return exitOK
}

// historyStatusV1 publishes s as a history_status record. Empty lists stay
// nil, so they still encode as null.
func historyStatusV1(s history.StoreStatus) automation.HistoryStatus {
	v := automation.HistoryStatus{Type: automation.RecordTypeHistoryStatus, SchemaVersion: 1, DatabaseSchema: s.DatabaseSchema,
		Path: s.Path, PrivateFiles: s.PrivateFiles, Bytes: s.Bytes, RetentionAge: s.RetentionAge, MaxBytes: s.MaxBytes,
		UUID: s.UUID, HighWater: s.HighWater, LowWater: s.LowWater,
		CapturesTruncated: s.CapturesTruncated, GapsTruncated: s.GapsTruncated}
	for _, c := range s.Captures {
		v.Captures = append(v.Captures, automation.HistoryCapture(c))
	}
	for _, g := range s.Gaps {
		v.Gaps = append(v.Gaps, automation.HistoryGap(g))
	}
	return v
}
func historyPruneV1(r history.PruneReport) automation.HistoryPrune {
	return automation.HistoryPrune{SchemaVersion: 1, Type: automation.RecordTypeHistoryPrune, Records: r.Records, Through: r.Through, Bytes: r.Bytes, DryRun: r.DryRun}
}
