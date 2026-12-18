package cli

import (
	"context"

	"github.com/worxbend/twi/internal/cli/historycmd"
)

// runHistory runs `twi history` over the runner's history store openers.
func (r *runner) runHistory(ctx context.Context, in invocation) exitCode {
	hooks := historycmd.Hooks{OpenReader: r.openHistoryReader, OpenExistingWriter: r.openExistingHistoryWriter,
		OpenSessions: r.openHistorySessions, Backup: r.backupHistory}
	return hooks.Run(ctx, historycmd.Invocation{Args: in.args, Stdout: in.stdout, Stderr: in.stderr})
}
