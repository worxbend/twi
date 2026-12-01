package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/worxbend/twi/internal/config"
)

// savePreferencesOnExit flushes the final shell's preferences within
// terminal.saveWait. The shell has no status bar any more, so a failure goes
// to terminal.stderr and the debug log.
func savePreferencesOnExit(ctx context.Context, final shellModel, terminal shellTerminal) {
	wait, cancel := context.WithTimeout(ctx, terminal.saveWait)
	defer cancel()
	err := final.settings.saving.Flush(wait, final.settings.prefs)
	if err == nil {
		return
	}
	reason := config.RedactDisplayValue(err.Error())
	final.debugLogger.Log(ctx, debugEventPreferencesExitSaveFailed, slog.String(debugKeyError, reason))
	fmt.Fprintf(terminal.stderr, "twi: UI preferences may not be saved: %s\n", reason)
}
