package animation

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

var benchStart = time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)

// BenchmarkSequenceFrame measures one mid-reveal frame of a 500-character
// message, the per-tick cost a long message pays while it types out.
func BenchmarkSequenceFrame(b *testing.B) {
	cfg := DefaultConfig()
	rows := benchRows(500)
	sequence := NewSequence(rows, cfg, benchStart)
	sequence.Advance(benchStart.Add(250 * cfg.FastInterval))
	if sequence.Done() {
		b.Fatal("sequence finished before the measured frame; the benchmark would time the static path")
	}
	b.ReportAllocs()
	for b.Loop() {
		sequence.Frame()
	}
}

// BenchmarkQueueFrames32 measures Frames on a full queue of 32 partial
// reveals, which the view asks for on every animation tick.
func BenchmarkQueueFrames32(b *testing.B) {
	const reveals = 32
	cfg := DefaultConfig()
	cfg.MaxQueued = reveals
	clock := &fakeClock{now: benchStart}
	queue := NewQueue(cfg, clock)
	rows := benchRows(80)
	for i := range reveals {
		queue.Enqueue(fmt.Sprintf("msg-%d", i), rows)
	}
	clock.Add(20 * cfg.FastInterval)
	queue.Advance()
	if queue.Len() != reveals {
		b.Fatalf("queue holds %d reveals, want %d mid-reveal", queue.Len(), reveals)
	}
	b.ReportAllocs()
	for b.Loop() {
		queue.Frames()
	}
}

// benchRows renders a chat message of exactly chars ASCII characters.
func benchRows(chars int) []render.Row {
	text := strings.Repeat("the quick brown fox jumps over the lazy dog ", chars/44+1)[:chars]
	opts := render.DefaultOptions(80)
	opts.Meta.Now = benchStart
	return render.Rows(twitch.ChatMessage{
		Timestamp:   benchStart,
		AuthorLogin: "bench_viewer",
		Type:        twitch.MessageTypeChat,
		Text:        text,
	}, opts)
}
