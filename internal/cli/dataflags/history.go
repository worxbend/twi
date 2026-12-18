package dataflags

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
)

// HistoryFailure reports err under code and maps it to an exit code. A
// failure caused by the run's own cancellation is a clean exit.
func HistoryFailure(ctx context.Context, stderr io.Writer, o Options, code string, err error) parse.Code {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return parse.OK
	}
	Diagnostic(stderr, o, code, err)
	return ClassifyHistoryError(err)
}

// HistoryLocalFailure reports a failure of the run's own output or cursor
// file under code. It is a local input/output failure whatever err wraps: a
// cursor file whose directory is missing fails with os.ErrNotExist, which
// ClassifyHistoryError would take for a missing store. A failure caused by
// the run's own cancellation is a clean exit.
func HistoryLocalFailure(ctx context.Context, stderr io.Writer, o Options, code string, err error) parse.Code {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return parse.OK
	}
	Diagnostic(stderr, o, code, err)
	return parse.LocalIO
}

// ClassifyHistoryError maps a history store failure: coverage, cursor or a
// missing store, else local storage. Unlike a live reader failure the
// default is local, because a history read never touches the network.
func ClassifyHistoryError(err error) parse.Code {
	if errors.Is(err, history.ErrIncomplete) || errors.Is(err, history.ErrCursorExpired) || errors.Is(err, os.ErrNotExist) {
		return parse.Coverage
	}
	return parse.LocalIO
}

// ParseByteBudget reads a --max-bytes value: a positive byte count, with an
// optional GiB, MiB, KiB, GB, MB or KB unit.
func ParseByteBudget(s string) (int64, error) {
	for _, unit := range []struct {
		name string
		n    int64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"GB", 1000000000}, {"MB", 1000000}, {"KB", 1000}} {
		if num, ok := strings.CutSuffix(s, unit.name); ok {
			n, e := strconv.ParseInt(num, 10, 64)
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
