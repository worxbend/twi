package cli

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func readyEvent(channel string) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReady, Channel: channel}
}

func messageEvent(channel, id string) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReceived, Twitch: twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: id, Channel: channel, AuthorLogin: "viewer", Text: "hi"}}}
}

type consumeLiveCase struct {
	name         string
	channels     []string
	count        int
	allowPartial bool
	events       []chatservice.Event
	wantCode     exitCode
	wantIDs      []string // message ids on stdout, in order
	wantStderr   string
}

var errDialRefused = errors.New("dial refused")

var consumeLiveCases = []consumeLiveCase{
	{name: "messages before readiness are held then flushed in order", count: 2, events: []chatservice.Event{messageEvent("alpha", "m1"), readyEvent("alpha"), messageEvent("alpha", "m2")}, wantIDs: []string{"m1", "m2"}},
	{name: "count stops the stream", count: 1, events: []chatservice.Event{readyEvent("alpha"), messageEvent("alpha", "m1"), messageEvent("alpha", "m2")}, wantIDs: []string{"m1"}},
	{name: "other channels are ignored", count: 1, events: []chatservice.Event{readyEvent("alpha"), messageEvent("beta", "b1"), messageEvent("alpha", "m1")}, wantIDs: []string{"m1"}},
	{name: "closed stream is a connection failure", wantCode: 4, wantStderr: "connection_failed: reader stopped"},
	{name: "failed event is classified", events: []chatservice.Event{{Kind: chatservice.EventFailed, Err: twitch.ErrAuthFailed}}, wantCode: 3, wantStderr: "channel_unavailable: "},
	{name: "auth gap exits 3", events: []chatservice.Event{{Kind: chatservice.EventGap, Gap: chatservice.GapAuthorizationFailed, Err: twitch.ErrAuthFailed}}, wantCode: 3, wantStderr: "auth_failed: "},
	{name: "authorization gap waits for the terminal event", events: []chatservice.Event{{Kind: chatservice.EventGap, Gap: chatservice.GapAuthorizationFailed, Err: errDialRefused}, {Kind: chatservice.EventFailed, Err: errDialRefused}}, wantCode: 4, wantStderr: "capture_gap: authorization_failed\nchannel_unavailable: dial refused"},
	{name: "gap without partial exits 6", events: []chatservice.Event{readyEvent("alpha"), {Kind: chatservice.EventGap, Gap: chatservice.GapDisconnected}}, wantCode: 6, wantStderr: "capture_gap: disconnected"},
	{name: "overflow gap under partial keeps readiness", count: 1, allowPartial: true, events: []chatservice.Event{readyEvent("alpha"), {Kind: chatservice.EventGap, Gap: chatservice.GapUpstreamOverflow}, messageEvent("alpha", "m1")}, wantIDs: []string{"m1"}, wantStderr: "capture_gap: upstream_overflow"},
	{name: "unavailable channel no longer blocks readiness", channels: []string{"alpha", "beta"}, count: 1, allowPartial: true, events: []chatservice.Event{{Kind: chatservice.EventUnavailable, Channel: "beta", Reason: "channel readiness timed out"}, messageEvent("alpha", "m1"), readyEvent("alpha")}, wantIDs: []string{"m1"}, wantStderr: "channel_unavailable: #beta excluded: channel readiness timed out"},
}

// TestConsumeLiveExitCodesAndOutput pins consumeLive's readiness buffering,
// filtering and exit codes over a closed, pre-filled event stream.
func TestConsumeLiveExitCodesAndOutput(t *testing.T) {
	t.Parallel()
	for _, tt := range consumeLiveCases {
		t.Run(tt.name, func(t *testing.T) {
			events := make(chan chatservice.Event, len(tt.events))
			for _, event := range tt.events {
				events <- event
			}
			close(events)
			var stdout, stderr bytes.Buffer

			code := consumeLive(context.Background(), tt.options(), events, &stdout, &stderr)

			if code != tt.wantCode {
				t.Fatalf("code = %d, want %d (stderr %q)", code, tt.wantCode, stderr.String())
			}
			if got := messageIDsInOrder(stdout.String(), tt.events); !slices.Equal(got, tt.wantIDs) {
				t.Fatalf("stdout ids = %v, want %v\n%s", got, tt.wantIDs, stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func (c consumeLiveCase) options() consumeOptions {
	channels := c.channels
	if channels == nil {
		channels = []string{"alpha"}
	}
	o := consumeOptions{streamLimits: streamLimits{count: c.count}, allowPartial: c.allowPartial, transport: "irc"}
	o.channels = channels
	o.format = "jsonl"
	return o
}

// messageIDsInOrder lists the ids of events' messages in the order they
// appear in output.
func messageIDsInOrder(output string, events []chatservice.Event) []string {
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		for _, event := range events {
			id := event.Twitch.Message.ID
			if id != "" && strings.Contains(line, `"`+id+`"`) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func TestConsumeLiveReturnsZeroWhenContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer

	code := consumeLive(ctx, consumeLiveCase{}.options(), make(chan chatservice.Event), &stdout, &stderr)

	if code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("code = %d, stdout %q, stderr %q; want 0 and no output", code, stdout.String(), stderr.String())
	}
}

type closingTestReader struct {
	events []twitch.Event
	closed atomic.Bool
}

func (r *closingTestReader) Close() error {
	r.closed.Store(true)
	return nil
}

func (r *closingTestReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	ch := make(chan twitch.Event, len(r.events))
	for _, ev := range r.events {
		ch <- ev
	}
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

func TestRunConsumeDrainsServiceAndClosesTransportBeforeReturn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reader := &closingTestReader{events: []twitch.Event{
			{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}},
			{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "m1", Channel: "alpha", AuthorLogin: "viewer", Text: "hi"}},
		}}
		r := newTestRunner(t)
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}
		var stdout, stderr bytes.Buffer

		code := r.runConsume(context.Background(), invocation{
			args:   []string{"--channel", "alpha", "--count", "1"},
			stdout: &stdout,
			stderr: &stderr,
		})

		if code != exitOK {
			t.Fatalf("code = %d, want 0; stderr=%q", code, stderr.String())
		}
		if !reader.closed.Load() {
			t.Fatal("runConsume returned before chatservice closed its transport")
		}
	})
}

func TestRunConsumeFlagErrorDoesNotDuplicateDiagnostic(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	var stdout, stderr bytes.Buffer

	code := r.runConsume(context.Background(), invocation{
		args:   []string{"--nope"},
		stdout: &stdout,
		stderr: &stderr,
	})

	if code != exitUsage {
		t.Fatalf("code = %d, want %d; stderr=%q", code, exitUsage, stderr.String())
	}
	if strings.Contains(stderr.String(), "invalid_arguments:") {
		t.Fatalf("stderr duplicated flag error as dataDiagnostic: %q", stderr.String())
	}
}
