package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

const maxActivityEntries = 200

// maxSeenFollowerIDs bounds the follower-diff set. Only the latest
// 25-follower page is ever diffed against it, so once the set has grown far
// past a page it is cleared and reseeded rather than kept for the whole
// session.
const maxSeenFollowerIDs = 4096

// activityKind coarsely categorizes an activity log entry for potential
// future filtering/styling. Twitch's IRC system events (raids, subs, gift
// subs, etc.) map to activityIRCEvent; new followers map to activityFollow
// (detected by polling and diffing Get Channel Followers, since Twitch only
// pushes follow events through EventSub - a separate WebSocket push API -
// not IRC or any plain polling endpoint with real-time semantics); cheers
// map to activityCheer (detected from a PRIVMSG's "bits" tag, since Twitch
// sends cheers as ordinary chat messages, not a USERNOTICE); and stream
// live/offline transitions map to activityStreamStatus (detected by polling
// and diffing Get Streams, the same status the LIVE/OFFLINE status-bar
// badge already uses).
type activityKind string

const (
	activityFollow       activityKind = "follow"
	activityIRCEvent     activityKind = "irc_event"
	activityClip         activityKind = "clip"
	activityCheer        activityKind = "cheer"
	activityStreamStatus activityKind = "stream_status"
	activityMembership   activityKind = "membership"
	activityChannel      activityKind = "channel"
)

// membershipActivityBurst is the number of membership entries twi will log in
// one burst window before collapsing the rest into a single summary row.
// Twitch delivers JOINs in large batches on connect - logging each one would
// bury every other activity kind under hundreds of "x joined" rows.
const membershipActivityBurst = 5

// membershipBurstWindow is how close together membership events must arrive
// to count as one burst.
const membershipBurstWindow = 2 * time.Second

// activityEntry is one row in the activity log column.
type activityEntry struct {
	Kind    activityKind
	Channel string
	Text    string
	At      time.Time
}

// recordMessage appends an activity log entry for a Twitch
// system event twi already classifies for desktop notifications (raid, sub,
// resub, gift sub, etc. - see systemNotificationFromMessage/systemEventLabel
// in system_notification.go), or for a cheer (a plain chat message carrying
// a "bits" tag, which systemNotificationFromMessage never classifies since
// it isn't a USERNOTICE). Any other plain chat message produces no activity
// entry.
func (a *activityLog) recordMessage(message twitch.ChatMessage) {
	at := message.Timestamp
	if at.IsZero() {
		at = time.Now()
	}

	if message.Bits > 0 {
		a.add(activityEntry{
			Kind:    activityCheer,
			Channel: twitch.NormalizeChannel(message.Channel),
			Text:    cheerActivityText(message),
			At:      at,
		})
	}

	notification, ok := systemNotificationFromMessage(message)
	if !ok {
		return
	}
	// "system" is twi's own catch-all for MessageTypeSystem placeholders
	// (e.g. mock-mode banners); it isn't a real Twitch event worth logging.
	if strings.EqualFold(notification.EventID, "system") {
		return
	}
	a.add(activityEntry{
		Kind:    activityIRCEvent,
		Channel: notification.Channel,
		Text:    systemNotificationSummary(notification),
		At:      at,
	})
}

func cheerActivityText(message twitch.ChatMessage) string {
	name := message.AuthorLabel()
	if name == "" {
		name = "someone"
	}
	unit := "bits"
	if message.Bits == 1 {
		unit = "bit"
	}
	return fmt.Sprintf("%s cheered %d %s", name, message.Bits, unit)
}

// applyMembershipEvent folds a JOIN/PART into the target channel's roster and
// logs it in the activity column.
func (m *shellModel) applyMembershipEvent(event twitch.MembershipEvent) {
	state := m.channels.applyMembership(event)
	if state == nil {
		return
	}
	m.activity.recordMembership(state.name, event)
}

// recordMembership logs a JOIN/PART in channel.
//
// Bursts are collapsed: Twitch sends membership for everyone already in the
// channel immediately after connecting, so the first few are logged
// individually and the remainder of the burst becomes one rolling
// "N more joined" row that is rewritten in place.
func (a *activityLog) recordMembership(channel string, event twitch.MembershipEvent) {
	at := event.At
	if at.IsZero() {
		at = time.Now()
	}
	login := strings.TrimSpace(event.Login)
	if login == "" {
		return
	}

	if at.Sub(a.membershipBurstAt) > membershipBurstWindow {
		a.membershipBurstCount = 0
		a.membershipBurstIndex = -1
	}
	a.membershipBurstAt = at
	a.membershipBurstCount++

	if a.membershipBurstCount <= membershipActivityBurst {
		verb := "joined"
		if event.Type == twitch.MembershipPart {
			verb = "left"
		}
		a.add(activityEntry{
			Kind:    activityMembership,
			Channel: channel,
			Text:    login + " " + verb,
			At:      at,
		})
		return
	}

	collapsed := a.membershipBurstCount - membershipActivityBurst
	summary := activityEntry{
		Kind:    activityMembership,
		Channel: channel,
		Text:    fmt.Sprintf("+%d more joined/left", collapsed),
		At:      at,
	}
	// Rewrite the existing summary row in place while the burst continues so
	// one noisy reconnect costs the log a single line, not hundreds.
	if a.membershipBurstIndex >= 0 && a.membershipBurstIndex < len(a.entries) &&
		a.entries[a.membershipBurstIndex].Kind == activityMembership {
		a.entries[a.membershipBurstIndex] = summary
		return
	}
	a.add(summary)
	a.membershipBurstIndex = len(a.entries) - 1
}

func (a *activityLog) add(entry activityEntry) {
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	a.entries = append(a.entries, entry)
	if len(a.entries) > maxActivityEntries {
		trimmed := len(a.entries) - maxActivityEntries
		a.entries = a.entries[trimmed:]
		// Trimming shifts every index left; keep the in-place membership
		// summary row pointing at the same entry, or drop it if it aged out.
		a.membershipBurstIndex -= trimmed
		if a.membershipBurstIndex < 0 {
			a.membershipBurstIndex = -1
		}
	}
}

// recordNewFollowers diffs the latest Get Channel Followers page
// against the previously seen follower IDs and appends one activity entry
// per newly seen follower, oldest first. The very first poll only
// establishes the seen-set as a baseline; it never floods the log by
// treating every existing follower as "new".
func (a *activityLog) recordNewFollowers(page []broadcast.Follower) {
	hadBaseline := a.seenFollowerIDs != nil
	if !hadBaseline {
		a.seenFollowerIDs = make(map[string]bool, len(page))
	}
	if len(a.seenFollowerIDs) > maxSeenFollowerIDs {
		a.seenFollowerIDs = make(map[string]bool, len(page))
		for _, follower := range page {
			if follower.UserID != "" {
				a.seenFollowerIDs[follower.UserID] = true
			}
		}
		return
	}
	for i := len(page) - 1; i >= 0; i-- {
		follower := page[i]
		if follower.UserID == "" || a.seenFollowerIDs[follower.UserID] {
			continue
		}
		a.seenFollowerIDs[follower.UserID] = true
		if !hadBaseline {
			continue
		}
		name := follower.UserName
		if name == "" {
			name = follower.UserLogin
		}
		a.add(activityEntry{
			Kind: activityFollow,
			Text: name + " followed",
			At:   follower.FollowedAt,
		})
	}
}

// activityLog backs the activity column: the entries it lists, and the
// bookkeeping that keeps them meaningful.
//
// seenFollowerIDs suppresses repeats, because the followers endpoint returns
// the same recent followers on every poll. The membershipBurst fields collapse
// the flood of JOIN/PART lines Twitch delivers in batches into a single
// summarised entry instead of scrolling everything else away.
type activityLog struct {
	entries              []activityEntry
	seenFollowerIDs      map[string]bool
	membershipBurstAt    time.Time
	membershipBurstCount int
	membershipBurstIndex int
}

// newActivityLog returns an empty log with no membership burst open.
func newActivityLog() activityLog {
	// -1 means "no membership burst is being coalesced". Zero would
	// name the first activity row as an open burst before one exists.
	return activityLog{membershipBurstIndex: -1}
}
