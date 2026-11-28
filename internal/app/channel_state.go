package app

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

type channelStateSet struct {
	order           []string
	active          string
	states          map[string]*channelState
	animationConfig animation.Config
	clock           animation.Clock
	// scrollbackLimit caps retained messages per channel. Nonpositive inputs
	// use the configured default.
	scrollbackLimit int
	// placeholder backs the no-channels-open empty state. It is never in
	// order or states, so it cannot be joined, switched to, or shown in the
	// sidebar; it exists only so every view and key handler still has a
	// *channelState to read from while nothing is open.
	placeholder *channelState
}

type channelState struct {
	name           string
	status         ConnectionState
	messages       []twitch.ChatMessage
	headGroupSeq   int // chatGroupCounter number of messages[0]
	scrollOffset   int
	messageFilters messageFilterSet
	revealQueue    *animation.Queue
	roster         *chatterRoster
	// selfBadges/selfDisplayName/selfColor mirror the latest USERSTATE for
	// this channel: the authenticated user's own identity, which their local
	// echo has no other source for.
	selfBadges             []twitch.Badge
	selfDisplayName        string
	selfColor              string
	activeOrder            []string
	activeMessages         map[string]twitch.ChatMessage
	localEchoes            map[string]struct{}
	unread                 int
	composerText           string
	replyTo                *composerReplyContext
	activeSend             *queuedComposerSend
	sendQueue              []queuedComposerSend
	sendState              composerSendState
	sendFeedback           string
	broadcasterID          string
	broadcasterIDRequested bool
	live                   bool
	liveStatusKnown        bool
	liveSince              time.Time
	viewerCount            int
}

func newChannelStateSet(channels []string, animationConfig animation.Config, clock animation.Clock, scrollbackLimit int) *channelStateSet {
	if scrollbackLimit <= 0 {
		scrollbackLimit = config.DefaultScrollbackLimit
	}
	set := &channelStateSet{
		states:          make(map[string]*channelState),
		animationConfig: animationConfig,
		clock:           clock,
		scrollbackLimit: scrollbackLimit,
	}
	for _, channel := range channels {
		set.ensure(channel)
	}
	return set
}

// empty reports whether no channel is open, which is a normal startup state:
// `twi chat` without --channel/--channels launches here and waits for the
// /channels picker.
func (s *channelStateSet) empty() bool {
	return s == nil || len(s.order) == 0
}

func (s *channelStateSet) activeState() *channelState {
	if s == nil {
		return nil
	}
	if s.empty() {
		return s.emptyState()
	}
	return s.ensure(s.active)
}

// emptyState lazily builds the placeholder used while nothing is open. It is
// rebuilt on demand rather than at construction so the common case (channels
// configured up front) allocates nothing extra.
func (s *channelStateSet) emptyState() *channelState {
	if s.placeholder == nil {
		s.placeholder = s.newState("")
	}
	return s.placeholder
}

func (s *channelStateSet) activeName() string {
	if s.empty() {
		return ""
	}
	if state := s.activeState(); state != nil {
		return state.name
	}
	return ""
}

// open joins a channel and makes it active, returning false when it was
// already open and active. Reopening an already-open channel just switches
// to it, so the picker never creates duplicates.
func (s *channelStateSet) open(channel string) bool {
	if s == nil || normalizeChannelName(channel) == "" {
		return false
	}
	state := s.ensure(channel)
	if state == nil {
		return false
	}
	// ensure() already made it active if this was the first channel, in
	// which case setActive reports no change but the set did change.
	if s.active == channelKey(state.name) {
		state.unread = 0
		return true
	}
	return s.setActive(state.name)
}

// close removes a channel from the set. When the closed channel was active,
// focus moves to its neighbor so the sidebar selection stays where the eye
// already is; closing the last channel leaves the set empty.
func (s *channelStateSet) close(channel string) bool {
	if s == nil {
		return false
	}
	key := channelKey(channel)
	index := -1
	for i, existing := range s.order {
		if existing == key {
			index = i
			break
		}
	}
	if index < 0 {
		return false
	}
	s.order = append(s.order[:index], s.order[index+1:]...)
	delete(s.states, key)
	if s.active != key {
		return true
	}
	if len(s.order) == 0 {
		s.active = ""
		return true
	}
	if index >= len(s.order) {
		index = len(s.order) - 1
	}
	s.active = s.order[index]
	if state := s.states[s.active]; state != nil {
		state.unread = 0
	}
	return true
}

func (s *channelStateSet) ensure(channel string) *channelState {
	if s == nil {
		return nil
	}
	name := normalizeChannelName(channel)
	if name == "" {
		name = normalizeChannelName(s.active)
	}
	// An unnamed channel with nothing active is the empty state, not a
	// channel to invent a name for.
	if name == "" {
		return s.emptyState()
	}
	key := channelKey(name)
	if state, ok := s.states[key]; ok {
		return state
	}
	state := s.newState(name)
	s.states[key] = state
	s.order = append(s.order, key)
	if s.active == "" {
		s.active = key
	}
	return state
}

func (s *channelStateSet) newState(name string) *channelState {
	return &channelState{
		name:           name,
		status:         ConnectionState{Status: ConnectionDisconnected, Channel: name},
		revealQueue:    animation.NewQueue(s.animationConfig, s.clock),
		roster:         newChatterRoster(),
		activeMessages: make(map[string]twitch.ChatMessage),
		localEchoes:    make(map[string]struct{}),
	}
}

func (s *channelStateSet) setActive(channel string) bool {
	state := s.ensure(channel)
	if state == nil {
		return false
	}
	key := channelKey(state.name)
	if s.active == key {
		state.unread = 0
		return false
	}
	s.active = key
	state.unread = 0
	return true
}

func (s *channelStateSet) switchBy(delta int) bool {
	if s == nil || len(s.order) <= 1 || delta == 0 {
		return false
	}
	active := 0
	for i, key := range s.order {
		if key == s.active {
			active = i
			break
		}
	}
	next := (active + delta) % len(s.order)
	if next < 0 {
		next += len(s.order)
	}
	return s.setActive(s.states[s.order[next]].name)
}

func (s *channelStateSet) applyMessage(message twitch.ChatMessage) (*channelState, bool) {
	state := s.ensure(message.Channel)
	if state == nil {
		return nil, false
	}
	message.Channel = state.name
	state.roster.observeMessage(message)
	inactive := channelKey(state.name) != s.active
	if inactive {
		state.messages = append(state.messages, message)
		state.trimScrollback(s.scrollbackLimit)
		state.unread++
		return state, false
	}
	return state, true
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
func (s *channelState) trimScrollback(limit int) {
	if limit <= 0 {
		limit = config.DefaultScrollbackLimit
	}
	if s == nil || len(s.messages) <= limit+scrollbackTrimMargin(limit) {
		return
	}
	drop := len(s.messages) - limit
	s.forgetHead(drop)
	// Reslice into a fresh backing array rather than sliding in place: the
	// old array keeps every dropped message alive otherwise, which defeats
	// the point of trimming on a long stream.
	kept := make([]twitch.ChatMessage, limit)
	copy(kept, s.messages[drop:])
	s.messages = kept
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

// applyMembership folds a JOIN/PART into the target channel's roster and
// returns the affected state so the caller can log the event.
func (s *channelStateSet) applyMembership(event twitch.MembershipEvent) *channelState {
	if s == nil {
		return nil
	}
	state := s.ensure(event.Channel)
	if state == nil {
		return nil
	}
	state.roster.observeMembership(event)
	return state
}

// applyConnectionState sets the status of the channel state.Channel names,
// or of every open channel when it names none. The empty state takes an
// unnamed status while nothing is open.
func (s *channelStateSet) applyConnectionState(state ConnectionState) *channelState {
	if state.Channel != "" {
		return s.applyConnectionStateTo(state)
	}
	var first *channelState
	for _, key := range s.order {
		ch := s.states[key]
		if ch == nil {
			continue
		}
		next := state
		next.Channel = ch.name
		ch.status = next
		if first == nil {
			first = ch
		}
	}
	if first != nil {
		return first
	}
	placeholder := s.emptyState()
	placeholder.status = state
	return placeholder
}

func (s *channelStateSet) totalUnread() int {
	total := 0
	if s == nil {
		return total
	}
	for _, state := range s.states {
		total += state.unread
	}
	return total
}

func (s *channelStateSet) channelNames() []string {
	if s == nil {
		return nil
	}
	names := make([]string, 0, len(s.order))
	for _, key := range s.order {
		if state := s.states[key]; state != nil {
			names = append(names, state.name)
		}
	}
	return names
}

func configuredChannels(primary string, configured []string) []string {
	channels := make([]string, 0, len(configured)+1)
	seen := make(map[string]bool)
	add := func(channel string) {
		name := normalizeChannelName(channel)
		if name == "" {
			return
		}
		key := channelKey(name)
		if seen[key] {
			return
		}
		seen[key] = true
		channels = append(channels, name)
	}
	add(primary)
	for _, channel := range configured {
		add(channel)
	}
	return channels
}

// markMessageDeleted marks every message matching pred as deleted, in both the
// settled history and the messages still being revealed. Twitch tells clients
// to hide a message after the fact (a moderator delete, a timeout, a ban), and
// the renderer decides what a deleted message looks like, so nothing is
// dropped here.
func (s *channelState) markMessageDeleted(pred func(twitch.ChatMessage) bool) {
	if s == nil || pred == nil {
		return
	}
	for i := range s.messages {
		if pred(s.messages[i]) {
			s.messages[i].Deleted = true
		}
	}
	for id, msg := range s.activeMessages {
		if pred(msg) {
			msg.Deleted = true
			s.activeMessages[id] = msg
		}
	}
}

// removeActiveRevealID drops one ID from the reveal order. activeOrder is the
// list of messages currently animating in; taking an ID out of it stops that
// message from being drawn as an in-progress reveal.
func (s *channelState) removeActiveRevealID(id string) {
	if s == nil {
		return
	}
	for i, activeID := range s.activeOrder {
		if activeID != id {
			continue
		}
		copy(s.activeOrder[i:], s.activeOrder[i+1:])
		s.activeOrder = s.activeOrder[:len(s.activeOrder)-1]
		return
	}
}

// removeLocalEcho deletes the optimistic copy of a message this client showed
// before Twitch confirmed it, whether that copy already settled into the
// history or is still revealing. It reports whether anything was removed, so
// the caller can tell an echo that was replaced from one that was never there.
func (s *channelState) removeLocalEcho(id string) bool {
	if s == nil || id == "" {
		return false
	}
	if _, ok := s.localEchoes[id]; !ok {
		return false
	}
	delete(s.localEchoes, id)
	for i, message := range s.messages {
		if message.ID == id {
			s.removeMessageAt(i)
			return true
		}
	}
	for _, activeID := range s.activeOrder {
		message, ok := s.activeMessages[activeID]
		if ok && message.ID == id {
			delete(s.activeMessages, activeID)
			s.removeActiveRevealID(activeID)
			return true
		}
	}
	return false
}

// drainUnsentComposerSends empties the queue of messages waiting to be sent and
// returns their text, newest last, together with the reply context they shared
// (nil when they did not all share one). Callers use it to put a failed batch
// back in front of the user instead of losing what they typed.
func (s *channelState) drainUnsentComposerSends(active queuedComposerSend) ([]string, *composerReplyContext) {
	if s == nil {
		return nil, nil
	}
	texts := make([]string, 0, len(s.sendQueue)+1)
	texts = append(texts, active.restoreText())
	for _, queued := range s.sendQueue {
		texts = append(texts, queued.restoreText())
	}
	reply := commonReplyContext(active, s.sendQueue)
	s.sendQueue = nil
	return texts, reply
}

// restoreComposerText puts recovered text back into the composer, ahead of
// anything the user has typed since. Empty pieces are dropped, and a single
// space joins what is left, so a restored draft reads as one line.
func (s *channelState) restoreComposerText(texts ...string) {
	if s == nil {
		return
	}
	text := strings.TrimSpace(strings.Join(texts, " "))
	if text == "" {
		return
	}
	if strings.TrimSpace(s.composerText) == "" {
		s.composerText = text
		return
	}
	s.composerText = text + " " + s.composerText
}

// normalizeChannelName and channelKey defer to internal/twitch so the UI, the
// config loader and the IRC client all agree on what a channel name is.
// normalizeChannelName keeps the user's capitals because it feeds what is shown
// on screen; channelKey lower-cases because it decides identity.
func normalizeChannelName(channel string) string {
	return twitch.NormalizeChannel(channel)
}

func channelKey(channel string) string {
	return twitch.ChannelKey(channel)
}
