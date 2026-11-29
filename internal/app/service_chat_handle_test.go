package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// callRecorder logs each recorder call ServiceChatSource makes and returns
// err from every call.
type callRecorder struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (r *callRecorder) log(call string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	return r.err
}

func (r *callRecorder) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *callRecorder) Submit(record automation.Record) error {
	return r.log("submit:" + record.Type + ":" + record.Channel.Login)
}
func (r *callRecorder) Errors() <-chan error { return nil }
func (r *callRecorder) Ready(_ context.Context, channel string, _ time.Time) error {
	return r.log("ready:" + channel)
}
func (r *callRecorder) Lost(context.Context, time.Time) error { return r.log("lost") }
func (r *callRecorder) Loss(_ context.Context, _, _ time.Time, lost uint64) error {
	return r.log(fmt.Sprintf("loss:%d", lost))
}
func (r *callRecorder) ChannelLost(_ context.Context, channel string, _ time.Time) error {
	return r.log("channel_lost:" + channel)
}
func (r *callRecorder) Fail(err error) { _ = r.log("fail:" + err.Error()) }

// recorderKind picks whether a handle case wires in a recorder.
type recorderKind int

const (
	noRecorder recorderKind = iota
	withRecorder
)

// handleObservation is everything handle can change that a caller sees.
type handleObservation struct {
	States      []string // status|channel|detail
	Messages    []string // id|text
	Moderations int
	UserStates  int
	Memberships int
	Dropped     uint64
	Malformed   uint64
	Calls       []string
}

// The status line finds the malformed counter by type assertion, so a
// renamed method would hide it silently. Fail the build instead.
var _ MalformedNotificationCounter = (*ServiceChatSource)(nil)

type serviceHandleCase struct {
	name          string
	recorder      recorderKind
	recorderErr   error
	messageBuffer int
	events        []chatservice.Event
	want          handleObservation
}

var errRecorderBoom = errors.New("boom")

func received(event twitch.Event) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReceived, Twitch: event}
}

func roomState(channel string) chatservice.Event {
	return received(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}})
}

func chatMessage(channel, id string) chatservice.Event {
	return received(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: id, Channel: channel, AuthorLogin: "viewer", Text: "hi"}})
}

// lifecycleHandleCases covers the service-level kinds: ready, gap, failed and
// unavailable.
var lifecycleHandleCases = []serviceHandleCase{
	{
		name:     "ready on a captured channel marks recorder coverage",
		recorder: withRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventReady, Channel: "alpha"}},
		want:     handleObservation{States: []string{"connected|alpha|joined Twitch irc"}, Calls: []string{"ready:alpha"}},
	},
	{
		name:     "ready on an uncaptured channel skips the recorder",
		recorder: withRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventReady, Channel: "beta"}},
		want:     handleObservation{States: []string{"connected|beta|joined Twitch irc"}},
	},
	{
		// SHELL-005: this pinned the bug that a recorder without Fail dropped
		// the error silently. Fail is now part of ChatRecorder, so every
		// recorder receives it.
		name:        "recorder failure always reaches Fail",
		recorder:    withRecorder,
		recorderErr: errRecorderBoom,
		events:      []chatservice.Event{{Kind: chatservice.EventReady, Channel: "alpha"}},
		want:        handleObservation{States: []string{"connected|alpha|joined Twitch irc"}, Calls: []string{"ready:alpha", "fail:boom"}},
	},
	{
		name:     "disconnect gap counts loss, ends coverage and forgets readiness",
		recorder: withRecorder,
		events: []chatservice.Event{
			{Kind: chatservice.EventReady, Channel: "alpha"},
			{Kind: chatservice.EventGap, Gap: chatservice.GapDisconnected, Lost: 2},
			roomState("alpha"),
		},
		want: handleObservation{
			States:  []string{"connected|alpha|joined Twitch irc", "reconnecting||capture gap: disconnected", "connected|alpha|joined Twitch irc"},
			Dropped: 2,
			Calls:   []string{"ready:alpha", "lost", "ready:alpha"},
		},
	},
	{
		name:     "overflow gap records Loss and keeps readiness",
		recorder: withRecorder,
		events: []chatservice.Event{
			{Kind: chatservice.EventReady, Channel: "alpha"},
			{Kind: chatservice.EventGap, Gap: chatservice.GapUpstreamOverflow, Lost: 3},
			roomState("alpha"),
		},
		want: handleObservation{
			States:  []string{"connected|alpha|joined Twitch irc", "connected||capture gap: upstream_overflow"},
			Dropped: 3,
			Calls:   []string{"ready:alpha", "loss:3", "ready:alpha"},
		},
	},
	{
		// SHELL-005: this pinned the bug that a recorder without Loss recorded
		// no overflow gap. Loss is now part of ChatRecorder, so every
		// recorder receives it.
		name:     "overflow gap always records Loss",
		recorder: withRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventGap, Gap: chatservice.GapUpstreamOverflow, Lost: 3}},
		want:     handleObservation{States: []string{"connected||capture gap: upstream_overflow"}, Dropped: 3, Calls: []string{"loss:3"}},
	},
	{
		// T-198: skipped notifications get their own counter. They are not
		// drops and record no capture gap.
		name:     "malformed notifications are counted apart from drops and gaps",
		recorder: withRecorder,
		events: []chatservice.Event{
			{Kind: chatservice.EventMalformed, Skipped: 2},
			{Kind: chatservice.EventMalformed, Skipped: 3},
		},
		want: handleObservation{Malformed: 5},
	},
	{
		name:   "failure detail is credential safe",
		events: []chatservice.Event{{Kind: chatservice.EventFailed, Err: errors.New("dial failed for oauth:abcdefghijklmnopqrstuvwxyz0123")}},
		want:   handleObservation{States: []string{"failed||dial failed for <redacted>"}},
	},
	{
		name:   "auth failure detail is actionable",
		events: []chatservice.Event{{Kind: chatservice.EventFailed, Err: twitch.ErrAuthFailed}},
		want:   handleObservation{States: []string{"failed||" + credentialSafeDetail(twitch.ErrAuthFailed)}},
	},
	{
		name:   "unavailable channel fails that channel with the reason",
		events: []chatservice.Event{{Kind: chatservice.EventUnavailable, Channel: "beta", Reason: "channel identity unavailable"}},
		want:   handleObservation{States: []string{"failed|beta|channel identity unavailable"}},
	},
	{
		name:   "unknown kind is ignored",
		events: []chatservice.Event{{Kind: chatservice.Kind("future")}},
	},
}

// receivedHandleCases covers every twitch.Event kind inside EventReceived.
var receivedHandleCases = []serviceHandleCase{
	{
		name:   "connection event maps to a connection state",
		events: []chatservice.Event{received(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventConnect}})},
		want:   handleObservation{States: []string{"connected||joined Twitch IRC"}},
	},
	{
		name:     "room state readies a channel once but records readiness every time",
		recorder: withRecorder,
		events:   []chatservice.Event{roomState("alpha"), roomState("alpha")},
		want: handleObservation{
			States: []string{"connected|alpha|joined Twitch irc"},
			Calls:  []string{"ready:alpha", "ready:alpha"},
		},
	},
	{
		name:   "channel ready behaves like room state",
		events: []chatservice.Event{received(twitch.Event{Kind: twitch.EventChannelReady, RoomState: twitch.RoomState{Channel: "Alpha"}})},
		want:   handleObservation{States: []string{"connected|alpha|joined Twitch irc"}},
	},
	{
		name:          "message on a captured channel is recorded then delivered",
		recorder:      withRecorder,
		messageBuffer: 1,
		events:        []chatservice.Event{chatMessage("alpha", "m1")},
		want:          handleObservation{Messages: []string{"m1|hi"}, Calls: []string{"submit:message:alpha"}},
	},
	{
		name:          "message on an uncaptured channel is delivered only",
		recorder:      withRecorder,
		messageBuffer: 1,
		events:        []chatservice.Event{chatMessage("beta", "m1")},
		want:          handleObservation{Messages: []string{"m1|hi"}},
	},
	{
		name:          "message beyond the buffer is dropped and counted",
		messageBuffer: 1,
		events:        []chatservice.Event{chatMessage("alpha", "m1"), chatMessage("alpha", "m2")},
		want:          handleObservation{Messages: []string{"m1|hi"}, Dropped: 1},
	},
	{
		name:          "notice becomes a message with no id",
		messageBuffer: 1,
		events:        []chatservice.Event{received(twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{Channel: "alpha", ID: "slow_on", Text: "slow mode"}})},
		want:          handleObservation{Messages: []string{"|slow mode"}},
	},
	{
		name:          "user notice becomes a message",
		messageBuffer: 1,
		events:        []chatservice.Event{received(twitch.Event{Kind: twitch.EventUserNotice, UserNotice: twitch.UserNotice{Channel: "alpha", ID: "un1", SystemText: "raid", Text: "hello"}})},
		want:          handleObservation{Messages: []string{"un1|raid hello"}},
	},
	{
		name:   "moderation goes to the moderation stream",
		events: []chatservice.Event{received(twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Channel: "alpha"}})},
		want:   handleObservation{Moderations: 1},
	},
	{
		name:   "user state goes to its stream and drops silently when full",
		events: []chatservice.Event{received(twitch.Event{Kind: twitch.EventUserState, UserState: twitch.UserState{Channel: "alpha"}}), received(twitch.Event{Kind: twitch.EventUserState, UserState: twitch.UserState{Channel: "alpha"}})},
		want:   handleObservation{UserStates: 1},
	},
	{
		name:   "membership goes to its stream and drops silently when full",
		events: []chatservice.Event{received(twitch.Event{Kind: twitch.EventMembership, Membership: twitch.MembershipEvent{Channel: "alpha"}}), received(twitch.Event{Kind: twitch.EventMembership, Membership: twitch.MembershipEvent{Channel: "alpha"}})},
		want:   handleObservation{Memberships: 1},
	},
}

// TestServiceChatSourceHandle pins what handle emits and records for every
// chatservice.Event kind (SHELL-006 characterization).
func TestServiceChatSourceHandle(t *testing.T) {
	for _, tt := range slices.Concat(lifecycleHandleCases, receivedHandleCases) {
		t.Run(tt.name, func(t *testing.T) {
			source, recorder := tt.newSource()
			for _, event := range tt.events {
				source.handle(context.Background(), event)
			}

			got := observeHandle(source, recorder)

			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("handle observation\n got  %+v\n want %+v", got, tt.want)
			}
		})
	}
}

// newSource builds a source whose capture selection is #alpha. The user-state
// and membership streams hold one value so a second one is dropped.
func (c serviceHandleCase) newSource() (*ServiceChatSource, *callRecorder) {
	source := &ServiceChatSource{
		parent:          context.Background(),
		transport:       "irc",
		messages:        make(chan twitch.ChatMessage, c.messageBuffer),
		states:          make(chan ConnectionState, 16),
		moderations:     moderationOutbox{events: make(chan twitch.ModerationEvent, 4)},
		users:           make(chan twitch.UserState, 1),
		memberships:     make(chan twitch.MembershipEvent, 1),
		captureChannels: map[string]bool{"alpha": true},
		disabledCapture: map[string]bool{},
		readyChannels:   map[string]bool{},
	}
	recorder := &callRecorder{err: c.recorderErr}
	if c.recorder == withRecorder {
		source.recorder = recorder
	}
	return source, recorder
}

func observeHandle(source *ServiceChatSource, recorder *callRecorder) handleObservation {
	got := handleObservation{
		Moderations: len(source.Moderations()),
		UserStates:  len(source.UserStates()),
		Memberships: len(source.Memberships()),
		Dropped:     source.DroppedMessages(),
		Malformed:   source.MalformedNotifications(),
		Calls:       recorder.recorded(),
	}
	for states := source.ConnectionStates(); len(states) > 0; {
		state := <-states
		got.States = append(got.States, fmt.Sprintf("%s|%s|%s", state.Status, state.Channel, state.Detail))
	}
	for messages := source.Messages(); len(messages) > 0; {
		message := <-messages
		got.Messages = append(got.Messages, message.ID+"|"+message.Text)
	}
	return got
}

func moderation(channel string) chatservice.Event {
	return received(twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Type: twitch.ModerationMessageDeleted, Channel: channel}})
}

// fillModerations leaves the moderation stream full, as a stalled UI would.
func fillModerations(source *ServiceChatSource) {
	for range cap(source.moderations.events) {
		source.moderations.events <- twitch.ModerationEvent{}
	}
}

// TestServiceChatSourceModerationWaitIsBounded pins the SHELL-007 fix. It
// used to pin the bug: a full moderation stream blocked handle, and with it
// capture, until the UI read. Now handle waits at most
// moderationDeliveryTimeout, then drops the event and counts it.
func TestServiceChatSourceModerationWaitIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, _ := serviceHandleCase{}.newSource()
		fillModerations(source)
		done := make(chan struct{})
		start := time.Now()
		go func() {
			defer close(done)
			source.handle(context.Background(), moderation("alpha"))
		}()

		synctest.Wait()
		select {
		case <-done:
			t.Fatal("handle returned at once while the moderation stream was full, want a bounded wait")
		default:
		}
		time.Sleep(moderationDeliveryTimeout)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatalf("handle still blocked after %v, want it to give up", moderationDeliveryTimeout)
		}

		if waited := time.Since(start); waited != moderationDeliveryTimeout {
			t.Fatalf("handle waited %v, want %v", waited, moderationDeliveryTimeout)
		}
		if got := source.DroppedMessages(); got != 1 {
			t.Fatalf("DroppedMessages() = %d, want the timed-out moderation counted", got)
		}
	})
}

func TestServiceChatSourceModerationDeliveredWhenReadWithinWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, _ := serviceHandleCase{}.newSource()
		fillModerations(source)
		done := make(chan struct{})
		go func() {
			defer close(done)
			source.handle(context.Background(), moderation("alpha"))
		}()
		synctest.Wait()

		<-source.Moderations()
		<-done

		if got := len(source.Moderations()); got != cap(source.moderations.events) {
			t.Fatalf("moderation stream holds %d, want %d with the waiting event delivered", got, cap(source.moderations.events))
		}
		if got := source.DroppedMessages(); got != 0 {
			t.Fatalf("DroppedMessages() = %d, want 0", got)
		}
	})
}

// TestServiceChatSourceModerationBurstDoesNotStallCapture feeds a burst larger
// than the moderation stream to a UI that never reads. The whole burst costs
// one bounded wait, every event still reaches the recorder, and the chat
// message behind the burst is delivered.
func TestServiceChatSourceModerationBurstDoesNotStallCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, recorder := serviceHandleCase{recorder: withRecorder, messageBuffer: 1}.newSource()
		const burst = 129
		start := time.Now()

		for range burst {
			source.handle(context.Background(), moderation("alpha"))
		}
		source.handle(context.Background(), chatMessage("alpha", "m1"))

		if waited := time.Since(start); waited != moderationDeliveryTimeout {
			t.Fatalf("burst held capture for %v, want one wait of %v", waited, moderationDeliveryTimeout)
		}
		if got := len(recorder.recorded()); got != burst+1 {
			t.Fatalf("recorder saw %d records, want %d", got, burst+1)
		}
		if got, want := source.DroppedMessages(), uint64(burst-cap(source.moderations.events)); got != want {
			t.Fatalf("DroppedMessages() = %d, want %d", got, want)
		}
		if got := len(source.Messages()); got != 1 {
			t.Fatalf("message stream holds %d, want the message behind the burst", got)
		}
	})
}

func TestServiceChatSourceModerationWaitsAgainAfterTheUICatchesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, _ := serviceHandleCase{}.newSource()
		fillModerations(source)
		source.handle(context.Background(), moderation("alpha"))
		<-source.Moderations()
		source.handle(context.Background(), moderation("alpha"))
		start := time.Now()

		source.handle(context.Background(), moderation("alpha"))

		if waited := time.Since(start); waited != moderationDeliveryTimeout {
			t.Fatalf("handle waited %v after the UI caught up, want %v", waited, moderationDeliveryTimeout)
		}
		if got := source.DroppedMessages(); got != 2 {
			t.Fatalf("DroppedMessages() = %d, want 2", got)
		}
	})
}

func TestServiceChatSourceModerationGivesUpWhenContextEnds(t *testing.T) {
	source, _ := serviceHandleCase{}.newSource()
	fillModerations(source)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	source.handle(ctx, moderation("alpha"))

	if got := len(source.Moderations()); got != cap(source.moderations.events) {
		t.Fatalf("moderation stream holds %d, want the %d queued before", got, cap(source.moderations.events))
	}
	if got := source.DroppedMessages(); got != 0 {
		t.Fatalf("DroppedMessages() = %d, want 0: shutdown is not a drop", got)
	}
}

// TestServiceChatSourceReportsServiceIdentity pins that the identity comes
// from the running chatservice generation.
func TestServiceChatSourceReportsServiceIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := newFakeTwitchTransport(4)
		identity := twitch.TokenIdentity{UserID: "42", Login: "reader"}
		source, err := NewServiceChatSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Identity: func() twitch.TokenIdentity { return identity },
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}, "eventsub", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()

		if got := source.Identity(); got != identity {
			t.Fatalf("Identity() = %+v, want %+v", got, identity)
		}
	})
}
