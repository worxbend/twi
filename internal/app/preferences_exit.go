package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/worxbend/twi/internal/config"
)

// savePreferencesOnExit flushes the final shell's preferences within
// terminal.saveWait even when ctx was already cancelled by SIGHUP, SIGINT or SIGTERM.
func savePreferencesOnExit(ctx context.Context, final shellModel, terminal shellTerminal) {
	base := context.WithoutCancel(ctx)
	wait, cancel := context.WithTimeout(base, terminal.saveWait)
	defer cancel()
	err := final.settings.saving.Flush(wait, final.settings.prefs)
	if err == nil {
		return
	}
	reason := config.RedactDisplayValue(err.Error())
	final.debugLogger.Log(base, debugEventPreferencesExitSaveFailed, slog.String(debugKeyError, reason))
	fmt.Fprintf(terminal.stderr, "twi: UI preferences may not be saved: %s\n", reason)
}
