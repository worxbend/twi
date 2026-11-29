package cli

import (
	"context"
	"testing"

	"github.com/worxbend/twi/internal/app"
)

type stubSystemNotifier struct{}

func (stubSystemNotifier) Notify(context.Context, app.SystemNotification) error { return nil }

func TestWithDesktopNotifierFillsTheShellNotifier(t *testing.T) {
	t.Parallel()
	opts := withDesktopNotifier(app.ClientOptions{SourceDetail: "live IRC"})

	if _, ok := opts.SystemNotifier.(desktopSystemNotifier); !ok {
		t.Fatalf("SystemNotifier = %T, want desktopSystemNotifier", opts.SystemNotifier)
	}
	if got, want := opts.SourceDetail, "live IRC"; got != want {
		t.Fatalf("SourceDetail = %q, want %q kept", got, want)
	}
}

func TestWithDesktopNotifierKeepsAChosenNotifier(t *testing.T) {
	t.Parallel()
	opts := withDesktopNotifier(app.ClientOptions{SystemNotifier: stubSystemNotifier{}})

	if _, ok := opts.SystemNotifier.(stubSystemNotifier); !ok {
		t.Fatalf("SystemNotifier = %T, want the caller's stubSystemNotifier", opts.SystemNotifier)
	}
}
