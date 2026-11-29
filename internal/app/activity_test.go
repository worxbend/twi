package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRecordActivityFromMessageClassifiesRaidsAndSubs(t *testing.T) {
	activity := newActivityLog()

	activity.recordMessage(twitch.ChatMessage{
		Channel:       "example",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "raid",
		Text:          "RaiderName is raiding with 42 viewers!",
		Timestamp:     time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC),
	})
	activity.recordMessage(twitch.ChatMessage{
		Channel:       "example",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "resub",
		Text:          "ViewerName subscribed for 6 months!",
	})
	// Plain chat and twi's own generic "system" banners are not activity.
	activity.recordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, Text: "hello"})
	activity.recordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeSystem, Text: "Mock chat is ready."})

	if len(activity.entries) != 2 {
		t.Fatalf("activityLog = %#v, want 2 entries (raid, resub)", activity.entries)
	}
	if activity.entries[0].Kind != activityIRCEvent || activity.entries[0].Channel != "example" {
		t.Fatalf("entry[0] = %#v, want irc_event in #example", activity.entries[0])
	}
	if activity.entries[0].At != time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC) {
		t.Fatalf("entry[0].At = %v, want message timestamp preserved", activity.entries[0].At)
	}
}

func TestRecordActivityFromMessageClassifiesCheers(t *testing.T) {
	activity := newActivityLog()

	activity.recordMessage(twitch.ChatMessage{
		Channel:     "example",
		Type:        twitch.MessageTypeChat,
		DisplayName: "Cheerer",
		Text:        "Cheer100 nice stream!",
		Bits:        100,
		Timestamp:   time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC),
	})
	// A plain chat message with no bits is not a cheer.
	activity.recordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, Text: "hello"})

	if len(activity.entries) != 1 {
		t.Fatalf("activityLog = %#v, want 1 cheer entry", activity.entries)
	}
	entry := activity.entries[0]
	if entry.Kind != activityCheer || entry.Channel != "example" {
		t.Fatalf("entry = %#v, want Kind=cheer in #example", entry)
	}
	if entry.Text != "Cheerer cheered 100 bits" {
		t.Fatalf("entry.Text = %q, want %q", entry.Text, "Cheerer cheered 100 bits")
	}
}

func TestRecordActivityFromMessageCheerUsesSingularBit(t *testing.T) {
	activity := newActivityLog()
	activity.recordMessage(twitch.ChatMessage{Channel: "example", Type: twitch.MessageTypeChat, DisplayName: "Cheerer", Bits: 1})
	if len(activity.entries) != 1 || activity.entries[0].Text != "Cheerer cheered 1 bit" {
		t.Fatalf("activityLog = %#v, want singular \"1 bit\"", activity.entries)
	}
}

func TestApplyNewFollowerActivityEstablishesBaselineSilently(t *testing.T) {
	activity := newActivityLog()
	activity.recordNewFollowers([]broadcast.Follower{
		{UserID: "1", UserName: "First"},
		{UserID: "2", UserName: "Second"},
	})
	if len(activity.entries) != 0 {
		t.Fatalf("activityLog after first poll = %#v, want empty (baseline only)", activity.entries)
	}
	if len(activity.seenFollowerIDs) != 2 {
		t.Fatalf("seenFollowerIDs = %#v, want 2 entries", activity.seenFollowerIDs)
	}
}

func TestApplyNewFollowerActivityDetectsNewFollowersAfterBaseline(t *testing.T) {
	activity := newActivityLog()
	activity.recordNewFollowers([]broadcast.Follower{{UserID: "1", UserName: "First"}})

	activity.recordNewFollowers([]broadcast.Follower{
		{UserID: "2", UserName: "Second", FollowedAt: time.Date(2026, 7, 14, 21, 0, 0, 0, time.UTC)},
		{UserID: "1", UserName: "First"},
	})
	if len(activity.entries) != 1 {
		t.Fatalf("activityLog = %#v, want 1 new-follower entry", activity.entries)
	}
	if activity.entries[0].Kind != activityFollow || activity.entries[0].Text != "Second followed" {
		t.Fatalf("entry = %#v, want Kind=follow Text=\"Second followed\"", activity.entries[0])
	}

	// Polling again with the same data must not re-report the same follower.
	activity.recordNewFollowers([]broadcast.Follower{
		{UserID: "2", UserName: "Second"},
		{UserID: "1", UserName: "First"},
	})
	if len(activity.entries) != 1 {
		t.Fatalf("activityLog after repeat poll = %#v, want still 1 entry", activity.entries)
	}
}

func TestApplyNewFollowerActivityReseedsOversizedSeenSet(t *testing.T) {
	activity := newActivityLog()
	activity.seenFollowerIDs = make(map[string]bool, maxSeenFollowerIDs+1)
	for i := 0; i <= maxSeenFollowerIDs; i++ {
		activity.seenFollowerIDs[strconv.Itoa(i)] = true
	}

	activity.recordNewFollowers([]broadcast.Follower{
		{UserID: "new-1", UserName: "First"},
		{UserID: "new-2", UserName: "Second"},
	})
	if len(activity.seenFollowerIDs) != 2 {
		t.Fatalf("seenFollowerIDs = %d entries, want reseeded to the 2-entry page", len(activity.seenFollowerIDs))
	}
	if len(activity.entries) != 0 {
		t.Fatalf("activityLog = %#v, want empty (reseed is a fresh baseline)", activity.entries)
	}
}

func TestAppendActivityBoundsLogSize(t *testing.T) {
	activity := newActivityLog()
	for i := 0; i < maxActivityEntries+10; i++ {
		activity.add(activityEntry{Kind: activityIRCEvent, Text: "entry"})
	}
	if len(activity.entries) != maxActivityEntries {
		t.Fatalf("activityLog length = %d, want bounded to %d", len(activity.entries), maxActivityEntries)
	}
}
