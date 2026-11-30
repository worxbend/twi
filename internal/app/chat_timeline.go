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
// activeMessages naming the same reveals. traits is parallel to messages and
// activeTraits to activeMessages; both are classified at ingest.
// mentionLogin is the login they were classified against, and a different
// one is the only reason to recompute them. The rules that decide what goes
// in live in the timeline package, which reaches this storage through its
// Store and Moderated interfaces.
type chatTimeline struct {
	messages       []twitch.ChatMessage
	traits         []messageTraits
	headGroupSeq   int // chatGroupCounter number of messages[0]
	activeOrder    []string
	activeMessages map[string]twitch.ChatMessage
	activeTraits   map[string]messageTraits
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
	version       uint64
	mentionLogin  string
	mentionTarget string
	mentionReady  bool
	// rawTags holds IRC tags for the newest settled messages, keyed by
	// message ID. The message itself drops the map so a full scrollback
	// does not retain one tag map per row. An empty ID cannot be keyed
	// and keeps its map on the message.
	rawTags     map[string]map[string]string
	rawTagOrder []string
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
	t.traits = nil
	t.rawTags = nil
	t.rawTagOrder = nil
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
	t.activeTraits = make(map[string]messageTraits)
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
	t.traits = nil
	t.reclassify()
	t.parkSettledRawTags()
	t.bump()
	if t.viewport != nil {
		t.viewport.Invalidate()
	}
}

// AppendSettled adds message to the settled history and trims it to the
// scrollback limit.
func (t *chatTimeline) AppendSettled(message twitch.ChatMessage) {
	t.messages = append(t.messages, message)
	last := &t.messages[len(t.messages)-1]
	t.traits = append(t.traits, classifyMessage(*last, t.mentionTarget))
	t.parkRawTags(last)
	t.bump()
	drop := t.trimScrollback(t.scrollback)
	t.noteViewportAppend(drop)
}

// syncMentionLogin classifies the channel against login. The same login
// returns false and does not walk the backlog.
func (t *chatTimeline) syncMentionLogin(login string) bool {
	if t == nil || (t.mentionReady && t.mentionLogin == login) {
		return false
	}
	t.mentionLogin = login
	t.mentionTarget = timeline.MentionTarget(login)
	t.mentionReady = true
	t.reclassify()
	return true
}

func (t *chatTimeline) reclassify() {
	if t == nil {
		return
	}
	// A matching traits slice was classified while tags were still on the
	// message. Only the mention bit depends on the login, and the tag map
	// may already have moved off the message.
	if len(t.traits) != len(t.messages) {
		t.traits = classifyMessages(t.messages, t.mentionTarget)
	} else {
		retargetMentions(t.traits, t.messages, t.mentionTarget)
	}
	next := make(map[string]messageTraits, len(t.activeMessages))
	for id, message := range t.activeMessages {
		next[id] = classifyMessage(message, t.mentionTarget)
	}
	t.activeTraits = next
}

func classifyMessages(messages []twitch.ChatMessage, target string) []messageTraits {
	traits := make([]messageTraits, len(messages))
	for i := range messages {
		traits[i] = classifyMessage(messages[i], target)
	}
	return traits
}

func retargetMentions(traits []messageTraits, messages []twitch.ChatMessage, target string) {
	for i := range messages {
		traits[i] &^= traitMentionsSelf
		if timeline.MessageMentionsTarget(messages[i], target) {
			traits[i] |= traitMentionsSelf
		}
	}
}

// retainedRawTagMessages is how many settled messages keep IRC tags for
// inspect. Older rows keep the classified error bit and drop the map.
// PERF-022 measured 20 tags on a full scrollback at +51% retained bytes
// per channel, over the 25% line that justifies dropping the rest.
const retainedRawTagMessages = 200

func (t *chatTimeline) parkSettledRawTags() {
	for i := range t.messages {
		t.parkRawTags(&t.messages[i])
	}
}

func (t *chatTimeline) parkRawTags(message *twitch.ChatMessage) {
	if t == nil || message == nil || message.ID == "" || len(message.RawTags) == 0 {
		return
	}
	if t.rawTags == nil {
		t.rawTags = make(map[string]map[string]string)
	}
	if _, exists := t.rawTags[message.ID]; !exists {
		t.rawTagOrder = append(t.rawTagOrder, message.ID)
	}
	t.rawTags[message.ID] = message.RawTags
	message.RawTags = nil
	t.dropOldestRawTags()
}

func (t *chatTimeline) dropOldestRawTags() {
	excess := len(t.rawTagOrder) - retainedRawTagMessages
	if excess <= 0 {
		return
	}
	for _, id := range t.rawTagOrder[:excess] {
		delete(t.rawTags, id)
	}
	kept := make([]string, len(t.rawTagOrder)-excess)
	copy(kept, t.rawTagOrder[excess:])
	t.rawTagOrder = kept
}

func (t *chatTimeline) dropRawTags(id string) {
	if t == nil || id == "" || len(t.rawTags) == 0 {
		return
	}
	if _, ok := t.rawTags[id]; !ok {
		return
	}
	delete(t.rawTags, id)
	for i, existing := range t.rawTagOrder {
		if existing != id {
			continue
		}
		t.rawTagOrder = append(t.rawTagOrder[:i], t.rawTagOrder[i+1:]...)
		return
	}
}

func (t *chatTimeline) tagsForInspect(message twitch.ChatMessage) map[string]string {
	if len(message.RawTags) > 0 {
		return message.RawTags
	}
	if t == nil {
		return nil
	}
	return t.rawTags[message.ID]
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
		t.dropRawTags(message.ID)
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
		t.dropRawTags(t.messages[index].ID)
	}
	copy(t.messages[index:], t.messages[index+1:])
	t.messages = t.messages[:len(t.messages)-1]
	copy(t.traits[index:], t.traits[index+1:])
	t.traits = t.traits[:len(t.traits)-1]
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
