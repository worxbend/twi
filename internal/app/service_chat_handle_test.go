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
)

// callRecorder logs each recorder call ServiceChatSource makes and returns
// err from every call. It implements only ChatRecorder; fullRecorder adds
// the optional capabilities handle discovers by type assertion (SHELL-005).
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

type fullRecorder struct{ *callRecorder }

func (r fullRecorder) Loss(_ context.Context, _, _ time.Time, lost uint64) error {
	return r.log(fmt.Sprintf("loss:%d", lost))
}
func (r fullRecorder) ChannelLost(_ context.Context, channel string, _ time.Time) error {
	return r.log("channel_lost:" + channel)
}
func (r fullRecorder) Fail(err error) { _ = r.log("fail:" + err.Error()) }

// recorderKind picks which recorder a handle case wires in.
type recorderKind int

const (
	noRecorder recorderKind = iota
	basicRecorder
	optionalCapabilityRecorder
)

// handleObservation is everything handle can change that a caller sees.
type handleObservation struct {
	States      []string // status|channel|detail
	Messages    []string // id|text
	Moderations int
	UserStates  int
	Memberships int
	Dropped     uint64
	Calls       []string
}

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
		recorder: basicRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventReady, Channel: "alpha"}},
		want:     handleObservation{States: []string{"connected|alpha|joined Twitch irc"}, Calls: []string{"ready:alpha"}},
	},
	{
		name:     "ready on an uncaptured channel skips the recorder",
		recorder: basicRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventReady, Channel: "beta"}},
		want:     handleObservation{States: []string{"connected|beta|joined Twitch irc"}},
	},
	{
		name:        "recorder failure reaches Fail when the recorder has it",
		recorder:    optionalCapabilityRecorder,
		recorderErr: errRecorderBoom,
		events:      []chatservice.Event{{Kind: chatservice.EventReady, Channel: "alpha"}},
		want:        handleObservation{States: []string{"connected|alpha|joined Twitch irc"}, Calls: []string{"ready:alpha", "fail:boom"}},
	},
	{
		// SHELL-005: without a Fail method the error is dropped silently.
		name:        "recorder failure is dropped when the recorder lacks Fail",
		recorder:    basicRecorder,
		recorderErr: errRecorderBoom,
		events:      []chatservice.Event{{Kind: chatservice.EventReady, Channel: "alpha"}},
		want:        handleObservation{States: []string{"connected|alpha|joined Twitch irc"}, Calls: []string{"ready:alpha"}},
	},
	{
		name:     "disconnect gap counts loss, ends coverage and forgets readiness",
		recorder: optionalCapabilityRecorder,
		events: []chatservice.Event{
			{Kind: chatservice.EventReady, Channel: "alpha"},
			{Kind: chatservice.EventGap, Reason: "disconnected", Lost: 2},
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
		recorder: optionalCapabilityRecorder,
		events: []chatservice.Event{
			{Kind: chatservice.EventReady, Channel: "alpha"},
			{Kind: chatservice.EventGap, Reason: "upstream_overflow", Lost: 3},
			roomState("alpha"),
		},
		want: handleObservation{
			States:  []string{"connected|alpha|joined Twitch irc", "connected||capture gap: upstream_overflow"},
			Dropped: 3,
			Calls:   []string{"ready:alpha", "loss:3", "ready:alpha"},
		},
	},
	{
		// SHELL-005: without a Loss method the overflow gap is not recorded.
		name:     "overflow gap records nothing when the recorder lacks Loss",
		recorder: basicRecorder,
		events:   []chatservice.Event{{Kind: chatservice.EventGap, Reason: "upstream_overflow", Lost: 3}},
		want:     handleObservation{States: []string{"connected||capture gap: upstream_overflow"}, Dropped: 3},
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
		recorder: basicRecorder,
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
		recorder:      basicRecorder,
		messageBuffer: 1,
		events:        []chatservice.Event{chatMessage("alpha", "m1")},
		want:          handleObservation{Messages: []string{"m1|hi"}, Calls: []string{"submit:message:alpha"}},
	},
	{
		name:          "message on an uncaptured channel is delivered only",
		recorder:      basicRecorder,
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
		moderations:     make(chan twitch.ModerationEvent, 4),
		users:           make(chan twitch.UserState, 1),
		memberships:     make(chan twitch.MembershipEvent, 1),
		captureChannels: map[string]bool{"alpha": true},
		disabledCapture: map[string]bool{},
		readyChannels:   map[string]bool{},
	}
	recorder := &callRecorder{err: c.recorderErr}
	switch c.recorder {
	case basicRecorder:
		source.recorder = recorder
	case optionalCapabilityRecorder:
		source.recorder = fullRecorder{recorder}
	}
	return source, recorder
}

func observeHandle(source *ServiceChatSource, recorder *callRecorder) handleObservation {
	got := handleObservation{
		Moderations: len(source.Moderations()),
		UserStates:  len(source.UserStates()),
		Memberships: len(source.Memberships()),
		Dropped:     source.DroppedMessages(),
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

// TestServiceChatSourceModerationBlocksUntilRead pins SHELL-007: unlike every
// other stream, a full moderation stream blocks handle (and with it capture)
// until the UI reads or the context ends.
func TestServiceChatSourceModerationBlocksUntilRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, _ := serviceHandleCase{}.newSource()
		for range cap(source.moderations) {
			source.moderations <- twitch.ModerationEvent{}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			source.handle(context.Background(), received(twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Channel: "alpha"}}))
		}()

		synctest.Wait()
		select {
		case <-done:
			t.Fatal("handle returned while the moderation stream was full, want it to block")
		default:
		}
		<-source.Moderations()
		<-done
	})
}

func TestServiceChatSourceModerationGivesUpWhenContextEnds(t *testing.T) {
	source, _ := serviceHandleCase{}.newSource()
	for range cap(source.moderations) {
		source.moderations <- twitch.ModerationEvent{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	source.handle(ctx, received(twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Channel: "alpha"}}))

	if got := len(source.Moderations()); got != cap(source.moderations) {
		t.Fatalf("moderation stream holds %d, want the %d queued before", got, cap(source.moderations))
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
				Channels: []string{"alpha"},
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
