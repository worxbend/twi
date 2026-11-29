package timeline

import (
	"fmt"

	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// Result is what Ingest did that the shell must follow up on.
type Result struct {
	// RevealQueued is true when the message started animating in, so the
	// shell must keep its reveal timer armed.
	RevealQueued bool
}

// Advance is what one reveal tick did to a timeline.
type Advance struct {
	// Changed is true when a reveal in flight showed more of its message.
	Changed bool
	// Completed is true when at least one reveal finished and settled.
	Completed bool
}

// Ingest shows message on the on-screen timeline t.
//
// A reader scrolled up into the history is reading, not watching the tail:
// the message settles at once, without a reveal, and the scroll offset grows
// by the rows it added so the rows on screen stay put. Otherwise the message
// joins the reveal queue. Reveals the queue completes to make room settle,
// and a message the queue completes at once (motion off) settles too.
func (s *Service) Ingest(t Store, message twitch.ChatMessage, view View) Result {
	if t.ScrollOffset() > 0 {
		keepPlace(t, view, func() { t.AppendSettled(message) })
		return Result{}
	}
	id := s.nextRevealID(message)
	enqueued := t.Reveals().Enqueue(id, view.RenderRows(message))
	settleCompleted(t, enqueued.Overflow, view)
	if enqueued.Complete != nil {
		t.AppendSettled(message)
		return Result{}
	}
	if enqueued.Queued {
		t.QueueReveal(id, message)
		return Result{RevealQueued: true}
	}
	return Result{}
}

// Settle adds message to t's settled history at once, without a reveal. A
// reader scrolled up keeps their place, measured by rows.
func (s *Service) Settle(t Store, message twitch.ChatMessage, rows RowCounter) {
	keepPlace(t, rows, func() { t.AppendSettled(message) })
}

// AdvanceReveals moves t's reveals in flight one tick and settles the ones
// that finished. A reader scrolled up keeps their place, measured by rows.
func (s *Service) AdvanceReveals(t Store, rows RowCounter) Advance {
	queue := t.Reveals()
	if queue == nil || queue.Len() == 0 {
		return Advance{}
	}
	advanced := queue.Advance()
	settleCompleted(t, advanced.Completed, rows)
	return Advance{Changed: advanced.Changed, Completed: len(advanced.Completed) > 0}
}

func (s *Service) nextRevealID(message twitch.ChatMessage) string {
	s.revealSeq++
	base := message.ID
	if base == "" {
		base = "message"
	}
	return fmt.Sprintf("%s/%d", base, s.revealSeq)
}

// settleCompleted moves finished reveals from the animating set into the
// settled history. A reveal no longer animating (a CLEARCHAT dropped it)
// settles nothing. The batch shifts the scroll offset once, by its total
// row delta, so the rows are counted twice per batch, not per reveal.
func settleCompleted(t Store, completed []reveal.CompletedReveal, rows RowCounter) {
	if len(completed) == 0 {
		return
	}
	keepPlace(t, rows, func() {
		for _, done := range completed {
			if message, ok := t.SettleReveal(done.ID); ok {
				t.AppendSettled(message)
			}
		}
	})
}

// keepPlace runs change and, when the reader is scrolled up, grows the
// scroll offset by the rows change added, so the rows on screen stay put.
// The offset counts from the bottom, so new rows at the tail would otherwise
// push the reader's place up the screen.
func keepPlace(t Store, rows RowCounter, change func()) {
	if t.ScrollOffset() <= 0 {
		change()
		return
	}
	before := rows.RowCount()
	change()
	t.SetScrollOffset(max(t.ScrollOffset()+rows.RowCount()-before, 0))
}
