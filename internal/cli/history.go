package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
	"io"
	"time"
)

// historyMaintainer is what status, upgrade and prune use of a store.
type historyMaintainer interface {
	Status(ctx context.Context) (history.StoreStatus, error)
	Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error)
	Close() error
}

func runHistory(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	stdout, stderr = dataStreams(ctx, stdout, stderr)
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: twi history status|prune|search|upgrade [--history PATH]")
		return exitUsage
	}
	if args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, "usage: twi history status|prune|search|upgrade [--history PATH]")
		return exitOK
	}
	if args[0] == "search" {
		return runHistorySearch(ctx, args[1:], stdout, stderr)
	}
	if args[0] != "status" && args[0] != "prune" && args[0] != "upgrade" {
		fmt.Fprintln(stderr, "unknown history command")
		return exitUsage
	}
	o := dataOptions{format: "jsonl", diagnosticFormat: "text", connectTimeout: defaultConnectTimeout}
	fs := flag.NewFlagSet("history "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.historyPath, "history", "", "history database path")
	fs.StringVar(&o.format, "format", "jsonl", "jsonl or text")
	fs.StringVar(&o.diagnosticFormat, "diagnostic-format", "text", "text or jsonl")
	age := history.DefaultRetentionAge
	budget := defaultHistoryBudget
	dry := false
	if args[0] == "prune" {
		fs.DurationVar(&age, "retention", age, "retained age")
		fs.StringVar(&budget, "max-bytes", budget, "target store budget")
		fs.BoolVar(&dry, "dry-run", false, "preview pruning")
	}
	fs.Usage = func() {
		fmt.Fprintf(stdout, "Usage: twi history %s [--history PATH]\n", args[0])
		fs.SetOutput(stdout)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	maxBytes, err := parseByteBudget(budget)
	if err != nil || age <= 0 || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "invalid retention arguments")
		return exitUsage
	}
	if err = validateDataOptions(&o); err != nil {
		dataDiagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	var store historyMaintainer
	// Maintenance requires an existing database. Upgrade never changes retention
	// policy or starts network recording; dry-run pruning remains read-only.
	if args[0] == "upgrade" || args[0] == "prune" && !dry {
		store, err = openExistingHistoryWriter(ctx, o.historyPath)
	} else {
		store, err = openHistoryReader(o.historyPath)
	}
	if err != nil {
		dataDiagnostic(stderr, o, "history_unavailable", err)
		return classifyHistoryError(err)
	}
	defer store.Close()
	if args[0] == "status" || args[0] == "upgrade" {
		result, e := store.Status(ctx)
		err = e
		if err == nil {
			err = output.WriteHistoryStatus(stdout, historyStatusV1(result), o.format)
		}
	} else {
		result, e := store.Prune(ctx, history.Retention{Age: age, MaxBytes: maxBytes, Now: time.Now().UTC()}, dry)
		err = e
		if err == nil {
			err = output.WriteHistoryPrune(stdout, historyPruneV1(result), o.format)
		}
	}
	if err != nil {
		dataDiagnostic(stderr, o, "storage_failed", err)
		return exitLocalIO
	}
	return exitOK
}

// historyStatusV1 publishes s as a history_status record. Empty lists stay
// nil, so they still encode as null.
func historyStatusV1(s history.StoreStatus) output.HistoryStatusV1 {
	v := output.HistoryStatusV1{Type: "history_status", SchemaVersion: 1, DatabaseSchema: s.DatabaseSchema,
		Path: s.Path, PrivateFiles: s.PrivateFiles, Bytes: s.Bytes, RetentionAge: s.RetentionAge, MaxBytes: s.MaxBytes,
		UUID: s.UUID, HighWater: s.HighWater, LowWater: s.LowWater,
		CapturesTruncated: s.CapturesTruncated, GapsTruncated: s.GapsTruncated}
	for _, c := range s.Captures {
		v.Captures = append(v.Captures, output.HistoryCaptureV1(c))
	}
	for _, g := range s.Gaps {
		v.Gaps = append(v.Gaps, output.HistoryGapV1(g))
	}
	return v
}
func historyPruneV1(r history.PruneReport) output.HistoryPruneV1 {
	return output.HistoryPruneV1{SchemaVersion: 1, Type: "history_prune", Records: r.Records, Through: r.Through, Bytes: r.Bytes, DryRun: r.DryRun}
}
