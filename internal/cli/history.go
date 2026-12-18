package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// historyMaintainer is what status, upgrade and prune use of a store.
type historyMaintainer interface {
	Status(ctx context.Context) (history.StoreStatus, error)
	Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error)
	Close() error
}

func runHistory(ctx context.Context, d historyDeps, in invocation) exitCode {
	stdout, stderr := dataStreams(ctx, in.stdout, in.stderr)
	if len(in.args) == 0 {
		fmt.Fprintln(stderr, "usage: twi history status|prune|search|upgrade [--history PATH]")
		return exitUsage
	}
	if in.args[0] == "--help" || in.args[0] == "-h" {
		fmt.Fprintln(stdout, "usage: twi history status|prune|search|upgrade [--history PATH]")
		return exitOK
	}
	if in.args[0] == "search" {
		return d.runHistorySearch(ctx, in.args[1:], stdout, stderr)
	}
	if in.args[0] != "status" && in.args[0] != "prune" && in.args[0] != "upgrade" {
		fmt.Fprintln(stderr, "unknown history command")
		return exitUsage
	}
	req, code, ok := parseHistoryMaintenance(in.args[0], in.args[1:], stdout, stderr)
	if !ok {
		return code
	}
	return d.executeHistoryMaintenance(ctx, req, stdout, stderr)
}

type historyMaintenanceRequest struct {
	subcmd string
	o      dataOptions
	policy history.Retention
	dry    bool
}

func parseHistoryMaintenance(subcmd string, args []string, stdout, stderr io.Writer) (historyMaintenanceRequest, exitCode, bool) {
	o := dataOptions{format: "jsonl", diagnosticFormat: "text", connectTimeout: defaultConnectTimeout}
	fs := flag.NewFlagSet("history "+subcmd, flag.ContinueOnError)
	fs.StringVar(&o.historyPath, "history", "", "history database path")
	fs.StringVar(&o.format, "format", "jsonl", "jsonl or text")
	fs.StringVar(&o.diagnosticFormat, "diagnostic-format", "text", "text or jsonl")
	age := history.DefaultRetentionAge
	budget := defaultHistoryBudget
	dry := false
	if subcmd == "prune" {
		fs.DurationVar(&age, "retention", age, "retained age")
		fs.StringVar(&budget, "max-bytes", budget, "target store budget")
		fs.BoolVar(&dry, "dry-run", false, "preview pruning")
	}
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: twi history %s [--history PATH]\n", subcmd)
		fs.PrintDefaults()
	}
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return historyMaintenanceRequest{}, parse.Exit(err), false
	}
	if err := validateDataOptions(&o); err != nil {
		dataDiagnostic(stderr, o, "invalid_arguments", err)
		return historyMaintenanceRequest{}, exitUsage, false
	}
	if fs.NArg() > 0 {
		dataDiagnostic(stderr, o, "invalid_arguments", errors.New("unexpected positional arguments"))
		return historyMaintenanceRequest{}, exitUsage, false
	}
	maxBytes, err := parseByteBudget(budget)
	if err != nil || age <= 0 {
		dataDiagnostic(stderr, o, "invalid_arguments", errors.New("invalid retention arguments"))
		return historyMaintenanceRequest{}, exitUsage, false
	}
	return historyMaintenanceRequest{
		subcmd: subcmd,
		o:      o,
		policy: history.Retention{Age: age, MaxBytes: maxBytes},
		dry:    dry,
	}, exitOK, true
}

func (d historyDeps) executeHistoryMaintenance(ctx context.Context, req historyMaintenanceRequest, stdout, stderr io.Writer) exitCode {
	var (
		store historyMaintainer
		err   error
	)
	// Maintenance requires an existing database. Upgrade never changes retention
	// policy or starts network recording; dry-run pruning remains read-only.
	writer := req.subcmd == "upgrade" || req.subcmd == "prune" && !req.dry
	if writer {
		store, err = d.openExistingHistoryWriter(ctx, req.o.historyPath)
	} else {
		store, err = d.openHistoryReader(ctx, req.o.historyPath)
	}
	if err != nil {
		dataDiagnostic(stderr, req.o, "history_unavailable", err)
		return classifyHistoryError(err)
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
		dataDiagnostic(stderr, req.o, "storage_failed", closeErr)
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
			outputErr = output.WriteHistoryStatus(stdout, historyStatusV1(result), req.o.format)
		}
	} else {
		req.policy.Now = time.Now().UTC()
		var result history.PruneReport
		if result, storeErr = store.Prune(ctx, req.policy, req.dry); storeErr == nil {
			outputErr = output.WriteHistoryPrune(stdout, historyPruneV1(result), req.o.format)
		}
	}
	switch {
	case storeErr != nil:
		dataDiagnostic(stderr, req.o, "storage_failed", storeErr)
		return exitLocalIO
	case outputErr != nil:
		dataDiagnostic(stderr, req.o, "output_failed", outputErr)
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
