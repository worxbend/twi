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
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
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
	// target is the ADR 0008 addendum rule (T-096); `twi record` meets it
	// through capture.Recorder since T-097.
	target recordedCoverage
}

var recordOverflowCases = []recordOverflowCase{
	{
		name:     "two ready, one selected channel never ready",
		selected: []string{"alpha", "beta", "gamma"},
		ready:    []string{"alpha", "beta"},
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
		target: recordedCoverage{
			captures: []string{"alpha join-disconnect"},
			gaps:     []string{"alpha disconnected lost=-", "alpha upstream_overflow lost=5"},
		},
	},
}

// TestRecordCommandOverflowCoverageTarget holds the ADR 0008 addendum rule
// for ready, overflow(lost=5), message, disconnect. It replaced the T-096 pin
// of the old rows (gaps for never-ready channels) when T-097 moved `twi
// record` onto capture.Recorder.
func TestRecordCommandOverflowCoverageTarget(t *testing.T) {
	t.Parallel()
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
	r := newTestRunner(t)
	r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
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

	if code := r.runRecord(context.Background(), invocation{args: args, stdout: &stdout, stderr: &stderr}); code != exitUnavailable {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitUnavailable, stderr.String())
	}
	return path
}

func assertRecordedCoverage(t *testing.T, path string, want recordedCoverage) {
	t.Helper()
	store, err := sqlite.OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rows, _, err := store.ReadAfter(context.Background(), history.Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "after-overflow" {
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
	r := newTestRunner(t)
	r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
		return chatservice.New(chatservice.Config{
			Channels: twitchtest.MustChannels("alpha", "beta"),
			Factory:  func(context.Context) (chatservice.Reader, error) { return storageFailureReader{}, nil },
		})
	}
	var stdout, stderr bytes.Buffer
	out := recordStorageFailure{before: time.Now().UTC()}

	code := r.runRecord(context.Background(), invocation{args: []string{"--channel", "alpha", "--channel", "beta", "--history", path}, stdout: &stdout, stderr: &stderr})

	out.after = time.Now().UTC()
	if code != exitLocalIO {
		t.Fatalf("code = %d, want %d (stderr %q)", code, exitLocalIO, stderr.String())
	}
	store, err := sqlite.OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if out.status, err = store.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRecordCommandStorageFailureGapTarget holds the ADR 0008 addendum rule
// 5: one recorder_storage_failure gap per ready channel per failure (beta
// never joins), inside the run, and an unclean capture end. The T-096 pin
// it replaced showed the deferred final flush writing the gap twice.
func TestRecordCommandStorageFailureGapTarget(t *testing.T) {
	t.Parallel()
	got := runRecordStorageFailure(t)

	if len(got.status.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want one gap for ready alpha", got.status.Gaps)
	}
	gap := got.status.Gaps[0]
	if gap.Channel != "alpha" || gap.Cause != "recorder_storage_failure" || gap.Lost != nil {
		t.Errorf("gap = %+v, want an alpha recorder_storage_failure gap without a count", gap)
	}
	if gap.Start.Before(got.before) || !gap.End.After(gap.Start) || gap.End.After(got.after.Add(time.Nanosecond)) {
		t.Errorf("gap interval %s..%s outside the run %s..%s", gap.Start, gap.End, got.before, got.after)
	}
	captures := got.status.Captures
	if len(captures) != 1 || captures[0].Channel != "alpha" || captures[0].Clean || captures[0].Ended == nil {
		t.Fatalf("captures = %+v, want one ended unclean alpha capture", captures)
	}
}

type noopHistoryWriteStore struct {
	onBeginCapture func()
	onClose        func()
	closeErr       error
}

func (s *noopHistoryWriteStore) AppendBatch(context.Context, []automation.Record) ([]history.AppendResult, error) {
	return nil, nil
}
func (s *noopHistoryWriteStore) BeginCapture(context.Context, string, string, automation.Transport, time.Time) error {
	if s.onBeginCapture != nil {
		s.onBeginCapture()
	}
	return nil
}
func (s *noopHistoryWriteStore) Heartbeat(context.Context, string, time.Time) error { return nil }
func (s *noopHistoryWriteStore) EndCapture(context.Context, string, time.Time, bool) error {
	return nil
}
func (s *noopHistoryWriteStore) EndChannelCapture(context.Context, string, string, time.Time, bool) error {
	return nil
}
func (s *noopHistoryWriteStore) AddGap(context.Context, history.Gap) error { return nil }
func (s *noopHistoryWriteStore) Status(context.Context) (history.StoreStatus, error) {
	return history.StoreStatus{}, nil
}
func (s *noopHistoryWriteStore) Prune(context.Context, history.Retention, bool) (history.PruneReport, error) {
	return history.PruneReport{}, nil
}
func (s *noopHistoryWriteStore) Close() error {
	if s.onClose != nil {
		s.onClose()
	}
	return s.closeErr
}

func TestRunRecordDrainsServiceBeforeStoreClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reader := &closingTestReader{events: []twitch.Event{
			{Kind: twitch.EventError, Err: auth.ErrCredentialStore},
		}}
		closedBeforeStore := false
		r := newTestRunner(t)
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return &noopHistoryWriteStore{onClose: func() {
				closedBeforeStore = reader.closed.Load()
			}}, nil
		}
		var stdout, stderr bytes.Buffer

		code := r.runRecord(context.Background(), invocation{
			args:   []string{"--channel", "alpha"},
			stdout: &stdout,
			stderr: &stderr,
		})

		if code != exitLocalIO {
			t.Fatalf("code = %d, want %d; stderr=%q", code, exitLocalIO, stderr.String())
		}
		if !closedBeforeStore {
			t.Fatal("store.Close ran before chatservice closed its transport")
		}
	})
}

func TestRunRecordDrainsServiceOnStoreOpenError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reader := &closingTestReader{}
		r := newTestRunner(t)
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return nil, errors.New("disk full")
		}
		var stdout, stderr bytes.Buffer

		code := r.runRecord(context.Background(), invocation{
			args:   []string{"--channel", "alpha"},
			stdout: &stdout,
			stderr: &stderr,
		})

		if code != exitLocalIO {
			t.Fatalf("code = %d, want %d; stderr=%q", code, exitLocalIO, stderr.String())
		}
		if !reader.closed.Load() {
			t.Fatal("runRecord returned before chatservice closed its transport on store open error")
		}
	})
}

// The store open runs under the command's context: a stop while the writer
// open upgrades the schema reaches the open, so SIGTERM ends the upgrade
// instead of waiting out a container's grace period.
func TestRunRecordStoreOpenHonoursCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := newTestRunner(t)
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return &closingTestReader{}, nil },
			})
		}
		opened := false
		r.openHistoryWriter = func(openCtx context.Context, _ string) (HistoryWriteStore, error) {
			opened = true
			cancel() // the command is stopped while its store upgrades
			select {
			case <-openCtx.Done():
				return nil, openCtx.Err()
			case <-time.After(time.Hour):
				t.Error("cancelling the command did not cancel the store open's context")
				return nil, errors.New("store open outlived the command")
			}
		}
		var stdout, stderr bytes.Buffer

		r.runRecord(ctx, invocation{args: []string{"--channel", "alpha"}, stdout: &stdout, stderr: &stderr})

		if !opened {
			t.Fatalf("record never opened its store; stderr=%q", stderr.String())
		}
	})
}

func TestRunRecordReportsStoreCloseFailureOnCleanExit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		reader := &closingTestReader{events: []twitch.Event{
			{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}},
		}}
		r := newTestRunner(t)
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{
				Channels: twitchtest.MustChannels("alpha"),
				Factory:  func(context.Context) (chatservice.Reader, error) { return reader, nil },
			})
		}
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return &noopHistoryWriteStore{
				onBeginCapture: cancel,
				closeErr:       errors.New("unlock failed"),
			}, nil
		}
		var stdout, stderr bytes.Buffer

		code := r.runRecord(ctx, invocation{
			args:   []string{"--channel", "alpha", "--diagnostic-format", "jsonl"},
			stdout: &stdout,
			stderr: &stderr,
		})

		if code != exitLocalIO {
			t.Fatalf("code = %d, want %d; stderr=%q", code, exitLocalIO, stderr.String())
		}
		if !strings.Contains(stderr.String(), `"code":"storage_failed"`) || !strings.Contains(stderr.String(), "unlock failed") {
			t.Fatalf("stderr = %q, want storage_failed diagnostic with close error", stderr.String())
		}
	})
}

// A stop while the reader is still starting ends `twi record` as it ends
// `twi consume`: exit 0, no setup_failed or connection_failed diagnostic,
// and no store opened.
func TestRunRecordCancelledDuringReaderStartupExitsCleanly(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"open", "run"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := newTestRunner(t)
			r.openReader = func(readerCtx context.Context, _ ReaderRequest) (*chatservice.Service, error) {
				cancel()
				if stage == "open" {
					return nil, fmt.Errorf("resolve channels: %w", readerCtx.Err())
				}
				return chatservice.New(chatservice.Config{
					Channels: twitchtest.MustChannels("alpha"),
					Validate: func(ctx context.Context) error { return ctx.Err() },
					Factory:  func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil },
				})
			}
			r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
				t.Error("record opened its store after the reader was cancelled")
				return nil, errors.New("store opened")
			}
			var stdout, stderr bytes.Buffer

			code := r.runRecord(ctx, invocation{args: []string{"--channel", "alpha"}, stdout: &stdout, stderr: &stderr})

			if code != exitOK || stderr.Len() != 0 {
				t.Fatalf("code = %d, stderr = %q; want %d and no diagnostic", code, stderr.String(), exitOK)
			}
		})
	}
}
