package historycmd

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// historyBackupSynopsis heads `twi history backup --help`.
const historyBackupSynopsis = "history backup --to PATH [--history PATH]"

// runHistoryBackup copies the store into a new private file and prints a
// history_backup record. A running recorder (the store's writer) or a
// missing store is history_unavailable; anything else, an existing or
// unsafe destination included, is storage_failed.
func (h Hooks) runHistoryBackup(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	var o dataflags.Options
	fs := historyFlags("backup", historyBackupSynopsis, &o)
	to := fs.String("to", "", "new private backup file `path`; must not exist")
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return parse.Exit(err)
	}
	err := dataflags.Validate(&o)
	if err == nil && (fs.NArg() != 0 || strings.TrimSpace(*to) == "") {
		err = errors.New("--to PATH required and no positional arguments")
	}
	if err != nil {
		dataflags.Diagnostic(stderr, o, "invalid_arguments", err)
		return exitUsage
	}
	report, err := h.Backup(ctx, o.HistoryPath, *to)
	if err != nil {
		code := "storage_failed"
		if errors.Is(err, history.ErrWriterBusy) || errors.Is(err, os.ErrNotExist) {
			code = "history_unavailable"
		}
		return dataflags.HistoryFailure(ctx, stderr, o, code, err)
	}
	b := automation.HistoryBackup{Type: automation.RecordTypeHistoryBackup, SchemaVersion: 1, Path: report.Path, Bytes: report.Bytes,
		UUID: report.UUID, DatabaseSchema: report.DatabaseSchema, HighWater: report.HighWater}
	if err := output.WriteHistoryBackup(stdout, b, o.Format); err != nil {
		dataflags.Diagnostic(stderr, o, "output_failed", err)
		return exitLocalIO
	}
	return exitOK
}
