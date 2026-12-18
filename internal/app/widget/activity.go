package widget

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

const MaxActivityEntries = 200

// MaxSeenFollowerIDs bounds the follower-diff set. Only the latest
// 25-follower page is ever diffed against it, so once the set has grown far
// past a page it is cleared and reseeded rather than kept for the whole
// session.
const MaxSeenFollowerIDs = 4096

// ActivityKind coarsely categorizes an activity log entry for potential
// future filtering/styling. Twitch's IRC system events (raids, subs, gift
// subs, etc.) map to ActivityIRCEvent; new followers map to ActivityFollow
// (detected by polling and diffing Get Channel Followers, since Twitch only
// pushes follow events through EventSub - a separate WebSocket push API -
// not IRC or any plain polling endpoint with real-time semantics); cheers
// map to ActivityCheer (detected from a PRIVMSG's "bits" tag, since Twitch
// sends cheers as ordinary chat messages, not a USERNOTICE); and stream
// live/offline transitions map to ActivityStreamStatus (detected by polling
// and diffing Get Streams, the same status the LIVE/OFFLINE status-bar
// badge already uses).
type ActivityKind string

const (
	ActivityFollow       ActivityKind = "follow"
	ActivityIRCEvent     ActivityKind = "irc_event"
	ActivityClip         ActivityKind = "clip"
	ActivityCheer        ActivityKind = "cheer"
	ActivityStreamStatus ActivityKind = "stream_status"
	ActivityMembership   ActivityKind = "membership"
	ActivityChannel      ActivityKind = "channel"
)

// MembershipActivityBurst is the number of membership entries twi will log in
// one burst window before collapsing the rest into a single summary row.
// Twitch delivers JOINs in large batches on connect - logging each one would
// bury every other activity kind under hundreds of "x joined" rows.
const MembershipActivityBurst = 5

// membershipBurstWindow is how close together membership events must arrive
// to count as one burst.
const membershipBurstWindow = 2 * time.Second

// ActivityEntry is one event in the activity log. Membership is join or
// part on a single membership entry, and empty on a burst summary and on
// every other kind; the column collapses adjacent entries with the same
// Membership in one channel into one row. Actor names who did it (the
// cheerer, subscriber, raider, follower or joining login) so the row can set
// the name apart; it is empty when unknown.
type ActivityEntry struct {
	Kind       ActivityKind
	Channel    string
	Text       string
	At         time.Time
	Membership twitch.MembershipType
	Actor      string
}

// RecordMessage appends an activity log entry for a Twitch
// system event twi already classifies for desktop notifications (raid, sub,
// resub, gift sub, etc. - see SystemNotificationFromMessage and systemEventLabel
// in notification_policy.go), or for a cheer (a plain chat message carrying
// a "bits" tag, which SystemNotificationFromMessage never classifies since
// it isn't a USERNOTICE). Any other plain chat message produces no activity
// entry.
func (a *ActivityLog) RecordMessage(message twitch.ChatMessage) {
	at := message.Timestamp
	if at.IsZero() {
		at = time.Now()
	}

	if message.Bits > 0 {
		a.Add(ActivityEntry{
			Kind:    ActivityCheer,
			Channel: twitch.NormalizeChannel(message.Channel),
			Text:    CheerActivityText(message),
			At:      at,
			Actor:   message.AuthorLabel(),
		})
	}

	notification, ok := SystemNotificationFromMessage(message)
	if !ok {
		return
	}
	// "system" is twi's own catch-all for MessageTypeSystem placeholders
	// (e.g. mock-mode banners); it isn't a real Twitch event worth logging.
	if strings.EqualFold(notification.EventID, "system") {
		return
	}
	actor := message.AuthorLabel()
	a.Add(ActivityEntry{
		Kind:    ActivityIRCEvent,
		Channel: notification.Channel,
		Text:    ircActivityText(notification, actor),
		At:      at,
		Actor:   actor,
	})
}

// ircActivityText is what the activity column says about a Twitch event:
// Twitch's own sentence when it names the actor ("byte_bard subscribed at
// Tier 1."), so the narrow row leads with who did it, else the event's label
// and the sentence ("Announcement: stream starts soon"). It leaves out the
// title's "in #channel": the entry keeps its channel in its own field, shown
// as a tag only on rows from a background channel.
func ircActivityText(notification SystemNotification, actor string) string {
	if actor != "" && strings.Contains(notification.Body, actor) {
		return notification.Body
	}
	notification.Title = systemNotificationTitle(notification.EventID, "", 1)
	return SystemNotificationSummary(notification)
}

func CheerActivityText(message twitch.ChatMessage) string {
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

// RecordMembership logs a JOIN/PART in channel.
//
// Bursts are collapsed: Twitch sends membership for everyone already in the
// channel immediately after connecting, so the first few are logged
// individually and the remainder of the burst becomes one rolling
// "N more joined" row that is rewritten in place.
func (a *ActivityLog) RecordMembership(channel string, event twitch.MembershipEvent) {
	at := event.At
	if at.IsZero() {
		at = time.Now()
	}
	login := strings.TrimSpace(event.Login)
	if login == "" {
		return
	}

	if at.Sub(a.MembershipBurstAt) > membershipBurstWindow {
		a.MembershipBurstCount = 0
		a.MembershipBurstIndex = 0
		a.membershipBurstOpen = false
	}
	a.MembershipBurstAt = at
	a.MembershipBurstCount++

	if a.MembershipBurstCount <= MembershipActivityBurst {
		membership, verb := twitch.MembershipJoin, "joined"
		if event.Type == twitch.MembershipPart {
			membership, verb = twitch.MembershipPart, "left"
		}
		a.Add(ActivityEntry{
			Kind:       ActivityMembership,
			Channel:    channel,
			Text:       login + " " + verb,
			At:         at,
			Membership: membership,
			Actor:      login,
		})
		return
	}

	collapsed := a.MembershipBurstCount - MembershipActivityBurst
	summary := ActivityEntry{
		Kind:    ActivityMembership,
		Channel: channel,
		Text:    fmt.Sprintf("+%d more joined/left", collapsed),
		At:      at,
	}
	// Rewrite the existing summary row in place while the burst continues so
	// one noisy reconnect costs the log a single line, not hundreds.
	if a.membershipBurstOpen && a.MembershipBurstIndex >= 0 && a.MembershipBurstIndex < len(a.Entries) &&
		a.Entries[a.MembershipBurstIndex].Kind == ActivityMembership {
		a.Entries[a.MembershipBurstIndex] = summary
		return
	}
	a.Add(summary)
	a.MembershipBurstIndex = len(a.Entries) - 1
	a.membershipBurstOpen = true
}

func (a *ActivityLog) Add(entry ActivityEntry) {
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	a.Entries = append(a.Entries, entry)
	if len(a.Entries) > MaxActivityEntries {
		trimmed := len(a.Entries) - MaxActivityEntries
		a.Entries = slices.Delete(a.Entries, 0, trimmed)
		// Trimming shifts every index left; keep the in-place membership
		// summary row pointing at the same entry, or drop it if it aged out.
		if a.membershipBurstOpen {
			if a.MembershipBurstIndex < trimmed {
				a.MembershipBurstIndex = 0
				a.membershipBurstOpen = false
			} else {
				a.MembershipBurstIndex -= trimmed
			}
		}
	}
}

// RecordNewFollowers diffs the latest Get Channel Followers page
// against the previously seen follower IDs and appends one activity entry
// per newly seen follower, oldest first. The very first poll only
// establishes the seen-set as a baseline; it never floods the log by
// treating every existing follower as "new".
func (a *ActivityLog) RecordNewFollowers(page []broadcast.Follower) {
	hadBaseline := a.SeenFollowerIDs != nil
	if !hadBaseline {
		a.SeenFollowerIDs = make(map[string]bool, len(page))
	}
	if len(a.SeenFollowerIDs) > MaxSeenFollowerIDs {
		a.SeenFollowerIDs = make(map[string]bool, len(page))
		for _, follower := range page {
			if follower.UserID != "" {
				a.SeenFollowerIDs[follower.UserID] = true
			}
		}
		return
	}
	for _, follower := range slices.Backward(page) {
		if follower.UserID == "" || a.SeenFollowerIDs[follower.UserID] {
			continue
		}
		a.SeenFollowerIDs[follower.UserID] = true
		if !hadBaseline {
			continue
		}
		name := follower.UserName
		if name == "" {
			name = follower.UserLogin
		}
		a.Add(ActivityEntry{
			Kind:  ActivityFollow,
			Text:  name + " followed",
			At:    follower.FollowedAt,
			Actor: name,
		})
	}
}

// ActivityLog backs the activity column: the entries it lists, and the
// bookkeeping that keeps them meaningful. Its zero value is ready to use.
//
// SeenFollowerIDs suppresses repeats, because the followers endpoint returns
// the same recent followers on every poll. The MembershipBurst fields collapse
// the flood of JOIN/PART lines Twitch delivers in batches into a single
// summarised entry instead of scrolling everything else away.
type ActivityLog struct {
	Entries              []ActivityEntry
	SeenFollowerIDs      map[string]bool
	MembershipBurstAt    time.Time
	MembershipBurstCount int
	MembershipBurstIndex int
	membershipBurstOpen  bool
}

// NewActivityLog returns an empty log with no membership burst open.
func NewActivityLog() ActivityLog {
	return ActivityLog{}
}
