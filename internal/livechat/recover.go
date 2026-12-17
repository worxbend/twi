package livechat

import (
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"
)

// connectionInternalError is the user-facing detail of a recovered panic.
// The panic value is logged, not shown: it can carry internals.
const connectionInternalError = "internal error"

// noteConnectionPanic logs recovered and emits a failed connection state.
// recover must be called by the deferred function itself; pass its result in.
// A nil recovered means the goroutine returned normally.
func noteConnectionPanic(recovered any, emit func(ConnectionState)) {
	if recovered == nil {
		return
	}
	slog.Default().Error(
		"chat source panicked",
		slog.String("panic", credentialRedactor.RedactDisplay(fmt.Sprint(recovered))),
		slog.String("stack", string(debug.Stack())),
	)
	emit(ConnectionState{Status: ConnectionFailed, Detail: connectionInternalError, At: time.Now()})
}
