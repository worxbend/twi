package historycmd

import (
	"context"
	"errors"
	"flag"
	"io"
	"syscall"
	"time"

	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// historySearchSynopsis heads `twi history search --help`.
const historySearchSynopsis = "history search --query TEXT [--prefix] [--channel name] [--author login] [--since TIME] [--until TIME] [--order newest|relevance] [--limit N] [--history PATH]"

type searchFlags struct {
	phrase string
	prefix bool
	author string
	since  string
	until  string
	order  string
	limit  int
}

// runHistorySearch searches retained, visible captured messages in the local
// history store. It registers only the flags search honours (offline history
// flags, channels, -J, and search filters/ordering); live/config/quiet flags
// from dataflags.AddFlags are intentionally omitted so passing them exits 2.
func (h Hooks) runHistorySearch(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	var o dataflags.Options
	var sf searchFlags
	fs := historyFlags("search", historySearchSynopsis, &o)
	addChannelFlags(fs, &o)
	fs.BoolVar(&o.JSON, "J", false, "same as --format jsonl; conflicts with --format text")
	fs.StringVar(&sf.phrase, "query", "", "literal phrase `text` to find in captured message bodies")
	fs.BoolVar(&sf.prefix, "prefix", false, "match the quoted phrase as a prefix (phrase followed by *)")
	fs.StringVar(&sf.author, "author", "", "only messages from this author `login`, @ optional")
	fs.StringVar(&sf.since, "since", "", "inclusive received start `time`: RFC3339, now, or a duration before now")
	fs.StringVar(&sf.until, "until", "", "exclusive received end `time`: RFC3339, now, or a duration before now")
	fs.StringVar(&sf.order, "order", "newest", "result order: newest or relevance")
	fs.IntVar(&sf.limit, "limit", 100, "maximum results `N`, 1 to 1000")
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return parse.Exit(err)
	}
	q, err := buildSearchQuery(fs, &o, sf, time.Now().UTC())
	if err != nil {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", err)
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
	records, err := store.Search(ctx, q)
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

func buildSearchQuery(fs *flag.FlagSet, o *dataflags.Options, sf searchFlags, now time.Time) (history.SearchQuery, error) {
	if err := dataflags.Validate(o); err != nil {
		return history.SearchQuery{}, err
	}
	if fs.NArg() != 0 {
		return history.SearchQuery{}, errors.New("unexpected positional arguments")
	}
	order, err := history.ParseSearchOrder(sf.order)
	if err != nil {
		return history.SearchQuery{}, err
	}
	q := history.SearchQuery{
		Query:    sf.phrase,
		Prefix:   sf.prefix,
		Channels: o.Channels,
		Order:    order,
		Limit:    sf.limit,
	}
	if sf.author != "" {
		if q.Author, err = dataflags.ParseAuthor(sf.author); err != nil {
			return history.SearchQuery{}, err
		}
	}
	if sf.since != "" {
		if q.Since, err = dataflags.ParseTime(sf.since, now); err != nil {
			return history.SearchQuery{}, err
		}
	}
	if sf.until != "" {
		if q.Until, err = dataflags.ParseTime(sf.until, now); err != nil {
			return history.SearchQuery{}, err
		}
	}
	if err := q.Validate(); err != nil {
		return history.SearchQuery{}, err
	}
	return q, nil
}
