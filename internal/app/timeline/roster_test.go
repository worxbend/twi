package timeline

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRosterObservesMessagesAndBadges(t *testing.T) {
	roster := NewRoster()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	roster.ObserveMessage(twitch.ChatMessage{
		AuthorLogin: "Alice",
		DisplayName: "Alice",
		AuthorColor: "#ff0000",
		Timestamp:   at,
		Badges: []twitch.Badge{
			{SetID: "moderator", ID: "1"},
			{SetID: "subscriber", ID: "12", Info: "26"},
		},
	})

	entry, ok := roster.Lookup("alice")
	if !ok {
		t.Fatal("Lookup(alice) not found; logins must be matched case-insensitively")
	}
	if entry.DisplayName != "Alice" || entry.Color != "#ff0000" {
		t.Fatalf("entry identity = %q/%q, want Alice/#ff0000", entry.DisplayName, entry.Color)
	}
	if want := twitch.RoleModerator | twitch.RoleSubscriber; entry.Roles != want {
		t.Fatalf("roles = %v, want moderator and subscriber (%v)", entry.Roles, want)
	}
	if entry.SubscribedMonths != 26 {
		t.Fatalf("SubscribedMonths = %d, want 26 from badge-info", entry.SubscribedMonths)
	}
	if got := entry.RoleLabel(); got != "mod" {
		t.Fatalf("RoleLabel = %q, want mod to outrank sub", got)
	}

	// A later badge-less message must not demote a known moderator.
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "alice", Timestamp: at.Add(time.Minute)})
	if entry, _ = roster.Lookup("alice"); entry.Roles&twitch.RoleModerator == 0 {
		t.Fatal("badge-less message cleared moderator role, want roles to be sticky")
	}
	if entry.Messages != 2 {
		t.Fatalf("Messages = %d, want 2", entry.Messages)
	}
}

func TestRosterObserveSelfRecordsIdentityWithoutCountingAMessage(t *testing.T) {
	roster := NewRoster()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	state := twitch.UserState{
		DisplayName: "StreamerGuy",
		AuthorColor: "#00ff00",
		Badges:      []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
	}

	roster.ObserveSelf("streamerguy", state, at)
	entry, ok := roster.Lookup("streamerguy")
	if !ok {
		t.Fatal("ObserveSelf did not add the user to the roster")
	}
	if entry.Messages != 0 {
		t.Fatalf("Messages = %d after ObserveSelf alone, want 0", entry.Messages)
	}
	if entry.DisplayName != "StreamerGuy" || entry.Color != "#00ff00" || entry.RoleLabel() != "broadcaster" {
		t.Fatalf("entry = %q/%q/%q, want StreamerGuy/#00ff00/broadcaster", entry.DisplayName, entry.Color, entry.RoleLabel())
	}

	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "streamerguy", Timestamp: at.Add(time.Minute)})
	roster.ObserveSelf("streamerguy", state, at.Add(2*time.Minute))
	if entry.Messages != 1 {
		t.Fatalf("Messages = %d after one message and two USERSTATEs, want 1", entry.Messages)
	}
}

func TestRosterActiveCountPrefersMembershipOverRecency(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	roster := NewRoster()

	// Without membership, presence falls back to recent speakers.
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "recent", Timestamp: now.Add(-time.Minute)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "stale", Timestamp: now.Add(-2 * rosterActiveWindow)})
	if got := roster.ActiveCount(now); got != 1 {
		t.Fatalf("recency-based ActiveCount = %d, want 1 (stale speaker outside the window)", got)
	}

	// Once membership arrives it becomes authoritative.
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipJoin, Login: "lurker", At: now})
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipJoin, Login: "stale", At: now})
	if got := roster.ActiveCount(now); got != 3 {
		t.Fatalf("membership ActiveCount = %d, want 3 (both joiners plus the speaker)", got)
	}
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipPart, Login: "stale", At: now})
	if got := roster.ActiveCount(now); got != 2 {
		t.Fatalf("ActiveCount after part = %d, want 2", got)
	}
}

func TestRosterCompletionsRankRecentChattersFirst(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	roster := NewRoster()
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "streamfan", Timestamp: now.Add(-time.Hour)})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "streamer", Timestamp: now})
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "unrelated", Timestamp: now})

	matches := roster.Completions("stream", 10)
	if len(matches) != 2 {
		t.Fatalf("Completions(stream) = %d entries, want 2", len(matches))
	}
	if matches[0].Login != "streamer" {
		t.Fatalf("first completion = %q, want streamer (most recently seen)", matches[0].Login)
	}
	if got := roster.Completions("@STREAM", 10); len(got) != 2 {
		t.Fatalf("Completions ignored @ prefix or case: got %d entries, want 2", len(got))
	}
	limited := roster.Completions("stream", 1)
	if len(limited) != 1 || limited[0].Login != "streamer" {
		t.Fatalf("Completions(stream, 1) = %v, want only streamer", loginNames(limited))
	}
}

// TestRosterCompletionsLimitKeepsRank pins the order a short suggestion list
// must keep when more chatters match than it can show: newest first, and
// login ascending when two were seen together. A display name matches even
// when the login does not share the prefix.
func TestRosterCompletionsLimitKeepsRank(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	roster := NewRoster()
	for _, chatter := range []twitch.ChatMessage{
		{AuthorLogin: "amy", Timestamp: now.Add(-time.Minute)},
		{AuthorLogin: "ada", Timestamp: now},
		{AuthorLogin: "ann", Timestamp: now},
		{AuthorLogin: "bea", DisplayName: "Annabelle", Timestamp: now.Add(time.Minute)},
		{AuthorLogin: "zed", Timestamp: now.Add(time.Hour)},
		{AuthorLogin: "tanaka", DisplayName: "田中", Timestamp: now.Add(2 * time.Hour)},
		{AuthorLogin: "de", DisplayName: "Straße", Timestamp: now.Add(-2 * time.Hour)},
	} {
		roster.ObserveMessage(chatter)
	}

	if got, want := loginNames(roster.Completions("a", 3)), []string{"bea", "ada", "ann"}; !slices.Equal(got, want) {
		t.Fatalf("Completions(a, 3) = %v, want %v", got, want)
	}
	if got := loginNames(roster.Completions("ann", 5)); len(got) != 2 || got[0] != "bea" || got[1] != "ann" {
		t.Fatalf("Completions(ann) = %v, want [bea ann]", got)
	}
	if got := loginNames(roster.Completions("田", 5)); !slices.Equal(got, []string{"tanaka"}) {
		t.Fatalf("Completions(田) = %v, want [tanaka]", got)
	}
	if got := loginNames(roster.Completions("stra", 5)); !slices.Equal(got, []string{"de"}) {
		t.Fatalf("Completions(stra) = %v, want [de]", got)
	}
	// A later message with a renamed display name moves the match with it.
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "bea", DisplayName: "Beatrix", Timestamp: now.Add(time.Minute)})
	if got := loginNames(roster.Completions("beat", 5)); !slices.Equal(got, []string{"bea"}) {
		t.Fatalf("Completions(beat) after rename = %v, want [bea]", got)
	}
	if got := loginNames(roster.Completions("ann", 5)); !slices.Equal(got, []string{"ann"}) {
		t.Fatalf("Completions(ann) after rename = %v, want [ann]", got)
	}
}

func TestCompletionMatchesDoesNotAllocate(t *testing.T) {
	roster := NewRoster()
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "bea", DisplayName: "Annabelle", Timestamp: time.Unix(1, 0)})
	entry, ok := roster.Lookup("bea")
	if !ok || !completionMatches(entry, "anna") {
		t.Fatal("display name Annabelle does not complete anna")
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = completionMatches(entry, "anna") }); allocs != 0 {
		t.Fatalf("completionMatches allocs = %v, want 0", allocs)
	}
}

func loginNames(matches []*Chatter) []string {
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match.Login
	}
	return names
}

func TestRosterApplyFollowersOnlyAnnotatesKnownChatters(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	followedAt := now.Add(-720 * time.Hour)
	roster := NewRoster()
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "chatter", Timestamp: now})
	roster.ApplyFollowers([]broadcast.Follower{
		{UserLogin: "chatter", FollowedAt: followedAt},
		{UserLogin: "never-spoke", FollowedAt: followedAt},
	})

	entry, _ := roster.Lookup("chatter")
	if !entry.FollowKnown || !entry.FollowsSince.Equal(followedAt) {
		t.Fatalf("chatter follow state = known:%v since:%v, want true/%v", entry.FollowKnown, entry.FollowsSince, followedAt)
	}
	if _, ok := roster.Lookup("never-spoke"); ok {
		t.Fatal("ApplyFollowers invented a roster entry for a user never seen in chat")
	}
}

func TestRosterEvictionIsBatchedPastTheCap(t *testing.T) {
	roster := NewRoster()
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for i := range rosterMaxEntries + rosterEvictionSlack {
		roster.ensure("user"+strconv.Itoa(i), at.Add(time.Duration(i)*time.Second))
	}
	if got, want := len(roster.entries), rosterMaxEntries+rosterEvictionSlack; got != want {
		t.Fatalf("entries = %d, want %d (no eviction until the cap is exceeded by the slack)", got, want)
	}

	roster.ensure("one-more", at.Add(time.Duration(rosterMaxEntries+rosterEvictionSlack)*time.Second))
	if got := len(roster.entries); got != rosterMaxEntries {
		t.Fatalf("entries after eviction = %d, want %d", got, rosterMaxEntries)
	}
	if _, ok := roster.Lookup("user0"); ok {
		t.Fatal("eviction kept user0, the least recently seen entry")
	}
	if _, ok := roster.Lookup("one-more"); !ok {
		t.Fatal("eviction dropped one-more, the just-added entry")
	}
}

func TestRosterActiveCountHandlesZeroNowAndPresentEviction(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	roster := NewRoster()
	roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "stale", Timestamp: now.Add(-2 * rosterActiveWindow)})
	if got := roster.ActiveCount(time.Time{}); got != 0 {
		t.Fatalf("ActiveCount(zero) without membership = %d, want 0", got)
	}

	// Duplicate joins, parts of absent users, and eviction must keep presentCount exact.
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipJoin, Login: "alice", At: now})
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipJoin, Login: "alice", At: now.Add(time.Second)})
	roster.ObserveMembership(twitch.MembershipEvent{Type: twitch.MembershipPart, Login: "ghost", At: now.Add(2 * time.Second)})
	if got := roster.ActiveCount(time.Time{}); got != 2 {
		t.Fatalf("ActiveCount(zero) with membership = %d, want 2 (stale speaker + alice)", got)
	}

	evictedRoster := NewRoster()
	for i := range rosterMaxEntries + rosterEvictionSlack + 1 {
		evictedRoster.ObserveMembership(twitch.MembershipEvent{
			Type:  twitch.MembershipJoin,
			Login: "user" + strconv.Itoa(i),
			At:    now.Add(time.Duration(i) * time.Second),
		})
	}
	if got := evictedRoster.ActiveCount(now); got != rosterMaxEntries {
		t.Fatalf("ActiveCount after eviction = %d, want %d", got, rosterMaxEntries)
	}
}
