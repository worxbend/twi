package app

import (
	"github.com/worxbend/twi/internal/app/timeline"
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
	traits         []timeline.MessageTraits
	headGroupSeq   int // chatGroupCounter number of messages[0]
	activeOrder    []string
	activeMessages map[string]twitch.ChatMessage
	activeTraits   map[string]timeline.MessageTraits
	localEchoes    map[string]struct{}
	revealQueue    *reveal.Queue
	scrollOffset   int
	unread         int
	// scrollback caps the settled messages; nonpositive means the default.
	scrollback int
	// rowCache paints settled rows. Nil when a test builds a bare timeline.
	rowCache *chatRowCache
	// viewport is the retained row projection. Nil until the channel is
	// drawn, and nil when a test builds a bare timeline.
	viewport *chatViewport
	// version counts settled-history mutations. The viewport memoizes its
	// row count at one version and rebuilds when they differ, so a second
	// chatRowCount in the same update does not walk the backlog. Reveal
	// frames are not settled history; their rows are read from the queue.
	version uint64
	timelineMeta
}

// timelineMeta is mention classification plus the retained IRC tag index.
// Embedded so chatTimeline stays within the field budget. rawTags holds
// tags for the newest settled messages, keyed by message ID. The message
// itself drops the map so a full scrollback does not retain one tag map
// per row. An empty ID cannot be keyed and keeps its map on the message.
type timelineMeta struct {
	mentionLogin  string
	mentionTarget string
	mentionReady  bool
	rawTags       map[string]map[string]string
	rawTagRing    []string
	rawTagHead    int
	rawTagCount   int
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
	t.rawTags, t.rawTagRing, t.rawTagHead, t.rawTagCount = nil, nil, 0, 0
	t.dropReveals()
	t.scrollOffset = 0
	t.rowCache.clear()
	bumpTimeline(t)
	if t.viewport != nil {
		t.viewport.cleared(t)
	}
}

// dropReveals forgets the reveals in flight. Their queue entries stay, and
// SettleReveal skips them when they complete.
func (t *chatTimeline) dropReveals() {
	t.activeOrder = nil
	t.activeMessages = make(map[string]twitch.ChatMessage)
	t.activeTraits = make(map[string]timeline.MessageTraits)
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
	bumpTimeline(t)
	if t.viewport != nil {
		t.viewport.Invalidate()
	}
}

// AppendSettled adds message to the settled history and trims it to the
// scrollback limit.
func (t *chatTimeline) AppendSettled(message twitch.ChatMessage) {
	t.messages = append(t.messages, message)
	last := &t.messages[len(t.messages)-1]
	t.traits = append(t.traits, timeline.ClassifyMessage(*last, t.mentionTarget))
	parkRawTags(t, last)
	bumpTimeline(t)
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
	next := make(map[string]timeline.MessageTraits, len(t.activeMessages))
	for id, message := range t.activeMessages {
		next[id] = timeline.ClassifyMessage(message, t.mentionTarget)
	}
	t.activeTraits = next
}

func classifyMessages(messages []twitch.ChatMessage, target string) []timeline.MessageTraits {
	traits := make([]timeline.MessageTraits, len(messages))
	for i := range messages {
		traits[i] = timeline.ClassifyMessage(messages[i], target)
	}
	return traits
}

func retargetMentions(traits []timeline.MessageTraits, messages []twitch.ChatMessage, target string) {
	for i := range messages {
		traits[i] &^= timeline.TraitMentionsSelf
		if timeline.MessageMentionsTarget(messages[i], target) {
			traits[i] |= timeline.TraitMentionsSelf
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
		parkRawTags(t, &t.messages[i])
	}
}

func parkRawTags(t *chatTimeline, message *twitch.ChatMessage) {
	if t == nil || message == nil || message.ID == "" || len(message.RawTags) == 0 {
		return
	}
	if t.rawTags == nil {
		t.rawTags = make(map[string]map[string]string)
	}
	if _, exists := t.rawTags[message.ID]; !exists {
		if t.rawTagRing == nil {
			t.rawTagRing = make([]string, retainedRawTagMessages)
		}
		if t.rawTagCount == len(t.rawTagRing) {
			dropOldestRawTags(t)
		}
		t.rawTagRing[(t.rawTagHead+t.rawTagCount)%len(t.rawTagRing)] = message.ID
		t.rawTagCount++
	}
	t.rawTags[message.ID] = message.RawTags
	message.RawTags = nil
}

func dropOldestRawTags(t *chatTimeline) {
	if t.rawTagCount == 0 || len(t.rawTagRing) == 0 {
		return
	}
	delete(t.rawTags, t.rawTagRing[t.rawTagHead])
	t.rawTagRing[t.rawTagHead] = ""
	t.rawTagHead = (t.rawTagHead + 1) % len(t.rawTagRing)
	t.rawTagCount--
}

func dropRawTags(t *chatTimeline, id string) {
	if t == nil || id == "" || len(t.rawTags) == 0 {
		return
	}
	if _, ok := t.rawTags[id]; !ok {
		return
	}
	delete(t.rawTags, id)
	n := len(t.rawTagRing)
	for k := range t.rawTagCount {
		if t.rawTagRing[(t.rawTagHead+k)%n] != id {
			continue
		}
		if k == 0 {
			t.rawTagRing[t.rawTagHead] = ""
			t.rawTagHead = (t.rawTagHead + 1) % n
			t.rawTagCount--
			return
		}
		for j := k; j < t.rawTagCount-1; j++ {
			t.rawTagRing[(t.rawTagHead+j)%n] = t.rawTagRing[(t.rawTagHead+j+1)%n]
		}
		t.rawTagRing[(t.rawTagHead+t.rawTagCount-1)%n] = ""
		t.rawTagCount--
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

func bumpTimeline(t *chatTimeline) {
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
