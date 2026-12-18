package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/runtimeauth"
)

// chatShellCase is a twi chat source: args prepares r and returns the command
// line, and prefix starts what it prints on stderr when its shell fails.
type chatShellCase struct {
	name   string
	prefix string
	args   func(t *testing.T, r *runner) []string
}

// liveShellCases are the sources whose shell runs through r.runLiveChat.
func liveShellCases() []chatShellCase {
	return []chatShellCase{
		{name: "live IRC", prefix: "live chat: ", args: func(t *testing.T, r *runner) []string {
			withLiveToken(t, r, auth.TokenValidationValid)
			r.newChatSource = func(context.Context, config.Config, *runtimeauth.Manager, debuglog.Logger, livechat.Recorder) (livechat.Source, error) {
				return livechattest.NewFake(1), nil
			}
			return liveChatArgs(t)
		}},
		{name: "history", prefix: "history chat: ", args: func(t *testing.T, _ *runner) []string {
			path, _, _ := historyFixture(t, 1)
			return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path}
		}},
	}
}

// TestChatRedirectedFrameWriteFailureExitsOne: with stdout not a terminal,
// twi chat prints one frame and returns. A failed write of it exits 1 and is
// reported, whatever the errno (docs/automation.md: 1 when the terminal UI
// fails); only an interactive shell drops a frame write the terminal refused
// (app.runShell). newTestRunner keeps the production mock and live shells.
func TestChatRedirectedFrameWriteFailureExitsOne(t *testing.T) {
	t.Parallel()
	mock := chatShellCase{name: "mock", prefix: "mock chat: ", args: func(t *testing.T, _ *runner) []string {
		return []string{"chat", "--config", missingConfig(t), "--mock", "--channel", "example"}
	}}
	for _, tc := range append(liveShellCases(), mock) {
		for _, errno := range []syscall.Errno{syscall.EAGAIN, syscall.EIO, syscall.EPIPE} {
			t.Run(tc.name+"/"+errno.Error(), func(t *testing.T) {
				t.Parallel()
				r := newTestRunner(t)
				args := tc.args(t, r)
				stdout := errnoWriter{err: &os.PathError{Op: "write", Path: "/dev/stdout", Err: errno}}
				var stderr bytes.Buffer

				code := r.RunContext(t.Context(), args, strings.NewReader(""), stdout, &stderr)

				if want := tc.prefix + stdout.err.Error() + "\n"; code != int(exitInternal) || stderr.String() != want {
					t.Fatalf("RunContext = %d, stderr %q; want %d and %q", code, stderr.String(), exitInternal, want)
				}
			})
		}
	}
}

// errnoWriter fails every write with err.
type errnoWriter struct{ err error }

func (w errnoWriter) Write([]byte) (int, error) { return 0, w.err }

// TestChatShellEndedBySignalPrintsNothing pins GAP1-5(b): when the context
// ends (cmd/twi cancels it on SIGINT or SIGTERM and exits 130 or 143), the
// error the shell returns is not printed. The status stays 1 for main to
// replace.
func TestChatShellEndedBySignalPrintsNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range liveShellCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			args := tc.args(t, r)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error {
				cancel()
				return fmt.Errorf("%w: %w", errors.New("program was killed"), context.Canceled)
			}
			var stdout, stderr bytes.Buffer

			code := r.RunContext(ctx, args, strings.NewReader(""), &stdout, &stderr)

			if code != int(exitInternal) || stderr.Len() != 0 {
				t.Fatalf("RunContext = %d, stderr %q; want %d and nothing printed", code, stderr.String(), exitInternal)
			}
		})
	}
}
