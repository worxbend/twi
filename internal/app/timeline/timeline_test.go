package timeline

import (
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// fakeStore is a timeline held in plain fields, so the tests can read what
// the rules did to it.
type fakeStore struct {
	offset     int
	queue      *reveal.Queue
	settled    []twitch.ChatMessage
	revealing  map[string]twitch.ChatMessage
	cleared    bool
	deletedIDs []string
	all        []twitch.ChatMessage // what MarkDeleted tests pred against
}

func newFakeStore(mode display.MotionMode, maxQueued int, clock reveal.Clock) *fakeStore {
	cfg := reveal.DefaultConfig()
	cfg.Mode = mode
	cfg.MaxQueued = maxQueued
	return &fakeStore{queue: reveal.NewQueue(cfg, clock), revealing: map[string]twitch.ChatMessage{}}
}

func (s *fakeStore) ScrollOffset() int                        { return s.offset }
func (s *fakeStore) SetScrollOffset(offset int)               { s.offset = offset }
func (s *fakeStore) Reveals() *reveal.Queue                   { return s.queue }
func (s *fakeStore) AppendSettled(message twitch.ChatMessage) { s.settled = append(s.settled, message) }
func (s *fakeStore) QueueReveal(id string, message twitch.ChatMessage) {
	s.revealing[id] = message
}

func (s *fakeStore) SettleReveal(id string) (twitch.ChatMessage, bool) {
	message, ok := s.revealing[id]
	delete(s.revealing, id)
	return message, ok
}

func (s *fakeStore) Clear() { s.cleared = true }

func (s *fakeStore) MarkDeleted(pred func(twitch.ChatMessage) bool) {
	for _, message := range s.all {
		if pred(message) {
			s.deletedIDs = append(s.deletedIDs, message.ID)
		}
	}
}

// twoRowView draws every settled message of store as two rows.
type twoRowView struct{ store *fakeStore }

func (v twoRowView) RowCount() int { return 2 * len(v.store.settled) }

func (v twoRowView) RenderRows(message twitch.ChatMessage) []render.Row {
	return []render.Row{{Fragments: []render.Fragment{{Text: message.Text}}}}
}

type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { return c.now }

func chat(id string) twitch.ChatMessage {
	return twitch.ChatMessage{ID: id, AuthorLogin: "alice", Text: "hello " + id}
}

func settledIDs(store *fakeStore) []string {
	ids := make([]string, 0, len(store.settled))
	for _, message := range store.settled {
		ids = append(ids, message.ID)
	}
	return ids
}

func TestIngestQueuesARevealAtTheTail(t *testing.T) {
	store := newFakeStore(display.MotionFast, 4, &stepClock{})
	var service Service

	result := service.Ingest(store, chat("m1"), twoRowView{store})

	if !result.RevealQueued {
		t.Fatal("RevealQueued = false, want the message animating in")
	}
	if _, ok := store.revealing["m1/1"]; !ok || len(store.settled) != 0 {
		t.Fatalf("revealing = %v, settled = %v, want m1 revealing under m1/1", store.revealing, settledIDs(store))
	}
}

func TestIngestSettlesAtOnceWhenMotionIsOff(t *testing.T) {
	store := newFakeStore(display.MotionOff, 4, &stepClock{})
	var service Service

	result := service.Ingest(store, chat("m1"), twoRowView{store})

	if result.RevealQueued || len(store.revealing) != 0 {
		t.Fatalf("result = %+v, revealing = %v, want no reveal", result, store.revealing)
	}
	if got := settledIDs(store); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("settled = %v, want [m1]", got)
	}
}

func TestIngestKeepsTheScrolledReadersPlace(t *testing.T) {
	store := newFakeStore(display.MotionFast, 4, &stepClock{})
	store.settled = []twitch.ChatMessage{chat("old")}
	store.offset = 3
	var service Service

	result := service.Ingest(store, chat("m1"), twoRowView{store})

	if result.RevealQueued || store.queue.Len() != 0 {
		t.Fatalf("result = %+v, queue = %d, want the message settled without a reveal", result, store.queue.Len())
	}
	if got := settledIDs(store); !slices.Equal(got, []string{"old", "m1"}) {
		t.Fatalf("settled = %v, want [old m1]", got)
	}
	if store.offset != 5 {
		t.Fatalf("offset = %d, want 3 + the 2 rows the message added", store.offset)
	}
}

func TestIngestSettlesTheRevealAnOverflowCompletes(t *testing.T) {
	store := newFakeStore(display.MotionFast, 1, &stepClock{})
	var service Service

	service.Ingest(store, chat("m1"), twoRowView{store})
	result := service.Ingest(store, chat("m2"), twoRowView{store})

	if !result.RevealQueued {
		t.Fatal("RevealQueued = false, want m2 animating in")
	}
	if got := settledIDs(store); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("settled = %v, want m1 settled by the overflow", got)
	}
	if _, ok := store.revealing["m2/2"]; !ok || len(store.revealing) != 1 {
		t.Fatalf("revealing = %v, want only m2/2", store.revealing)
	}
}

func TestRevealIDsAreDistinctForARepeatedMessageID(t *testing.T) {
	var service Service
	got := []string{
		service.nextRevealID(chat("x")),
		service.nextRevealID(chat("x")),
		service.nextRevealID(twitch.ChatMessage{}),
	}
	if want := []string{"x/1", "x/2", "message/3"}; !slices.Equal(got, want) {
		t.Fatalf("reveal IDs = %v, want %v", got, want)
	}
}

func TestAdvanceRevealsSettlesFinishedRevealsAndKeepsPlace(t *testing.T) {
	clock := &stepClock{now: time.Unix(0, 0)}
	store := newFakeStore(display.MotionFast, 4, clock)
	var service Service
	service.Ingest(store, chat("m1"), twoRowView{store})
	service.Ingest(store, chat("m2"), twoRowView{store})
	store.offset = 1
	clock.now = clock.now.Add(time.Hour)

	advanced := service.AdvanceReveals(store, twoRowView{store})

	if !advanced.Completed {
		t.Fatalf("advance = %+v, want completed reveals", advanced)
	}
	if got := settledIDs(store); len(got) != 2 || len(store.revealing) != 0 {
		t.Fatalf("settled = %v, revealing = %v, want both settled", got, store.revealing)
	}
	if store.offset != 5 {
		t.Fatalf("offset = %d, want 1 + the 4 rows the batch added", store.offset)
	}
}

func TestAdvanceRevealsSkipsADroppedReveal(t *testing.T) {
	clock := &stepClock{now: time.Unix(0, 0)}
	store := newFakeStore(display.MotionFast, 4, clock)
	var service Service
	service.Ingest(store, chat("m1"), twoRowView{store})
	store.revealing = map[string]twitch.ChatMessage{} // a CLEARCHAT dropped it
	clock.now = clock.now.Add(time.Hour)

	advanced := service.AdvanceReveals(store, twoRowView{store})

	if !advanced.Completed || len(store.settled) != 0 {
		t.Fatalf("advance = %+v, settled = %v, want the dropped reveal to settle nothing", advanced, settledIDs(store))
	}
}

func TestAdvanceRevealsWithNothingInFlight(t *testing.T) {
	store := newFakeStore(display.MotionFast, 4, &stepClock{})
	var service Service
	if advanced := service.AdvanceReveals(store, twoRowView{store}); advanced != (Advance{}) {
		t.Fatalf("advance = %+v, want nothing", advanced)
	}
}

func TestSettleKeepsTheScrolledReadersPlace(t *testing.T) {
	store := newFakeStore(display.MotionFast, 4, &stepClock{})
	var service Service

	service.Settle(store, chat("m1"), twoRowView{store})
	if store.offset != 0 {
		t.Fatalf("offset = %d at the tail, want 0", store.offset)
	}
	store.offset = 2
	service.Settle(store, chat("m2"), twoRowView{store})
	if store.offset != 4 {
		t.Fatalf("offset = %d, want 2 + the 2 rows m2 added", store.offset)
	}
}

// selfLog records every ObserveSelf call.
type selfLog struct{ logins []string }

func (l *selfLog) ObserveSelf(login string, _ twitch.UserState, _ time.Time) {
	l.logins = append(l.logins, login)
}

func TestApplyUserStateRecordsTheUsersLogin(t *testing.T) {
	tests := []struct {
		name     string
		state    twitch.UserState
		fallback string
		want     []string
	}{
		{name: "login from USERSTATE", state: twitch.UserState{AuthorLogin: " streamer "}, fallback: "me", want: []string{"streamer"}},
		{name: "signed-in login when USERSTATE names none", fallback: " me ", want: []string{"me"}},
		{name: "nobody to record", fallback: "  "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var roster selfLog
			var service Service
			service.ApplyUserState(&roster, tt.state, tt.fallback, time.Unix(0, 0))
			if !slices.Equal(roster.logins, tt.want) {
				t.Fatalf("observed %v, want %v", roster.logins, tt.want)
			}
		})
	}
}

func TestApplyModeration(t *testing.T) {
	shown := []twitch.ChatMessage{
		{ID: "a1", AuthorID: "101", AuthorLogin: "Alice"},
		{ID: "b1", AuthorID: "202", AuthorLogin: "bob"},
		{ID: "a2", AuthorID: " 101 ", AuthorLogin: " alice "},
		{ID: "c1", AuthorID: "303"},
	}
	tests := []struct {
		name        string
		event       twitch.ModerationEvent
		wantCleared bool
		wantDeleted []string
	}{
		{name: "chat cleared", event: twitch.ModerationEvent{Type: twitch.ModerationChatCleared}, wantCleared: true},
		{name: "message deleted by id", event: twitch.ModerationEvent{Type: twitch.ModerationMessageDeleted, TargetMessageID: "b1"}, wantDeleted: []string{"b1"}},
		{name: "message deleted without id", event: twitch.ModerationEvent{Type: twitch.ModerationMessageDeleted}},
		{name: "ban by login case-insensitive", event: twitch.ModerationEvent{Type: twitch.ModerationUserBanned, TargetLogin: "ALICE"}, wantDeleted: []string{"a1", "a2"}},
		{name: "ban by TargetUserID", event: twitch.ModerationEvent{Type: twitch.ModerationUserBanned, TargetUserID: " 303 "}, wantDeleted: []string{"c1"}},
		{name: "timeout by login", event: twitch.ModerationEvent{Type: twitch.ModerationUserTimedOut, TargetLogin: "bob"}, wantDeleted: []string{"b1"}},
		{name: "user messages cleared by login", event: twitch.ModerationEvent{Type: twitch.ModerationUserMessagesCleared, TargetLogin: "bob"}, wantDeleted: []string{"b1"}},
		{name: "user messages cleared by TargetUserID", event: twitch.ModerationEvent{Type: twitch.ModerationUserMessagesCleared, TargetUserID: "101"}, wantDeleted: []string{"a1", "a2"}},
		{name: "ban without login or user id", event: twitch.ModerationEvent{Type: twitch.ModerationUserBanned, TargetLogin: "  ", TargetUserID: " "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{all: shown}
			var service Service
			service.ApplyModeration(store, tt.event)
			if store.cleared != tt.wantCleared || !slices.Equal(store.deletedIDs, tt.wantDeleted) {
				t.Fatalf("cleared = %v, deleted = %v, want %v, %v", store.cleared, store.deletedIDs, tt.wantCleared, tt.wantDeleted)
			}
		})
	}
}
