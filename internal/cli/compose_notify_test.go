package cli

import (
	"context"
	"testing"

	"github.com/worxbend/twi/internal/app"
)

type stubSystemNotifier struct{}

func (stubSystemNotifier) Notify(context.Context, app.SystemNotification) error { return nil }

func TestWithNotifierFillsTheShellNotifier(t *testing.T) {
	t.Parallel()
	opts := chatDeps{notifier: stubSystemNotifier{}}.withNotifier(app.ClientOptions{SourceDetail: "live IRC"})

	if _, ok := opts.SystemNotifier.(stubSystemNotifier); !ok {
		t.Fatalf("SystemNotifier = %T, want the dependencies' stubSystemNotifier", opts.SystemNotifier)
	}
	if got, want := opts.SourceDetail, "live IRC"; got != want {
		t.Fatalf("SourceDetail = %q, want %q kept", got, want)
	}
}

func TestWithNotifierKeepsAChosenNotifier(t *testing.T) {
	t.Parallel()
	opts := chatDeps{notifier: desktopSystemNotifier{}}.withNotifier(app.ClientOptions{SystemNotifier: stubSystemNotifier{}})

	if _, ok := opts.SystemNotifier.(stubSystemNotifier); !ok {
		t.Fatalf("SystemNotifier = %T, want the caller's stubSystemNotifier", opts.SystemNotifier)
	}
}

func TestLegacyDependenciesNotifyOnTheDesktop(t *testing.T) {
	t.Parallel()
	if _, ok := LegacyDependencies().Notifier.(desktopSystemNotifier); !ok {
		t.Fatalf("Notifier = %T, want desktopSystemNotifier", LegacyDependencies().Notifier)
	}
}
