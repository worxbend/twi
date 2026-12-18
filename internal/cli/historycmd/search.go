package historycmd

import (
	"context"
	"errors"
	"flag"
	"io"
	"syscall"

	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/output"
)

// historySearchSynopsis heads `twi history search --help`.
const historySearchSynopsis = "history search --query TEXT [--channel name] [--limit N] [--history PATH]"

func (h Hooks) runHistorySearch(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	var o dataflags.Options
	fs := flag.NewFlagSet("history search", flag.ContinueOnError)
	parse.SetUsage(fs, historySearchSynopsis)
	dataflags.AddFlags(fs, &o, true)
	phrase := fs.String("query", "", "literal phrase `text` to find in captured message bodies")
	limit := fs.Int("limit", 100, "maximum results `N`, 1 to 1000")
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return parse.Exit(err)
	}
	if err := dataflags.Validate(&o); err != nil {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	if fs.NArg() != 0 || *phrase == "" || len(*phrase) > 4096 || *limit < 1 || *limit > 1000 {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", errors.New("--query and limit between 1 and 1000 required"))
		return exitUsage
	}
	if ctx.Err() != nil {
		return exitOK
	}
	store, err := h.OpenReader(ctx, o.HistoryPath)
	if err != nil {
		return dataflags.HistoryFailure(ctx, stderr, o, "history_unavailable", err)
	}
	defer store.Close()
	records, err := store.Search(ctx, *phrase, o.Channels, *limit)
	if err != nil {
		if ctx.Err() != nil {
			return exitOK
		}
		return dataflags.HistoryFailure(ctx, stderr, o, "storage_failed", err)
	}
	for _, r := range records {
		if ctx.Err() != nil {
			return exitOK
		}
		r, visible, err := store.Refresh(ctx, r, false)
		if err != nil {
			if ctx.Err() != nil {
				return exitOK
			}
			return dataflags.HistoryFailure(ctx, stderr, o, "storage_failed", err)
		}
		if visible {
			if err := output.Write(stdout, r.Record, o.Format, false); err != nil {
				if errors.Is(err, syscall.EPIPE) || ctx.Err() != nil {
					return exitOK
				}
				dataflags.Diagnostic(stderr, o, "output_failed", err)
				return exitLocalIO
			}
		}
	}
	return exitOK
}
