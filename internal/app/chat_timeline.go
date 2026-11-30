package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// chatTimeline is one channel's chat history: the settled messages, the
// reveals still animating in, the local echoes waiting for Twitch's copy,
// and the reader's place in it. Only this file assigns messages, activeOrder
// and activeMessages, so the methods below keep activeOrder and
// activeMessages naming the same reveals. The rules that decide what goes
// in live in the timeline package, which reaches this storage through its
// Store and Moderated interfaces.
type chatTimeline struct {
	messages       []twitch.ChatMessage
	headGroupSeq   int // chatGroupCounter number of messages[0]
	activeOrder    []string
	activeMessages map[string]twitch.ChatMessage
	localEchoes    map[string]struct{}
	revealQueue    *reveal.Queue
	scrollOffset   int
	unread         int
	// scrollback caps the settled messages; nonpositive means the default.
	scrollback int
	// rowCache is the channel's row cache, the same pointer as
	// channelState.rowCache. Nil when a test builds a bare timeline.
	rowCache *chatRowCache
	// viewport is the channel's retained row projection, the same pointer as
	// channelState.viewport. Nil when a test builds a bare timeline.
	viewport *chatViewport
	// version counts settled-history mutations. The viewport memoizes its
	// row count at one version and rebuilds when they differ, so a second
	// chatRowCount in the same update does not walk the backlog. Reveal
	// frames are not settled history; their rows are read from the queue.
	version uint64
}

var (
	_ timeline.Store     = (*chatTimeline)(nil)
	_ timeline.Moderated = (*chatTimeline)(nil)
)

// ScrollOffset is how many rows the reader has scrolled up from the tail.
func (t *chatTimeline) ScrollOffset() int { return t.scrollOffset }

// SetScrollOffset moves the reader's place to offset rows above the tail.
func (t *chatTimeline) SetScrollOffset(offset int) { t.scrollOffset = offset }

// Reveals is the queue of the reveals still animating in.
func (t *chatTimeline) Reveals() *reveal.Queue { return t.revealQueue }

// Clear empties the settled history and the reveals in flight and returns
// the view to the live tail, as a CLEARCHAT asks. The reveal queue and the
// local echoes stay: a reveal this orphans completes without reappearing.
// Cached rows drop with the messages, so a reused id cannot show a stale row.
func (t *chatTimeline) Clear() {
	t.messages = nil
	t.dropReveals()
	t.scrollOffset = 0
	t.rowCache.clear()
	t.bump()
	if t.viewport != nil {
		t.viewport.cleared(t)
	}
}

// dropReveals forgets the reveals in flight. Their queue entries stay, and
// SettleReveal skips them when they complete.
func (t *chatTimeline) dropReveals() {
	t.activeOrder = nil
	t.activeMessages = make(map[string]twitch.ChatMessage)
}

// clearLocal drops the channel's retained backlog, its pending reveals and
// its local echoes. It changes only this client's view: nothing is sent to
// Twitch.
func (t *chatTimeline) clearLocal(cfg reveal.Config, clock reveal.Clock) {
	t.Clear()
	t.localEchoes = make(map[string]struct{})
	t.revealQueue = reveal.NewQueue(cfg, clock)
}

// seedSettled replaces the settled history wholesale, for a channel that
// starts with history (the mock source's seeded backlog).
func (t *chatTimeline) seedSettled(messages []twitch.ChatMessage) {
	t.messages = messages
	t.bump()
	if t.viewport != nil {
		t.viewport.Invalidate()
	}
}

// AppendSettled adds message to the settled history and trims it to the
// scrollback limit.
func (t *chatTimeline) AppendSettled(message twitch.ChatMessage) {
	t.messages = append(t.messages, message)
	t.bump()
	drop := t.trimScrollback(t.scrollback)
	t.noteViewportAppend(drop)
}

func (t *chatTimeline) bump() {
	if t == nil {
		return
	}
	t.version++
}

// noteViewportAppend keeps the retained projection aligned with an append
// that may also have trimmed the head. A viewport that is already dirty or
// not yet built learns the change on its next full read.
func (t *chatTimeline) noteViewportAppend(drop int) {
	vp := t.viewport
	if vp == nil || !vp.ready || vp.dirty {
		return
	}
	if drop > 0 {
		vp.TrimHead(drop)
	}
	if vp.dirty || len(t.messages) == 0 {
		return
	}
	vp.Append(&t.messages[len(t.messages)-1])
	vp.noteSynced(t.version)
}

// QueueReveal records message as animating in under id, the id its rows
// were enqueued under in revealQueue.
func (t *chatTimeline) QueueReveal(id string, message twitch.ChatMessage) {
	t.activeOrder = append(t.activeOrder, id)
	t.activeMessages[id] = message
}

// SettleReveal takes the reveal id out of the animating set and returns its
// message, or false when id is not animating (a CLEARCHAT dropped it).
func (t *chatTimeline) SettleReveal(id string) (twitch.ChatMessage, bool) {
	message, ok := t.activeMessages[id]
	if !ok {
		return message, false
	}
	delete(t.activeMessages, id)
	t.removeActiveRevealID(id)
	return message, true
}

// last returns the newest message (the last reveal in flight, else the last
// settled one) and reports false when the timeline is empty or visible
// rejects it.
func (t *chatTimeline) last(visible func(twitch.ChatMessage) bool) (twitch.ChatMessage, bool) {
	var message twitch.ChatMessage
	switch {
	case len(t.activeOrder) > 0:
		message = t.activeMessages[t.activeOrder[len(t.activeOrder)-1]]
	case len(t.messages) > 0:
		message = t.messages[len(t.messages)-1]
	default:
		return message, false
	}
	return message, visible(message)
}

// replyable lists the messages a reply can target, settled first and then
// revealing: those with a Twitch id that visible accepts.
func (t *chatTimeline) replyable(visible func(twitch.ChatMessage) bool) []twitch.ChatMessage {
	messages := make([]twitch.ChatMessage, 0, len(t.messages)+len(t.activeOrder))
	for _, message := range t.messages {
		if strings.TrimSpace(message.ID) != "" && visible(message) {
			messages = append(messages, message)
		}
	}
	for _, id := range t.activeOrder {
		message, ok := t.activeMessages[id]
		if !ok || strings.TrimSpace(message.ID) == "" || !visible(message) {
			continue
		}
		messages = append(messages, message)
	}
	return messages
}

// find returns the message with id, settled or still revealing.
func (t *chatTimeline) find(id string) (twitch.ChatMessage, bool) {
	for _, message := range t.messages {
		if message.ID == id {
			return message, true
		}
	}
	for _, message := range t.activeMessages {
		if message.ID == id {
			return message, true
		}
	}
	return twitch.ChatMessage{}, false
}

// markLocalEcho records id as this client's optimistic copy of a sent
// message, which removeLocalEcho drops once Twitch's own copy arrives.
func (t *chatTimeline) markLocalEcho(id string) {
	if t.localEchoes == nil {
		t.localEchoes = make(map[string]struct{})
	}
	t.localEchoes[id] = struct{}{}
}

// trimScrollback drops the oldest messages once the channel exceeds limit by
// more than a small margin.
//
// Retained messages are re-rendered on every repaint, so an untrimmed buffer
// makes frame time grow without bound over a long session. Trimming from the
// head keeps the newest history, which is the part anyone is reading.
//
// It is called after every appended message, so once a channel is at
// capacity a hard `> limit` threshold would reallocate and copy the whole
// buffer for every single incoming message. Waiting for the buffer to
// overshoot by scrollbackTrimMargin first turns that into an amortized cost:
// still bounded (the buffer never grows past limit+margin), but paid roughly
// once every margin messages instead of on every one.
//
// A non-zero scrollOffset is measured from the bottom of the buffer, so
// dropping from the head does not shift what the viewer is looking at and the
// offset is deliberately left alone. It is only clamped, by the caller's
// clampScroll, once the buffer is short enough that the old offset would
// scroll past the top.
func (t *chatTimeline) trimScrollback(limit int) int {
	if limit <= 0 {
		limit = config.DefaultScrollbackLimit
	}
	if t == nil || len(t.messages) <= limit+scrollbackTrimMargin(limit) {
		return 0
	}
	drop := len(t.messages) - limit
	t.forgetHead(drop)
	// Reslice into a fresh backing array rather than sliding in place: the
	// old array keeps every dropped message alive otherwise, which defeats
	// the point of trimming on a long stream.
	kept := make([]twitch.ChatMessage, limit)
	copy(kept, t.messages[drop:])
	t.messages = kept
	return drop
}

// scrollbackTrimMargin caps how far a channel's buffer may overshoot limit
// before trimScrollback pays to reallocate. It scales with limit so trimming
// still lands on an exact, small buffer for the small limits tests use, while
// giving a real-sized scrollback (thousands of messages) room to batch.
func scrollbackTrimMargin(limit int) int {
	const maxMargin = 128
	margin := limit / 10
	if margin > maxMargin {
		margin = maxMargin
	}
	return margin
}

// forgetHead drops the per-message bookkeeping of messages[:drop] before the
// caller removes them: their local-echo marks, their cached rows, and the
// head group number, which moves on to the group of messages[drop] so it
// keeps its stripe.
func (t *chatTimeline) forgetHead(drop int) {
	for _, message := range t.messages[:drop] {
		delete(t.localEchoes, message.ID)
		t.rowCache.forget(message.ID)
	}
	if drop <= 0 || drop >= len(t.messages) {
		return
	}
	groups := chatGroupCounter{seq: t.headGroupSeq}
	for _, message := range t.messages[:drop+1] {
		t.headGroupSeq = groups.next(message)
	}
}

// removeMessageAt deletes messages[index] in place. Removing the head goes
// through forgetHead, as a trim of one message would.
func (t *chatTimeline) removeMessageAt(index int) {
	if index == 0 {
		t.forgetHead(1)
	}
	copy(t.messages[index:], t.messages[index+1:])
	t.messages = t.messages[:len(t.messages)-1]
	t.bump()
	if t.viewport != nil {
		t.viewport.Invalidate()
	}
}

// MarkDeleted marks every message matching pred as deleted, in both the
// settled history and the messages still being revealed. Twitch tells clients
// to hide a message after the fact (a moderator delete, a timeout, a ban), and
// the renderer decides what a deleted message looks like, so nothing is
// dropped here.
func (t *chatTimeline) MarkDeleted(pred func(twitch.ChatMessage) bool) {
	if t == nil || pred == nil {
		return
	}
	var changed []string
	for i := range t.messages {
		if !pred(t.messages[i]) {
			continue
		}
		if t.messages[i].Deleted {
			continue
		}
		t.messages[i].Deleted = true
		changed = append(changed, t.messages[i].ID)
	}
	for id, msg := range t.activeMessages {
		if !pred(msg) {
			continue
		}
		msg.Deleted = true
		t.activeMessages[id] = msg
	}
	if len(changed) == 0 {
		return
	}
	t.bump()
	if t.viewport == nil {
		return
	}
	for _, id := range changed {
		if id == "" {
			t.viewport.Invalidate()
			return
		}
	}
	if !t.viewport.ready || t.viewport.dirty {
		t.viewport.Invalidate()
		return
	}
	t.viewport.MarkChanged(changed...)
	t.viewport.noteSynced(t.version)
}

// removeActiveRevealID drops one ID from the reveal order. activeOrder is the
// list of messages currently animating in; taking an ID out of it stops that
// message from being drawn as an in-progress reveal.
func (t *chatTimeline) removeActiveRevealID(id string) {
	if t == nil {
		return
	}
	for i, activeID := range t.activeOrder {
		if activeID != id {
			continue
		}
		copy(t.activeOrder[i:], t.activeOrder[i+1:])
		t.activeOrder = t.activeOrder[:len(t.activeOrder)-1]
		return
	}
}

// removeLocalEcho deletes the optimistic copy of a message this client showed
// before Twitch confirmed it, whether that copy already settled into the
// history or is still revealing. It reports whether anything was removed, so
// the caller can tell an echo that was replaced from one that was never there.
func (t *chatTimeline) removeLocalEcho(id string) bool {
	if t == nil || id == "" {
		return false
	}
	if _, ok := t.localEchoes[id]; !ok {
		return false
	}
	delete(t.localEchoes, id)
	for i, message := range t.messages {
		if message.ID == id {
			t.removeMessageAt(i)
			return true
		}
	}
	for _, activeID := range t.activeOrder {
		message, ok := t.activeMessages[activeID]
		if ok && message.ID == id {
			t.SettleReveal(activeID)
			return true
		}
	}
	return false
}
