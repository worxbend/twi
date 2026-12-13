package widget

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

const MaxActivityEntries = 200

// maxSeenFollowerIDs bounds the follower-diff set. Only the latest
// 25-follower page is ever diffed against it, so once the set has grown far
// past a page it is cleared and reseeded rather than kept for the whole
// session.
const MaxSeenFollowerIDs = 4096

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

// membershipActivityBurst is the number of membership entries twi will log in
// one burst window before collapsing the rest into a single summary row.
// Twitch delivers JOINs in large batches on connect - logging each one would
// bury every other activity kind under hundreds of "x joined" rows.
const MembershipActivityBurst = 5

// membershipBurstWindow is how close together membership events must arrive
// to count as one burst.
const MembershipBurstWindow = 2 * time.Second

// activityEntry is one row in the activity log column.
type ActivityEntry struct {
	Kind    ActivityKind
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
	a.Add(ActivityEntry{
		Kind:    ActivityIRCEvent,
		Channel: notification.Channel,
		Text:    SystemNotificationSummary(notification),
		At:      at,
	})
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

// recordMembership logs a JOIN/PART in channel.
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

	if at.Sub(a.MembershipBurstAt) > MembershipBurstWindow {
		a.MembershipBurstCount = 0
		a.MembershipBurstIndex = 0
		a.membershipBurstOpen = false
	}
	a.MembershipBurstAt = at
	a.MembershipBurstCount++

	if a.MembershipBurstCount <= MembershipActivityBurst {
		verb := "joined"
		if event.Type == twitch.MembershipPart {
			verb = "left"
		}
		a.Add(ActivityEntry{
			Kind:    ActivityMembership,
			Channel: channel,
			Text:    login + " " + verb,
			At:      at,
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

// recordNewFollowers diffs the latest Get Channel Followers page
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
	for i := len(page) - 1; i >= 0; i-- {
		follower := page[i]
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
			Kind: ActivityFollow,
			Text: name + " followed",
			At:   follower.FollowedAt,
		})
	}
}

// ActivityLog backs the activity column: the entries it lists, and the
// bookkeeping that keeps them meaningful. Its zero value is ready to use.
//
// SeenFollowerIDs suppresses repeats, because the followers endpoint returns
// the same recent followers on every poll. The membershipBurst fields collapse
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

// ActivityKindGlyph returns the display glyph and semantic palette color for kind.
func ActivityKindGlyph(kind ActivityKind, palette theme.Palette) (string, string) {
	switch kind {
	case ActivityFollow:
		return "♥", palette.Success
	case ActivityIRCEvent:
		return "★", palette.Accent
	case ActivityClip:
		return "✂", palette.Warning
	case ActivityCheer:
		return "◈", palette.Warning
	case ActivityStreamStatus:
		return "●", palette.Success
	case ActivityMembership:
		return "⇄", palette.Muted
	default:
		return "·", palette.Muted
	}
}
