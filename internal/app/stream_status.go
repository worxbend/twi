package app

import (
	"context"
	"log/slog"
)

// debugStreamStatusResolveFailed records a failed stream-status poll. The
// caller rate-limits it to the first failure of a consecutive streak (see the
// streamStatusResolvedMsg handler).
func (m shellModel) debugStreamStatusResolveFailed(err error) {
	m.debugLogger.Log(context.Background(), "app.stream_status.resolve_failed",
		slog.String("error", err.Error()),
	)
}
