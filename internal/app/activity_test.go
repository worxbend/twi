package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRecordActivityFromMessageClassifiesRaidsAndSubs(t *testing.T) {
	activity := widget.NewActivityLog()

	activity.RecordMessage(twitch.ChatMessage{
		Channel:       "example",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "raid",
		Text:          "RaiderName is raiding with 42 viewers!",
		Timestamp:     time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC),
	})
	activity.RecordMessage(twitch.ChatMessage{
		Channel:       "example",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "resub",
		DisplayName:   "ViewerName",
		Text:          "ViewerName subscribed for 6 months!",
	})
	// Plain chat and twi's own generic "system" banners are not activity.
	activity.RecordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, Text: "hello"})
	activity.RecordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeSystem, Text: "Mock chat is ready."})

	if len(activity.Entries) != 2 {
		t.Fatalf("activityLog = %#v, want 2 entries (raid, resub)", activity.Entries)
	}
	if activity.Entries[0].Kind != widget.ActivityIRCEvent || activity.Entries[0].Channel != "example" {
		t.Fatalf("entry[0] = %#v, want irc_event in #example", activity.Entries[0])
	}
	if activity.Entries[0].At != time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC) {
		t.Fatalf("entry[0].At = %v, want message timestamp preserved", activity.Entries[0].At)
	}
	// The channel is the entry's own field, so the text leaves out the
	// notification title's "in #example". Twitch's sentence leads when it
	// names the actor; otherwise the event's label comes first.
	if got, want := activity.Entries[0].Text, "Raid: RaiderName is raiding with 42 viewers!"; got != want {
		t.Fatalf("raid text = %q, want %q", got, want)
	}
	if got := activity.Entries[1]; got.Text != "ViewerName subscribed for 6 months!" || got.Actor != "ViewerName" {
		t.Fatalf("resub entry = %#v, want Twitch's sentence and actor ViewerName", got)
	}
}

// TestRecordMembershipKeepsKindAndActor pins the fields the activity column
// collapses runs by: each logged join or part carries its membership kind
// and login, and the burst summary carries no kind, so no run absorbs it.
func TestRecordMembershipKeepsKindAndActor(t *testing.T) {
	activity := widget.NewActivityLog()
	at := time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC)
	activity.RecordMembership("example", twitch.MembershipEvent{Type: twitch.MembershipPart, Login: "leaver", At: at})
	for i := range widget.MembershipActivityBurst {
		activity.RecordMembership("example", twitch.MembershipEvent{Type: twitch.MembershipJoin, Login: "joiner" + strconv.Itoa(i), At: at})
	}

	first := activity.Entries[0]
	if first.Membership != twitch.MembershipPart || first.Actor != "leaver" || first.Text != "leaver left" {
		t.Fatalf("part entry = %#v, want kind part, actor and text for leaver", first)
	}
	if second := activity.Entries[1]; second.Membership != twitch.MembershipJoin || second.Actor != "joiner0" {
		t.Fatalf("join entry = %#v, want kind join and actor joiner0", second)
	}
	last := activity.Entries[len(activity.Entries)-1]
	if last.Text != "+1 more joined/left" || last.Membership != "" {
		t.Fatalf("burst summary = %#v, want \"+1 more joined/left\" with no membership kind", last)
	}
}

func TestRecordActivityFromMessageClassifiesCheers(t *testing.T) {
	activity := widget.NewActivityLog()

	activity.RecordMessage(twitch.ChatMessage{
		Channel:     "example",
		Type:        twitch.MessageTypeChat,
		DisplayName: "Cheerer",
		Text:        "Cheer100 nice stream!",
		Bits:        100,
		Timestamp:   time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC),
	})
	// A plain chat message with no bits is not a cheer.
	activity.RecordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, Text: "hello"})

	if len(activity.Entries) != 1 {
		t.Fatalf("activityLog = %#v, want 1 cheer entry", activity.Entries)
	}
	entry := activity.Entries[0]
	if entry.Kind != widget.ActivityCheer || entry.Channel != "example" {
		t.Fatalf("entry = %#v, want Kind=cheer in #example", entry)
	}
	if entry.Text != "Cheerer cheered 100 bits" || entry.Actor != "Cheerer" {
		t.Fatalf("entry = %#v, want text %q and actor Cheerer", entry, "Cheerer cheered 100 bits")
	}
}

func TestRecordActivityFromMessageCheerUsesSingularBit(t *testing.T) {
	activity := widget.NewActivityLog()
	activity.RecordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, DisplayName: "Cheerer", Bits: 1})
	if len(activity.Entries) != 1 || activity.Entries[0].Text != "Cheerer cheered 1 bit" {
		t.Fatalf("activityLog = %#v, want singular \"1 bit\"", activity.Entries)
	}
}

func TestApplyNewFollowerActivityEstablishesBaselineSilently(t *testing.T) {
	activity := widget.NewActivityLog()
	activity.RecordNewFollowers([]broadcast.Follower{
		{UserID: "1", UserName: "First"},
		{UserID: "2", UserName: "Second"},
	})
	if len(activity.Entries) != 0 {
		t.Fatalf("activityLog after first poll = %#v, want empty (baseline only)", activity.Entries)
	}
	if len(activity.SeenFollowerIDs) != 2 {
		t.Fatalf("seenFollowerIDs = %#v, want 2 entries", activity.SeenFollowerIDs)
	}
}

func TestApplyNewFollowerActivityDetectsNewFollowersAfterBaseline(t *testing.T) {
	activity := widget.NewActivityLog()
	activity.RecordNewFollowers([]broadcast.Follower{{UserID: "1", UserName: "First"}})

	activity.RecordNewFollowers([]broadcast.Follower{
		{UserID: "2", UserName: "Second", FollowedAt: time.Date(2026, 7, 14, 21, 0, 0, 0, time.UTC)},
		{UserID: "1", UserName: "First"},
	})
	if len(activity.Entries) != 1 {
		t.Fatalf("activityLog = %#v, want 1 new-follower entry", activity.Entries)
	}
	if got := activity.Entries[0]; got.Kind != widget.ActivityFollow || got.Text != "Second followed" || got.Actor != "Second" {
		t.Fatalf("entry = %#v, want Kind=follow Text=\"Second followed\" Actor=Second", got)
	}

	// Polling again with the same data must not re-report the same follower.
	activity.RecordNewFollowers([]broadcast.Follower{
		{UserID: "2", UserName: "Second"},
		{UserID: "1", UserName: "First"},
	})
	if len(activity.Entries) != 1 {
		t.Fatalf("activityLog after repeat poll = %#v, want still 1 entry", activity.Entries)
	}
}

func TestApplyNewFollowerActivityReseedsOversizedSeenSet(t *testing.T) {
	activity := widget.NewActivityLog()
	activity.SeenFollowerIDs = make(map[string]bool, widget.MaxSeenFollowerIDs+1)
	for i := 0; i <= widget.MaxSeenFollowerIDs; i++ {
		activity.SeenFollowerIDs[strconv.Itoa(i)] = true
	}

	activity.RecordNewFollowers([]broadcast.Follower{
		{UserID: "new-1", UserName: "First"},
		{UserID: "new-2", UserName: "Second"},
	})
	if len(activity.SeenFollowerIDs) != 2 {
		t.Fatalf("seenFollowerIDs = %d entries, want reseeded to the 2-entry page", len(activity.SeenFollowerIDs))
	}
	if len(activity.Entries) != 0 {
		t.Fatalf("activityLog = %#v, want empty (reseed is a fresh baseline)", activity.Entries)
	}
}

func TestAppendActivityBoundsLogSize(t *testing.T) {
	activity := widget.NewActivityLog()
	for range widget.MaxActivityEntries + 10 {
		activity.Add(widget.ActivityEntry{Kind: widget.ActivityIRCEvent, Text: "entry"})
	}
	if len(activity.Entries) != widget.MaxActivityEntries {
		t.Fatalf("activityLog length = %d, want bounded to %d", len(activity.Entries), widget.MaxActivityEntries)
	}
}
