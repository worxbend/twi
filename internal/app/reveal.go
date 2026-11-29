package app

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

type revealTickMsg struct{}

func (m *shellModel) nextRevealID(message twitch.ChatMessage) string {
	m.nextReveal++
	base := message.ID
	if base == "" {
		base = "message"
	}
	return fmt.Sprintf("%s/%d", base, m.nextReveal)
}

// completeReveals moves finished reveals of the given channel state from the
// animating set into the static backlog. The scroll-preservation math only
// applies to the active channel: it is computed from the visible row count,
// which is the active channel's. Non-active channels already accept new
// backlog rows without adjusting their saved scroll offset (see applyMessage),
// so completed reveals there behave the same way. The batch shifts the offset
// once by its total row delta, so the backlog is counted twice per batch.
func (m *shellModel) completeReveals(state *channelState, completed []reveal.CompletedReveal) {
	preserveScrolledView := len(completed) > 0 && state == m.activeChannelState() && state.timeline.scrollOffset > 0
	beforeRows := 0
	if preserveScrolledView {
		beforeRows = m.chatRowCount(m.layout())
	}
	for _, reveal := range completed {
		message, ok := state.timeline.settleReveal(reveal.ID)
		if !ok {
			continue
		}
		m.appendStaticMessage(message, false)
	}
	if preserveScrolledView {
		state.timeline.scrollOffset = clampMin(state.timeline.scrollOffset+m.chatRowCount(m.layout())-beforeRows, 0)
	}
}

// revealQueueStates lists every channel state that can hold a reveal queue:
// the empty-state placeholder (when it exists) plus every joined channel. The
// reveal tick walks all of them so a reveal queued just before a channel
// switch still completes instead of stalling until the channel is revisited.
func (m shellModel) revealQueueStates() []*channelState {
	if m.channels == nil {
		return nil
	}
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
func (m shellModel) hasPendingReveals() bool {
	_, pending := revealTickStep(m.revealQueueStates())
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
func (m *shellModel) scheduleRevealTick() tea.Cmd {
	if m.frames.revealTickScheduled {
		return nil
	}
	step, pending := revealTickStep(m.revealQueueStates())
	if !pending {
		return nil
	}
	m.frames.revealTickScheduled = true
	return tea.Tick(step, func(time.Time) tea.Msg {
		return revealTickMsg{}
	})
}

func (m *shellModel) refreshActiveRevealRows() {
	state := m.activeChannelState()
	if state.timeline.revealQueue == nil || state.timeline.revealQueue.Len() == 0 {
		return
	}
	layout := m.layout()
	rowWidth := m.chatMessageContentWidth(layout)
	for _, id := range state.timeline.activeOrder {
		message, ok := state.timeline.activeMessages[id]
		if !ok {
			continue
		}
		state.timeline.revealQueue.ReplaceRows(id, render.Rows(message, m.messageRenderOptions(rowWidth, message, m.continuesActiveGroup(message))))
	}
}
