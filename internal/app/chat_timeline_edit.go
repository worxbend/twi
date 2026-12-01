package app

import (
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func (t *chatTimeline) QueueReveal(id string, message twitch.ChatMessage) {
	t.activeOrder = append(t.activeOrder, id)
	t.activeMessages[id] = message
	if t.activeTraits == nil {
		t.activeTraits = make(map[string]messageTraits)
	}
	t.activeTraits[id] = classifyMessage(message, t.mentionTarget)
}

// SettleReveal takes the reveal id out of the animating set and returns its
// message, or false when id is not animating (a CLEARCHAT dropped it).
func (t *chatTimeline) SettleReveal(id string) (twitch.ChatMessage, bool) {
	message, ok := t.activeMessages[id]
	if !ok {
		return message, false
	}
	delete(t.activeMessages, id)
	delete(t.activeTraits, id)
	t.removeActiveRevealID(id)
	return message, true
}

// last returns the newest message (the last reveal in flight, else the last
// settled one) and reports false when the timeline is empty or visible
// rejects it.
func (t *chatTimeline) last(visible func(twitch.ChatMessage, messageTraits) bool) (twitch.ChatMessage, bool) {
	var message twitch.ChatMessage
	var traits messageTraits
	switch {
	case len(t.activeOrder) > 0:
		id := t.activeOrder[len(t.activeOrder)-1]
		message = t.activeMessages[id]
		traits = t.activeTraits[id]
	case len(t.messages) > 0:
		index := len(t.messages) - 1
		message = t.messages[index]
		traits = t.traits[index]
	default:
		return message, false
	}
	return message, visible(message, traits)
}

// replyable lists the messages a reply can target, settled first and then
// revealing: those with a Twitch id that visible accepts.
func (t *chatTimeline) replyable(visible func(twitch.ChatMessage, messageTraits) bool) []twitch.ChatMessage {
	messages := make([]twitch.ChatMessage, 0, len(t.messages)+len(t.activeOrder))
	for i, message := range t.messages {
		if strings.TrimSpace(message.ID) != "" && visible(message, t.traits[i]) {
			messages = append(messages, message)
		}
	}
	for _, id := range t.activeOrder {
		message, ok := t.activeMessages[id]
		if !ok || strings.TrimSpace(message.ID) == "" || !visible(message, t.activeTraits[id]) {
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
	if len(t.traits) == drop+limit {
		keptTraits := make([]messageTraits, limit)
		copy(keptTraits, t.traits[drop:])
		t.traits = keptTraits
		return drop
	}
	// A timeline built by assigning messages directly has no parallel traits.
	// Classify the messages that remain rather than slicing a short slice.
	t.reclassify()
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
		dropRawTags(t, message.ID)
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
	if index < 0 || index >= len(t.messages) {
		return
	}
	if index == 0 {
		t.forgetHead(1)
	} else {
		dropRawTags(t, t.messages[index].ID)
	}
	copy(t.messages[index:], t.messages[index+1:])
	t.messages = t.messages[:len(t.messages)-1]
	copy(t.traits[index:], t.traits[index+1:])
	t.traits = t.traits[:len(t.traits)-1]
	bumpTimeline(t)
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
	bumpTimeline(t)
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
