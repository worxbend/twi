package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
)

type fakeDropCounter struct {
	ChatClient
	dropped uint64
}

func (f *fakeDropCounter) DroppedMessages() uint64 { return f.dropped }

// TestStatusLineShowsDroppedMessages keeps the loss visible. Dropping is only
// an acceptable trade if the user finds out from the UI rather than from a
// viewer asking why their message was ignored.
func TestStatusLineShowsDroppedMessages(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg, &appFakeClock{now: time.Now()})
	model.services.client = &fakeDropCounter{dropped: 143}

	status := ansi.Strip(model.statusLine(120))
	if !strings.Contains(status, "dropped=143") {
		t.Fatalf("status line = %q, want it to report dropped=143", status)
	}
}

func TestStatusLineOmitsDropCounterWhenNothingDropped(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg, &appFakeClock{now: time.Now()})
	model.services.client = &fakeDropCounter{dropped: 0}

	if status := ansi.Strip(model.statusLine(120)); strings.Contains(status, "dropped=") {
		t.Fatalf("status line = %q, want no drop counter when nothing was dropped", status)
	}
}

// TestStatusLineHandlesSourcesThatCannotDrop covers mock mode and fakes, which
// do not implement the capability at all.
func TestStatusLineHandlesSourcesThatCannotDrop(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	model := newMockModelWithClock("example", cfg, &appFakeClock{now: time.Now()})

	if got := model.droppedMessageCount(); got != 0 {
		t.Fatalf("droppedMessageCount = %d for a source with no counter, want 0", got)
	}
	if status := ansi.Strip(model.statusLine(120)); strings.Contains(status, "dropped=") {
		t.Fatalf("status line = %q, want no drop counter in mock mode", status)
	}
}
