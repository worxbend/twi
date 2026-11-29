package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// overflowScriptReader plays the ADR 0008 overflow script: each joined
// channel becomes ready, the reader drops five events, one alpha message
// arrives, then the transport disconnects.
type overflowScriptReader struct {
	joined  []string
	dropped atomic.Uint64
}

func (r *overflowScriptReader) Close() error          { return nil }
func (r *overflowScriptReader) DroppedEvents() uint64 { return r.dropped.Load() }
func (r *overflowScriptReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event)
	go func() {
		defer close(events)
		send := func(e twitch.Event) bool {
			select {
			case events <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for _, channel := range r.joined {
			if !send(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}}) {
				return
			}
		}
		// The service checks the drop counter as soon as it receives an
		// event, before handling it. The unselected fence message makes sure
		// the last join was handled before the drop, so the overflow gap
		// lands after every ready event and before the alpha message.
		if !send(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "fence", Channel: "zeta", AuthorLogin: "viewer", Text: "unselected"}}) {
			return
		}
		r.dropped.Store(5)
		if !send(twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "after-overflow", Channel: "alpha", AuthorLogin: "viewer", Text: "hi"}}) {
			return
		}
		if !send(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect}}) {
			return
		}
		<-ctx.Done()
	}()
	return events, nil
}

// recordedCoverage is the history a recorder left behind, as sorted
// one-line summaries. A capture reads "<channel> <start>-<end>", where a
// boundary is overflow or disconnect when it falls on that gap, else join
// (start) or exit (end). A gap reads "<channel> <cause> lost=<n|->".
type recordedCoverage struct {
	captures []string
	gaps     []string
}

type recordOverflowCase struct {
	name     string
	selected []string
	ready    []string
	// today pins what `twi record` writes now; target is the ADR 0008
	// addendum rule that T-097's shared recorder must meet.
	today, target recordedCoverage
}

var recordOverflowCases = []recordOverflowCase{
	{
		name:     "two ready, one selected channel never ready",
		selected: []string{"alpha", "beta", "gamma"},
		ready:    []string{"alpha", "beta"},
		today: recordedCoverage{
			captures: []string{"alpha join-overflow", "alpha overflow-disconnect", "beta join-overflow", "beta overflow-disconnect"},
			gaps: []string{
				"alpha disconnected lost=-", "alpha upstream_overflow lost=-",
				"beta disconnected lost=-", "beta upstream_overflow lost=-",
				"gamma disconnected lost=-", "gamma upstream_overflow lost=-",
			},
		},
		target: recordedCoverage{
			captures: []string{"alpha join-disconnect", "beta join-disconnect"},
			gaps: []string{
				"alpha disconnected lost=-", "alpha upstream_overflow lost=-",
				"beta disconnected lost=-", "beta upstream_overflow lost=-",
			},
		},
	},
	{
		name:     "one ready of two selected channels",
		selected: []string{"alpha", "beta"},
		ready:    []string{"alpha"},
		today: recordedCoverage{
			captures: []string{"alpha join-overflow", "alpha overflow-disconnect"},
			gaps:     []string{"alpha disconnected lost=-", "alpha upstream_overflow lost=-", "beta disconnected lost=-", "beta upstream_overflow lost=-"},
		},
		target: recordedCoverage{
			captures: []string{"alpha join-disconnect"},
			gaps:     []string{"alpha disconnected lost=-", "alpha upstream_overflow lost=5"},
		},
	},
}

// TestRecordCommandOverflowCoverage pins the coverage and gap rows `twi
// record` writes for ready, overflow(lost=5), message, disconnect.
func TestRecordCommandOverflowCoverage(t *testing.T) {
	for _, tt := range recordOverflowCases {
		t.Run(tt.name, func(t *testing.T) {
			path := runRecordOverflowScript(t, tt.selected, tt.ready)

			assertRecordedCoverage(t, path, tt.today)
		})
	}
}

// TestRecordCommandOverflowCoverageTarget holds the ADR 0008 addendum rule
// for the whole script. T-097 enables it when `twi record` drives the shared
// capture recorder.
func TestRecordCommandOverflowCoverageTarget(t *testing.T) {
	t.Skip("T-097: enable when twi record drives capture.Recorder (ADR 0008 addendum)")
	for _, tt := range recordOverflowCases {
		t.Run(tt.name, func(t *testing.T) {
			path := runRecordOverflowScript(t, tt.selected, tt.ready)

			assertRecordedCoverage(t, path, tt.target)
		})
	}
}

// runRecordOverflowScript records the overflow script into a temp store and
// returns its path. The reconnect after the disconnect is refused, so the
// command ends with exit 4.
func runRecordOverflowScript(t *testing.T, selected, ready []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	r := newRunner()
	r.recordReader = func(context.Context, dataOptions, automation.Transport) (*chatservice.Service, error) {
		dials := 0
		return chatservice.New(chatservice.Config{
			Channels:      twitchtest.MustChannels(selected...),
			MaxReconnects: 1,
			Factory: func(context.Context) (chatservice.Reader, error) {
				dials++
				if dials > 1 {
					return nil, errors.New("dial refused")
				}
				return &overflowScriptReader{joined: ready}, nil
			},
		})
	}
	args := []string{"--history", path}
	for _, channel := range selected {
		args = append(args, "--channel", channel)
	}
	var stdout, stderr bytes.Buffer

	if code := r.runRecord(context.Background(), args, &stdout, &stderr); code != exitUnavailable {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitUnavailable, stderr.String())
	}
	return path
}

func assertRecordedCoverage(t *testing.T, path string, want recordedCoverage) {
	t.Helper()
	store, err := history.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, _, err := store.ReadAfter(context.Background(), history.Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].ID != "after-overflow" {
		t.Fatalf("stored records = %v, %v; want the one message after the overflow", rows, err)
	}
	status, err := store.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := summarizeCoverage(status)
	if !slices.Equal(got.captures, want.captures) {
		t.Errorf("captures = %q, want %q", got.captures, want.captures)
	}
	if !slices.Equal(got.gaps, want.gaps) {
		t.Errorf("gaps = %q, want %q", got.gaps, want.gaps)
	}
}

// summarizeCoverage renders status as recordedCoverage. The overflow instant
// is the overflow gap's end minus its 1ns exclusive bound; the disconnect
// instant is the disconnected gap's start.
func summarizeCoverage(status history.StoreStatus) recordedCoverage {
	var overflowAt, disconnectAt time.Time
	out := recordedCoverage{}
	for _, gap := range status.Gaps {
		switch gap.Cause {
		case string(chatservice.GapUpstreamOverflow):
			overflowAt = gap.End.Add(-time.Nanosecond)
		case string(chatservice.GapDisconnected):
			disconnectAt = gap.Start
		}
		lost := "-"
		if gap.Lost != nil {
			lost = fmt.Sprint(*gap.Lost)
		}
		out.gaps = append(out.gaps, fmt.Sprintf("%s %s lost=%s", gap.Channel, gap.Cause, lost))
	}
	label := func(at time.Time, otherwise string) string {
		switch {
		case !overflowAt.IsZero() && at.Equal(overflowAt):
			return "overflow"
		case !disconnectAt.IsZero() && at.Equal(disconnectAt):
			return "disconnect"
		}
		return otherwise
	}
	for _, capture := range status.Captures {
		end := "open"
		if capture.Ended != nil {
			end = label(*capture.Ended, "exit")
		}
		out.captures = append(out.captures, capture.Channel+" "+label(capture.Started, "join")+"-"+end)
	}
	slices.Sort(out.captures)
	slices.Sort(out.gaps)
	return out
}

// hugeMessage is a chat message whose stored record exceeds the 1 MiB
// payload cap, so every AppendBatch that holds it fails.
func hugeMessage(channel string) twitch.Event {
	return twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "too-large", Channel: channel, AuthorLogin: "viewer", Text: strings.Repeat("x", 1<<20)}}
}

// storageFailureReader joins alpha, delivers one message storage cannot
// accept, then idles until closed.
type storageFailureReader struct{}

func (storageFailureReader) Close() error { return nil }
func (storageFailureReader) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event, 2)
	events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	events <- hugeMessage("alpha")
	go func() { <-ctx.Done(); close(events) }()
	return events, nil
}

// recordStorageFailure is what `twi record` leaves behind after a batch it
// cannot store, and the wall-clock bounds of the run.
type recordStorageFailure struct {
	before, after time.Time
	status        history.StoreStatus
}

// runRecordStorageFailure records alpha and beta, where only alpha joins and
// its one message is too large to store. The command ends with exit 7.
func runRecordStorageFailure(t *testing.T) recordStorageFailure {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	r := newRunner()
	r.recordReader = func(context.Context, dataOptions, automation.Transport) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{
			Channels: twitchtest.MustChannels("alpha", "beta"),
			Factory:  func(context.Context) (chatservice.Reader, error) { return storageFailureReader{}, nil },
		})
	}
	var stdout, stderr bytes.Buffer
	out := recordStorageFailure{before: time.Now().UTC()}

	code := r.runRecord(context.Background(), []string{"--channel", "alpha", "--channel", "beta", "--history", path}, &stdout, &stderr)

	out.after = time.Now().UTC()
	if code != exitLocalIO {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitLocalIO, stderr.String())
	}
	store, err := history.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if out.status, err = store.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRecordCommandStorageFailureGap pins the gap `twi record` writes when a
// batch cannot be stored: cause recorder_storage_failure, ready channels only
// (beta never joins), from the earlier of the last durable write and the
// oldest pending record to 1ns after the failure. The deferred final flush
// retries the failed batch, fails again and writes the same gap twice.
func TestRecordCommandStorageFailureGap(t *testing.T) {
	got := runRecordStorageFailure(t)

	if len(got.status.Gaps) != 2 {
		t.Fatalf("gaps = %+v, want the failure gap written twice", got.status.Gaps)
	}
	for _, gap := range got.status.Gaps {
		if gap.Channel != "alpha" || gap.Cause != "recorder_storage_failure" || gap.Lost != nil {
			t.Errorf("gap = %+v, want an alpha recorder_storage_failure gap without a count", gap)
		}
		if gap.Start.Before(got.before) || !gap.End.After(gap.Start) || gap.End.After(got.after.Add(time.Nanosecond)) {
			t.Errorf("gap interval %s..%s outside the run %s..%s", gap.Start, gap.End, got.before, got.after)
		}
	}
	captures := got.status.Captures
	if len(captures) != 1 || captures[0].Channel != "alpha" || captures[0].Clean || captures[0].Ended == nil {
		t.Fatalf("captures = %+v, want one ended unclean alpha capture", captures)
	}
}

// TestRecordCommandStorageFailureGapTarget holds the ADR 0008 addendum rule:
// one storage-failure gap per ready channel per failure. T-097 enables it.
func TestRecordCommandStorageFailureGapTarget(t *testing.T) {
	t.Skip("T-097: enable when capture.Recorder owns the storage-failure gap (ADR 0008 addendum)")
	got := runRecordStorageFailure(t)

	if len(got.status.Gaps) != 1 || got.status.Gaps[0].Channel != "alpha" {
		t.Fatalf("gaps = %+v, want one gap for ready alpha", got.status.Gaps)
	}
}
