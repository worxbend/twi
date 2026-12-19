package livechat_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// overflowScriptReader joins alpha and beta, drops five events, delivers one
// alpha message, then disconnects. The unselected fence message makes the
// service handle every join before it sees the drop.
type overflowScriptReader struct {
	dropped      atomic.Uint64
	connected    atomic.Bool
	disconnected chan struct{}
}

func (r *overflowScriptReader) Close() error          { return nil }
func (r *overflowScriptReader) DroppedEvents() uint64 { return r.dropped.Load() }
func (r *overflowScriptReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event)
	if r.connected.Swap(true) {
		go func() { <-ctx.Done(); close(events) }() // a reconnect stays quiet
		return events, nil
	}
	go func() {
		defer close(events)
		script := []twitch.Event{
			{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}},
			{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "beta"}},
			{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "fence", Channel: "zeta", AuthorLogin: "viewer", Text: "unselected"}},
			{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "after-overflow", Channel: "alpha", AuthorLogin: "viewer", Text: "hi"}},
			{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}},
		}
		for i, e := range script {
			if i == 3 {
				r.dropped.Store(5)
			}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
		close(r.disconnected)
		<-ctx.Done()
	}()
	return events, nil
}

// TestServiceSourceCaptureFollowsADR0008 drives the chat UI's capture path
// end to end: chatservice, ServiceSource and capture.Recorder over SQLite.
// Since T-097 the disconnect writes a reason gap per ready channel, and the
// never-ready gamma gets no row (ADR 0008 addendum rules 2-4).
func TestServiceSourceCaptureFollowsADR0008(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	store, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	selected := []string{"alpha", "beta", "gamma"}
	rec, err := capture.Open(context.Background(), store, twitchtest.MustChannels(selected...), automation.TransportIRC, capture.Options{SessionPrefix: "tui-"})
	if err != nil {
		t.Fatal(err)
	}
	reader := &overflowScriptReader{disconnected: make(chan struct{})}
	source, err := livechat.NewServiceSource(context.Background(), func(context.Context) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{
			Channels:     twitchtest.MustChannels(selected...),
			AllowPartial: true,
			Factory:      func(context.Context) (chatservice.Reader, error) { return reader, nil },
		})
	}, automation.TransportIRC, rec)
	if err != nil {
		t.Fatal(err)
	}
	<-reader.disconnected
	waitForState(t, source, livechat.ConnectionReconnecting)
	source.Close()
	if err = rec.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}

	got := storedGaps(t, path)

	want := []string{"alpha disconnected", "alpha upstream_overflow lost=-", "beta disconnected", "beta upstream_overflow lost=-"}
	if !slices.Equal(got, want) {
		t.Fatalf("gaps = %q, want %q", got, want)
	}
}

func waitForState(t *testing.T, source *livechat.ServiceSource, status livechat.ConnectionStatus) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case state := <-source.ConnectionStates():
			if state.Status == status {
				return
			}
		case <-timeout:
			t.Fatalf("no %s state", status)
		}
	}
}

func storedGaps(t *testing.T, path string) []string {
	t.Helper()
	s, err := sqlite.OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var gaps []string
	for _, gap := range status.Gaps {
		line := gap.Channel + " " + gap.Cause
		if gap.Cause == string(chatservice.GapUpstreamOverflow) {
			lost := "-"
			if gap.Lost != nil {
				lost = fmt.Sprint(*gap.Lost)
			}
			line += " lost=" + lost
		}
		gaps = append(gaps, line)
	}
	slices.Sort(gaps)
	return gaps
}

// earlyRoomStateJoinClient emits EventRoomState for a joined channel and waits
// for onRoomState before returning from Join, deterministically reproducing a
// fast IRC ROOMSTATE arriving before Join returns.
type earlyRoomStateJoinClient struct {
	events      chan twitch.Event
	onRoomState func(channel string)
}

func (c *earlyRoomStateJoinClient) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	out := make(chan twitch.Event, 16)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-c.events:
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
func (c *earlyRoomStateJoinClient) Send(context.Context, twitch.OutboundMessage) error { return nil }
func (c *earlyRoomStateJoinClient) Close() error                                       { return nil }
func (c *earlyRoomStateJoinClient) Part(context.Context, string) error                 { return nil }
func (c *earlyRoomStateJoinClient) Join(_ context.Context, channels ...string) error {
	for _, channel := range channels {
		c.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}}
		if c.onRoomState != nil {
			c.onRoomState(channel)
		}
		c.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{
			ID: "msg-" + channel, Channel: channel, AuthorLogin: "viewer", Text: "hi " + channel, Timestamp: time.Now().UTC(),
		}}
	}
	return nil
}

func waitForIRCState(t *testing.T, source *livechat.IRCSource, status livechat.ConnectionStatus, channel string) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case st := <-source.ConnectionStates():
			if st.Status == status && (channel == "" || st.Channel == channel) {
				return
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %s state on %q", status, channel)
		}
	}
}

func assertRuntimeJoinRecorded(t *testing.T, path string) {
	t.Helper()
	reader, err := sqlite.OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	sessions, err := (sqlite.SessionReader{Store: reader}).Sessions(t.Context(), history.SessionQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || len(sessions[0].Channels) != 2 {
		t.Fatalf("sessions = %+v, want 1 session covering alpha and beta", sessions)
	}
	if sessions[0].Channels[0].Channel != "alpha" || sessions[0].Channels[1].Channel != "beta" || sessions[0].Channels[1].Messages != 1 || len(sessions[0].Channels[1].Intervals) == 0 {
		t.Fatalf("session channels = %+v, want alpha and beta(1 message with capture interval)", sessions[0].Channels)
	}
	if got, want := storedGaps(t, path), []string{"alpha disconnected", "beta disconnected"}; !slices.Equal(got, want) {
		t.Fatalf("gaps = %q, want %q", got, want)
	}
}

// TestIRCSourceRuntimeJoinRecordsEarlyRoomState guards against a fast ROOMSTATE
// arriving before Join returns: the recorder must already have selected the
// channel so its capture interval is opened, its session entry appears, and
// disconnect gaps include it.
func TestIRCSourceRuntimeJoinRecordsEarlyRoomState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	store, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := capture.Open(context.Background(), store, twitchtest.MustChannels("alpha"), automation.TransportIRC, capture.Options{SessionPrefix: "tui-"})
	if err != nil {
		t.Fatal(err)
	}
	var source *livechat.IRCSource
	client := &earlyRoomStateJoinClient{
		events: make(chan twitch.Event, 16),
		onRoomState: func(channel string) {
			// Wait until ServiceSource has handled ROOMSTATE (and offered it to
			// the recorder) before Join returns.
			waitForIRCState(t, source, livechat.ConnectionConnected, channel)
		},
	}
	source, err = livechat.NewIRCSource(context.Background(), func(context.Context) (twitch.ChatClient, error) {
		return client, nil
	}, []string{"alpha"}, rec, nil)
	if err != nil {
		t.Fatal(err)
	}
	client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	if err := source.JoinChannel(t.Context(), "beta"); err != nil {
		t.Fatalf("JoinChannel(beta) = %v", err)
	}
	select {
	case msg := <-source.Messages():
		if msg.ID != "msg-beta" || msg.Channel != "beta" {
			t.Fatalf("message = %+v, want msg-beta on beta", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for msg-beta")
	}
	// Disconnect to verify beta is marked ready for gap accounting too.
	client.events <- twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}}
	waitForIRCState(t, source, livechat.ConnectionReconnecting, "")
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	assertRuntimeJoinRecorded(t, path)
}
