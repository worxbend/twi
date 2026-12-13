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
	if entry.Text != "Cheerer cheered 100 bits" {
		t.Fatalf("entry.Text = %q, want %q", entry.Text, "Cheerer cheered 100 bits")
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
	if activity.Entries[0].Kind != widget.ActivityFollow || activity.Entries[0].Text != "Second followed" {
		t.Fatalf("entry = %#v, want Kind=follow Text=\"Second followed\"", activity.Entries[0])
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
	for i := 0; i < widget.MaxActivityEntries+10; i++ {
		activity.Add(widget.ActivityEntry{Kind: widget.ActivityIRCEvent, Text: "entry"})
	}
	if len(activity.Entries) != widget.MaxActivityEntries {
		t.Fatalf("activityLog length = %d, want bounded to %d", len(activity.Entries), widget.MaxActivityEntries)
	}
}
