package eventstream

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func message(id string) twitch.Event {
	return twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: id}}
}

func drain(sink *Sink) []string {
	sink.Close()
	var ids []string
	for event := range sink.C() {
		ids = append(ids, event.Message.ID)
	}
	return ids
}

// TestSinkDropsOldestWhenFull pins NET-015: a full buffer discards its oldest
// unread event to make room for the newest, and counts the discarded one.
func TestSinkDropsOldestWhenFull(t *testing.T) {
	tests := []struct {
		name        string
		emit        []string
		wantIDs     []string
		wantDropped uint64
	}{
		{name: "under capacity", emit: []string{"1"}, wantIDs: []string{"1"}},
		{name: "at capacity", emit: []string{"1", "2"}, wantIDs: []string{"1", "2"}},
		{name: "one over", emit: []string{"1", "2", "3"}, wantIDs: []string{"2", "3"}, wantDropped: 1},
		{name: "many over", emit: []string{"1", "2", "3", "4", "5"}, wantIDs: []string{"4", "5"}, wantDropped: 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sink := New(2, nil)
			for _, id := range test.emit {
				sink.Emit(t.Context(), message(id))
			}
			if got := sink.Dropped(); got != test.wantDropped {
				t.Fatalf("Dropped() = %d, want %d", got, test.wantDropped)
			}
			if got := fmt.Sprint(drain(sink)); got != fmt.Sprint(test.wantIDs) {
				t.Fatalf("events = %s, want %v", got, test.wantIDs)
			}
		})
	}
}

// TestSinkEmitAfterStopDoesNotBlockOrCount pins shutdown: once the context
// or the done channel ends, Emit returns at once without enqueueing on a
// non-full sink, evicting unread items, or counting a drop.
func TestSinkEmitAfterStopDoesNotBlockOrCount(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan struct{})
	close(done)
	tests := []struct {
		name string
		ctx  context.Context
		done <-chan struct{}
	}{
		{name: "context cancelled", ctx: cancelled},
		{name: "done closed", ctx: t.Context(), done: done},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			nonFull := New(4, test.done)
			for i := range 32 {
				nonFull.Emit(test.ctx, message(fmt.Sprintf("stopped-%d", i)))
			}
			if got := nonFull.Dropped(); got != 0 {
				t.Fatalf("non-full Dropped() = %d after shutdown, want 0", got)
			}
			if got := drain(nonFull); len(got) != 0 {
				t.Fatalf("non-full buffered events after shutdown = %v, want empty", got)
			}

			liveDone := make(chan struct{})
			full := New(1, liveDone)
			full.Emit(t.Context(), message("1"))
			if test.done != nil {
				close(liveDone)
			}
			full.Emit(test.ctx, message("2"))
			if got := full.Dropped(); got != 0 {
				t.Fatalf("full Dropped() = %d after shutdown, want 0", got)
			}
			if got := fmt.Sprint(drain(full)); got != "[1]" {
				t.Fatalf("full buffered events after shutdown = %s, want [1]", got)
			}
		})
	}
}

// TestSinkConcurrentEmittersAccountForEveryEvent runs three emitters (IRC has
// three: the parser, the lease watcher and the token validator) against a
// slow reader. Every emitted event is either read or counted as dropped.
func TestSinkConcurrentEmittersAccountForEveryEvent(t *testing.T) {
	const emitters, perEmitter = 3, 500
	sink := New(4, nil)
	var read uint64
	reader := make(chan struct{})
	go func() {
		defer close(reader)
		for range sink.C() {
			read++
		}
	}()
	var wg sync.WaitGroup
	for e := range emitters {
		wg.Go(func() {
			for i := range perEmitter {
				sink.Emit(t.Context(), message(fmt.Sprintf("%d-%d", e, i)))
			}
		})
	}
	wg.Wait()
	sink.Close()
	<-reader
	if total := read + sink.Dropped(); total != emitters*perEmitter {
		t.Fatalf("read %d + dropped %d = %d, want %d", read, sink.Dropped(), total, emitters*perEmitter)
	}
}
