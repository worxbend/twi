package livechat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
)

// These tests pin what IRCSource does between two transports and when a
// startup channel never becomes ready. They run in a synctest bubble, so
// chatservice's reconnect backoff and readiness deadline run on fake time.

// openReconnectWindow ends first and waits until chatservice has dropped it
// and is waiting out its reconnect backoff, so no transport is current.
func openReconnectWindow(first *fakeTwitchTransport) {
	_ = first.Close()
	synctest.Wait()
}

// closeReconnectWindow lets the backoff pass, so chatservice adopts the next
// transport and IRCSource replays runtime channels on it. One second is far
// below the 30 s readiness deadline the adopted transport starts with.
func closeReconnectWindow() {
	time.Sleep(time.Second)
	synctest.Wait()
}

func TestIRCSourceReplaysAJoinMadeDuringTheReconnectWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := newFakeTwitchTransport(4), newFakeTwitchTransport(4)
		recorder := &callRecorder{}
		client := startServiceIRCClient(t, recorder, first, second)
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Wait()

		openReconnectWindow(first)
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatalf("JoinChannel during the reconnect window = %v, want nil", err)
		}
		if got := recorder.recorded(); !slices.Contains(got, "join:beta") {
			t.Errorf("recorder calls = %v, want join:beta", got)
		}
		closeReconnectWindow()

		if !second.connectCalled() {
			t.Fatal("replacement transport never connected")
		}
		if got := second.joinedChannels(); !slices.Equal(got, []string{"beta"}) {
			t.Errorf("replacement joined %v, want [beta]: the channel opened during the reconnect window was lost", got)
		}
	})
}

func TestIRCSourceReplaysAPartMadeDuringTheReconnectWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := newFakeTwitchTransport(4), newFakeTwitchTransport(4)
		recorder := &callRecorder{}
		client := startServiceIRCClient(t, recorder, first, second)
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		if err := client.JoinChannel(context.Background(), "beta"); err != nil {
			t.Fatalf("JoinChannel(beta) = %v", err)
		}
		synctest.Wait()

		openReconnectWindow(first)
		// alpha is a startup channel; beta was joined at runtime, so a replay
		// that missed the part would join beta again.
		for _, channel := range []string{"alpha", "beta"} {
			if err := client.PartChannel(context.Background(), channel); err != nil {
				t.Fatalf("PartChannel(%s) during the reconnect window = %v, want nil", channel, err)
			}
		}
		if got := recorder.recorded(); !slices.Contains(got, "part:alpha") || !slices.Contains(got, "part:beta") {
			t.Errorf("recorder calls = %v, want part:alpha and part:beta", got)
		}
		closeReconnectWindow()

		if got := second.departedChannels(); !slices.Equal(got, []string{"alpha", "beta"}) {
			t.Errorf("replacement parted %v, want [alpha beta]", got)
		}
		if got := second.joinedChannels(); len(got) != 0 {
			t.Errorf("replacement joined %v, want nothing: the replay undid a part made during the reconnect window", got)
		}
	})
}

func TestIRCSourceRefusesAChannelChangeOnceClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := startServiceIRCClient(t, nil, newFakeTwitchTransport(4))
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		if err := client.JoinChannel(context.Background(), "beta"); !errors.Is(err, ErrDisconnected) {
			t.Errorf("JoinChannel after Close = %v, want ErrDisconnected", err)
		}
		if err := client.PartChannel(context.Background(), "alpha"); !errors.Is(err, ErrDisconnected) {
			t.Errorf("PartChannel after Close = %v, want ErrDisconnected", err)
		}
	})
}

// TestIRCSourceKeepsHealthyChannelsWhenOneNeverBecomesReady pins that a
// startup channel that never sends ROOMSTATE (a misspelled, suspended or
// banned-from channel) fails alone: the healthy channel keeps its transport.
func TestIRCSourceKeepsHealthyChannelsWhenOneNeverBecomesReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := newFakeTwitchTransport(8)
		queue := &transportQueue{transports: []twitch.ChatClient{first}}
		client, err := NewIRCSource(context.Background(), queue.next, []string{"alpha", "typoo"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Wait()
		drainStates(client)

		time.Sleep(31 * time.Second)
		synctest.Wait()

		if got, want := drainStates(client), []string{"failed|typoo|channel readiness timed out"}; !slices.Equal(got, want) {
			t.Errorf("states after the readiness deadline = %v, want %v", got, want)
		}
		if first.closedCalled() {
			t.Fatal("the transport closed: alpha lost its session because typoo never became ready")
		}
		first.emit(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "m1", Channel: "alpha", Text: "still here"}})
		synctest.Wait()
		select {
		case message := <-client.Messages():
			if message.ID != "m1" || message.Channel != "alpha" {
				t.Errorf("message = %+v, want m1 in alpha", message)
			}
		default:
			t.Error("alpha delivered no message after typoo was excluded")
		}
	})
}

// RUN-6: the TUI's IRC source rides out a network outage of any length. It
// gave up after chatservice's headless budget of five refused dials, about
// 8 s of backoff, and the user had to press ctrl+r. Here 20 dials are
// refused before the network returns, and the source reconnects on its
// own without reporting a failure.
func TestIRCSourceReconnectsAfterALongOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := newFakeTwitchTransport(4), newFakeTwitchTransport(4)
		var dials, refused atomic.Int32
		factory := func(context.Context) (twitch.ChatClient, error) {
			switch dials.Add(1) {
			case 1:
				return first, nil
			case 22:
				return second, nil
			default:
				refused.Add(1)
				return nil, errors.New("dial tcp: network is unreachable")
			}
		}
		client, err := NewIRCSource(context.Background(), factory, []string{"alpha"}, nil, debuglog.Logger{})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		first.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		second.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
		synctest.Wait()
		drainStates(client)

		openReconnectWindow(first)
		time.Sleep(5 * time.Minute)
		synctest.Wait()

		if refused.Load() != 20 || !second.connectCalled() {
			t.Fatalf("refused %d dials, replacement connected %t; want 20 refused, then the replacement", refused.Load(), second.connectCalled())
		}
		for _, state := range drainStates(client) {
			if strings.HasPrefix(state, string(ConnectionFailed)) {
				t.Errorf("state %q: the outage ended the session", state)
			}
		}
	})
}
