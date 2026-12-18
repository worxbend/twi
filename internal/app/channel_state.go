package app

import (
	"time"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

type channelStateSet struct {
	order           []string
	active          string
	states          map[string]*channelState
	animationConfig reveal.Config
	clock           reveal.Clock
	// scrollbackLimit caps retained messages per channel. Nonpositive inputs
	// use the configured default.
	scrollbackLimit int
	// placeholder backs the no-channels-open empty state. It is never in
	// order or states, so it cannot be joined, switched to, or shown in the
	// sidebar; it exists only so every view and key handler still has a
	// *channelState to read from while nothing is open.
	placeholder *channelState
	// ink is the SGR lipgloss would wrap around an already-sized frame.
	// View copies share this set, so the pair survives an Update.
	ink *canvasInk
	// help is the last help strip. It changes with the theme, focus, and
	// size, not with incoming chat, so a steady frame can reuse it.
	help helpMemo
}

// canvasInk is the foreground/background wrap for one theme.
type canvasInk struct {
	fg, bg string
	prefix string
	suffix string
}

type channelState struct {
	name           string
	status         livechat.ConnectionState
	timeline       chatTimeline
	messageFilters timeline.MessageFilterSet
	roster         *timeline.Roster
	self           selfIdentity
	composer       composerDraft
	sending        sendPipeline
	broadcaster    broadcasterRef
	stream         liveStatus
}

// selfIdentity mirrors the latest USERSTATE for one channel: the
// authenticated user's own identity, which their local echo has no other
// source for.
type selfIdentity struct {
	badges      []twitch.Badge
	displayName string
	color       string
}

// broadcasterRef is the channel owner's Twitch user id, once looked up, and
// whether that lookup was already started.
type broadcasterRef struct {
	id        string
	requested bool
}

// liveStatus is the channel's stream state from the latest status poll.
// known stays false until the first poll answers.
type liveStatus struct {
	live        bool
	known       bool
	since       time.Time
	viewerCount int
}

func newChannelStateSet(channels []string, animationConfig reveal.Config, clock reveal.Clock, scrollbackLimit int) *channelStateSet {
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
	if s == nil || twitch.NormalizeChannel(channel) == "" {
		return false
	}
	state := s.ensure(channel)
	if state == nil {
		return false
	}
	// ensure() already made it active if this was the first channel, in
	// which case setActive reports no change but the set did change.
	if s.active == twitch.ChannelKey(state.name) {
		state.timeline.unread = 0
		return true
	}
	return s.setActive(state.name)
}

// part removes a channel from the set. When the parted channel was active,
// focus moves to its neighbor so the sidebar selection stays where the eye
// already is; parting the last channel leaves the set empty.
func (s *channelStateSet) part(channel string) bool {
	if s == nil {
		return false
	}
	key := twitch.ChannelKey(channel)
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
		state.timeline.unread = 0
	}
	return true
}

func (s *channelStateSet) ensure(channel string) *channelState {
	if s == nil {
		return nil
	}
	name := twitch.NormalizeChannel(channel)
	if name == "" {
		name = twitch.NormalizeChannel(s.active)
	}
	// An unnamed channel with nothing active is the empty state, not a
	// channel to invent a name for.
	if name == "" {
		return s.emptyState()
	}
	key := twitch.ChannelKey(name)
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
		name:   name,
		status: livechat.ConnectionState{Status: livechat.ConnectionDisconnected, Channel: name},
		timeline: chatTimeline{
			revealQueue:    reveal.NewQueue(s.animationConfig, s.clock),
			activeMessages: make(map[string]twitch.ChatMessage),
			activeTraits:   make(map[string]timeline.MessageTraits),
			localEchoes:    make(map[string]struct{}),
			scrollback:     s.scrollbackLimit,
			rowCache:       newChatRowCache(),
		},
		roster: timeline.NewRoster(),
	}
}

// ensureViewport returns the channel's chat projection, creating it on the
// first read. An idle channel keeps a nil viewport: the zero value embeds
// two copies of the theme tokens, and a list of quiet channels would retain
// that for every tab it has not drawn. A state built without newState has
// no row cache yet; it gets one here, so every channel draws through the
// viewport. Only a nil state returns nil.
func (s *channelState) ensureViewport() *chatViewport {
	if s == nil {
		return nil
	}
	if s.timeline.rowCache == nil {
		s.timeline.rowCache = newChatRowCache()
	}
	if s.timeline.viewport != nil {
		return s.timeline.viewport
	}
	viewport := &chatViewport{state: s}
	s.timeline.viewport = viewport
	return viewport
}

func (s *channelStateSet) setActive(channel string) bool {
	state := s.ensure(channel)
	if state == nil {
		return false
	}
	key := twitch.ChannelKey(state.name)
	if s.active == key {
		state.timeline.unread = 0
		return false
	}
	s.active = key
	state.timeline.unread = 0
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
	state.roster.ObserveMessage(message)
	inactive := twitch.ChannelKey(state.name) != s.active
	if inactive {
		state.timeline.AppendSettled(message)
		state.timeline.unread++
		return state, false
	}
	return state, true
}

// applyMembership folds a JOIN/PART into the target channel's roster and
// returns the affected state so the caller can log the event. An event for a
// channel that is not open, such as the echo of the account's own PART after
// a close, is dropped and nil is returned.
func (s *channelStateSet) applyMembership(event twitch.MembershipEvent) *channelState {
	state, open := s.lookup(event.Channel)
	if !open {
		return nil
	}
	state.roster.ObserveMembership(event)
	return state
}

func (s *channelStateSet) totalUnread() int {
	total := 0
	if s == nil {
		return total
	}
	for _, state := range s.states {
		total += state.timeline.unread
	}
	return total
}

// channelCount is the number of open channels. It matches channelNames
// without allocating the name slice those counts used to build.
func (s *channelStateSet) channelCount() int {
	if s == nil {
		return 0
	}
	count := 0
	for _, key := range s.order {
		if s.states[key] != nil {
			count++
		}
	}
	return count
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
		name := twitch.NormalizeChannel(channel)
		if name == "" {
			return
		}
		key := twitch.ChannelKey(name)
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
