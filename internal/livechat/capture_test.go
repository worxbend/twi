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
