package app

import "github.com/worxbend/twi/internal/twitch"

// applyMembershipEvent folds a JOIN/PART into the target channel's roster and
// logs it in the activity column.
func applyMembershipEvent(m *shellModel, event twitch.MembershipEvent) {
	state := m.channels.applyMembership(event)
	if state == nil {
		return
	}
	m.activity.RecordMembership(state.name, event)
}
