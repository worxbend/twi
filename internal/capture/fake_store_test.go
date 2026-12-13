package capture

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

// fakeStore logs every store call. A non-nil gate blocks the named call
// until the gate is closed, and entered (buffered) signals the first such
// call; appendErr fails every AppendBatch; beats logs every Heartbeat;
// commitDelay is how long each AppendBatch takes, on a synctest fake clock.
type fakeStore struct {
	mu          sync.Mutex
	calls       []string
	gaps        []history.Gap
	gateCall    string
	gate        chan struct{}
	entered     chan struct{}
	appendErr   error
	appendFn    func(context.Context, []automation.Record) error
	beats       bool
	heartbeatFn func(context.Context) error
	commitDelay time.Duration
}

func (s *fakeStore) log(call string) {
	s.mu.Lock()
	gated := s.gate != nil && s.gateCall == call
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	if gated {
		// Tests wait for the first gated call only; later ones must not block.
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.gate
	}
}

func (s *fakeStore) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func (s *fakeStore) storedGaps() []history.Gap {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.gaps)
}

func (s *fakeStore) BeginCapture(_ context.Context, channel, _ string, _ automation.Transport, _ time.Time) error {
	s.log("begin:" + channel)
	return nil
}

func (s *fakeStore) EndCapture(_ context.Context, _ string, _ time.Time, clean bool) error {
	s.log(fmt.Sprintf("end:clean=%t", clean))
	return nil
}

func (s *fakeStore) EndChannelCapture(_ context.Context, channel, _ string, _ time.Time, _ bool) error {
	s.log("end_channel:" + channel)
	return nil
}

func (s *fakeStore) AddGap(_ context.Context, g history.Gap) error {
	s.mu.Lock()
	s.gaps = append(s.gaps, g)
	s.mu.Unlock()
	s.log("gap:" + g.Channel + ":" + g.Cause)
	return nil
}

func (s *fakeStore) AppendBatch(ctx context.Context, records []automation.Record) ([]history.AppendResult, error) {
	s.log(fmt.Sprintf("append:%d", len(records)))
	if s.appendFn != nil {
		return nil, s.appendFn(ctx, records)
	}
	time.Sleep(s.commitDelay)
	return nil, s.appendErr
}

func (s *fakeStore) Heartbeat(ctx context.Context, _ string, _ time.Time) error {
	if s.beats {
		s.log("heartbeat")
	}
	if s.heartbeatFn != nil {
		return s.heartbeatFn(ctx)
	}
	return nil
}

func readyEvent(channel string, at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReady, Channel: channel, At: at}
}

func overflowEvent(since, at time.Time, lost uint64) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventGap, Gap: chatservice.GapUpstreamOverflow, Since: since, At: at, Lost: lost}
}

func disconnectEvent(at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventGap, Gap: chatservice.GapDisconnected, At: at}
}

func messageEvent(channel, id string, at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReceived, At: at, Twitch: twitch.Event{
		Kind:    twitch.EventMessage,
		Message: twitch.ChatMessage{ID: id, Channel: channel, AuthorLogin: "viewer", Text: "hi"},
	}}
}

func roomStateEvent(channel string, at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReceived, At: at, Twitch: twitch.Event{
		Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel},
	}}
}

func chatserviceFailed(at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventFailed, At: at, Err: twitch.ErrAuthFailed}
}
