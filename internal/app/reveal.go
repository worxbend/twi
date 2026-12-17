package app

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/timeline"
)

type revealTickMsg struct{}

// onRevealTick moves the per-character reveals one step. The tick clears the
// "already scheduled" flag it was armed with and asks for the next one while
// reveals are still in flight, so only one is ever in flight.
func onRevealTick(m *shellModel) tea.Cmd {
	m.frames.revealTickScheduled = false
	changed, completed := advanceReveals(m)
	// A tick that revealed and completed nothing leaves the row count,
	// and so the scroll bounds, as they were (PERF-008).
	if changed || completed {
		m.after.clampScroll = true
	}
	if hasPendingReveals(*m) {
		return scheduleRevealTick(m)
	}
	if changed {
		m.after.assetLookups = true
	}
	return nil
}

// advanceReveals moves every channel's reveals one tick, not just the
// active channel's: a reveal still in flight when the user switches channel
// would otherwise never complete or reschedule its tick. Only the active
// channel is on screen, so only its reader keeps their place by rows.
func advanceReveals(m *shellModel) (changed, completed bool) {
	active := activeChannelState(*m)
	for _, state := range revealQueueStates(*m) {
		var rows timeline.RowCounter = offscreenRows{}
		if state == active {
			rows = chatTimelineView{m}
		}
		advanced := m.timelines.AdvanceReveals(&state.timeline, rows)
		changed = changed || advanced.Changed
		completed = completed || advanced.Completed
	}
	return changed, completed
}

// revealQueueStates lists every channel state that can hold a reveal queue:
// the empty-state placeholder (when it exists) plus every joined channel. The
// reveal tick walks all of them so a reveal queued just before a channel
// switch still completes instead of stalling until the channel is revisited.
func revealQueueStates(m shellModel) []*channelState {
	states := make([]*channelState, 0, len(m.channels.states)+1)
	if m.channels.placeholder != nil {
		states = append(states, m.channels.placeholder)
	}
	for _, state := range m.channels.states {
		states = append(states, state)
	}
	return states
}

// hasPendingReveals reports whether any channel still has reveals in flight.
func hasPendingReveals(m shellModel) bool {
	_, pending := revealTickStep(revealQueueStates(m))
	return pending
}

// revealTickStep returns the reveal timer's period, and false when no state
// has a reveal in flight. The period is the reveals' own step, so reduced
// motion does not wake the model on ticks that have nothing new to show
// (PERF-008). Every queue is built from the one channel animation config, so
// the first queue in flight speaks for all of them.
func revealTickStep(states []*channelState) (time.Duration, bool) {
	for _, state := range states {
		if state.timeline.revealQueue != nil && state.timeline.revealQueue.Len() > 0 {
			return state.timeline.revealQueue.TickInterval(), true
		}
	}
	return 0, false
}

// scheduleRevealTick arms the per-character reveal timer. It stays armed only
// while some channel has reveals in flight (revealTickStep), and the
// revealTickScheduled flag keeps scheduling idempotent.
func scheduleRevealTick(m *shellModel) tea.Cmd {
	if m.frames.revealTickScheduled {
		return nil
	}
	step, pending := revealTickStep(revealQueueStates(*m))
	if !pending {
		return nil
	}
	m.frames.revealTickScheduled = true
	return tea.Tick(step, func(time.Time) tea.Msg {
		return revealTickMsg{}
	})
}

func refreshRevealRows(m *shellModel, state *channelState, onlyDeleted bool) {
	if state == nil || state.timeline.revealQueue == nil || state.timeline.revealQueue.Len() == 0 {
		return
	}
	state.timeline.syncMentionLogin(m.settings.identity.Login)
	if len(state.timeline.traits) != len(state.timeline.messages) {
		state.timeline.reclassify()
	}
	paneOpts := renderOptions(*m, chatMessageContentWidth(*m, m.layout()))
	now := chatMetaNow(*m)
	var previous chatGroupIdentity
	hasPrevious := false
	for i, message := range slices.Backward(state.timeline.messages) {
		if state.messageFilters.Matches(state.timeline.traits[i]) {
			previous, hasPrevious = chatGroupIdentityOf(message), true
			break
		}
	}
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok {
			continue
		}
		identity := chatGroupIdentityOf(message)
		continues := hasPrevious && chatGroupIdentityEqual(identity, previous)
		if state.messageFilters.Matches(state.timeline.activeTraits[id]) {
			previous, hasPrevious = identity, true
		}
		if onlyDeleted && !message.Deleted {
			continue
		}
		opts := paneOpts
		opts.ContinuesGroup = continues
		opts.Meta = authorMetaAt(state, now, message)
		rows := renderRows(message, opts)
		state.timeline.rowCache.seed(message, opts, rows)
		state.timeline.revealQueue.ReplaceRows(id, rows)
	}
}
