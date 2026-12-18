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
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

func TestShellExitDropsRefusedFrameWrites(t *testing.T) {
	t.Parallel()
	frame := func(op string, errno syscall.Errno) error {
		return fmt.Errorf("bubbletea: error flushing update to the writer: %w", &os.PathError{Op: op, Path: "/dev/stdout", Err: errno})
	}
	for _, errno := range []syscall.Errno{syscall.EAGAIN, syscall.EIO, syscall.EPIPE} {
		if err := shellExit(frame("write", errno)); err != nil {
			t.Errorf("write %v: got %v, want nil", errno, err)
		}
	}
	// Bubble Tea's ErrProgramKilled, as Program.Run wraps it when its
	// context ends; internal/cli may not import bubbletea itself.
	killed := fmt.Errorf("%w: %w", errors.New("program was killed"), context.Canceled)
	for _, err := range []error{frame("read", syscall.EAGAIN), frame("write", syscall.ENOSPC), killed, errors.New("terminal gone")} {
		if got := shellExit(err); got != err {
			t.Errorf("shellExit(%v) = %v, want the error unchanged", err, got)
		}
	}
	if err := shellExit(nil); err != nil {
		t.Errorf("shellExit(nil) = %v", err)
	}
}

// TestChatShellEndedBySignalPrintsNothing pins GAP1-5(b): when the context
// ends (cmd/twi cancels it on SIGINT or SIGTERM and exits 130 or 143), the
// error the shell returns is not printed. The status stays 1 for main to
// replace.
func TestChatShellEndedBySignalPrintsNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		args func(t *testing.T, r *runner) []string
	}{
		{name: "live IRC", args: func(t *testing.T, r *runner) []string {
			withLiveToken(t, r, auth.TokenValidationValid)
			r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
				return livechattest.NewFake(1), nil
			}
			return liveChatArgs(t)
		}},
		{name: "history", args: func(t *testing.T, _ *runner) []string {
			path, _, _ := historyFixture(t, 1)
			return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path}
		}},
	}
	for _, tc := range cases {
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
