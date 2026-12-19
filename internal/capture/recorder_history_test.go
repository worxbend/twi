package capture

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/twitch"
)

// historyRecorder records into a fresh SQLite store. Closing it closes the
// recorder, then the store, and returns the recorder's failure.
type historyRecorder struct {
	*Recorder
	path  string
	store *sqlite.Store
}

func openHistory(t *testing.T, channels ...string) *historyRecorder {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	store, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(context.Background(), store, mustChannels(t, channels...), automation.TransportIRC, Options{SessionPrefix: "tui-"})
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	return &historyRecorder{Recorder: r, path: path, store: store}
}

func (h *historyRecorder) close(t *testing.T) error {
	t.Helper()
	err := h.Recorder.Close()
	if closeErr := h.store.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return err
}

func (h *historyRecorder) reader(t *testing.T) *sqlite.Store {
	t.Helper()
	s, err := sqlite.OpenContext(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestRecorderFlushesOnClose(t *testing.T) {
	h := openHistory(t, "alpha")
	h.Offer(readyEvent("alpha", time.Now().UTC()))
	h.Offer(messageEvent("other", "rejected", time.Now().UTC()))
	h.Offer(messageEvent("alpha", "accepted", time.Now().UTC()))
	if err := h.close(t); err != nil {
		t.Fatal(err)
	}
	s := h.reader(t)
	rows, _, err := s.ReadAfter(context.Background(), history.Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "accepted" {
		t.Fatal(rows, err)
	}
	status, err := s.Status(context.Background())
	if err != nil || len(status.Captures) != 1 || !status.Captures[0].Clean {
		t.Fatal(status, err)
	}
}

func TestRecorderFlushesQuietPartialBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := openHistory(t, "alpha")
		defer h.close(t)
		h.Offer(readyEvent("alpha", time.Now().UTC()))
		h.Offer(messageEvent("alpha", "quiet-partial", time.Now().UTC()))
		synctest.Sleep(FlushInterval)
		rows, _, err := h.reader(t).ReadAfter(context.Background(), history.Query{}, 0, 10)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows = %v, %v; want the partial batch durable one FlushInterval later, before close", rows, err)
		}
	})
}

func TestRecorderReadinessAndDisconnectCoverage(t *testing.T) {
	h := openHistory(t, "alpha")
	at := time.Now().UTC()
	h.Offer(messageEvent("alpha", "observed-before-ready", at))
	h.Offer(readyEvent("alpha", at))
	h.Offer(messageEvent("alpha", "ready", at))
	h.Offer(disconnectEvent(at.Add(time.Second)))
	h.Offer(readyEvent("alpha", at.Add(2*time.Second)))
	if err := h.close(t); err != nil {
		t.Fatal(err)
	}
	s := h.reader(t)
	if err := s.CheckCoverage(context.Background(), []string{"alpha"}, at, at.Add(3*time.Second)); err == nil {
		t.Fatal("reconnect gap hidden")
	}
}

func TestRecorderPartChannelLeavesOthersHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		h := openHistory(t, "alpha", "beta")
		defer h.close(t)
		at := time.Now().UTC()
		h.Offer(readyEvent("alpha", at))
		h.Offer(readyEvent("beta", at))
		s := h.reader(t)
		// Healthy fails for a channel the run goroutine has not begun yet, so
		// both captures must be healthy first: only then does a failing alpha
		// prove the part landed.
		synctest.Wait()
		if err := s.Healthy(ctx, []string{"alpha", "beta"}, at); err != nil {
			t.Fatal("ready channels not healthy:", err)
		}
		h.PartChannel("alpha", at.Add(time.Millisecond))
		synctest.Wait()
		if err := s.Healthy(ctx, []string{"alpha"}, at); !errors.Is(err, history.ErrIncomplete) {
			t.Fatalf("parted channel health = %v, want %v", err, history.ErrIncomplete)
		}
		if err := s.Healthy(ctx, []string{"beta"}, at); err != nil {
			t.Fatal("other channel lost", err)
		}
	})
}

// recordedCoverage is the history a recorder left behind, as sorted
// one-line summaries. A capture reads "<channel> <start>-<end>", where a
// boundary is overflow or disconnect when it falls on that instant, else join
// (start) or exit (end). A gap reads "<channel> <cause> lost=<n|->".
type recordedCoverage struct {
	captures []string
	gaps     []string
}

// TestRecorderOverflowCoverage holds the ADR 0008 addendum rules for the
// script ready, overflow(lost=5), message, disconnect, as the chat UI drives
// it (ported from history's TestAttachmentOverflowCoverageTarget).
func TestRecorderOverflowCoverage(t *testing.T) {
	tests := []struct {
		name            string
		selected, ready []string
		want            recordedCoverage
	}{
		{
			name:     "two ready, one selected channel never ready",
			selected: []string{"alpha", "beta", "gamma"},
			ready:    []string{"alpha", "beta"},
			want: recordedCoverage{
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
			want: recordedCoverage{
				captures: []string{"alpha join-disconnect"},
				gaps:     []string{"alpha disconnected lost=-", "alpha upstream_overflow lost=5"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runOverflowScript(t, tt.selected, tt.ready)

			if !slices.Equal(got.captures, tt.want.captures) {
				t.Errorf("captures = %q, want %q", got.captures, tt.want.captures)
			}
			if !slices.Equal(got.gaps, tt.want.gaps) {
				t.Errorf("gaps = %q, want %q", got.gaps, tt.want.gaps)
			}
		})
	}
}

func runOverflowScript(t *testing.T, selected, ready []string) recordedCoverage {
	t.Helper()
	h := openHistory(t, selected...)
	joinAt := time.Now().UTC()
	overflowAt := joinAt.Add(2 * time.Millisecond)
	disconnectAt := joinAt.Add(3 * time.Millisecond)
	for _, channel := range ready {
		h.Offer(readyEvent(channel, joinAt))
	}
	h.Offer(overflowEvent(joinAt.Add(time.Millisecond), overflowAt, 5))
	h.Offer(messageEvent("alpha", "after-overflow", overflowAt))
	h.Offer(disconnectEvent(disconnectAt))
	if err := h.close(t); err != nil {
		t.Fatal(err)
	}
	s := h.reader(t)
	rows, _, err := s.ReadAfter(context.Background(), history.Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "after-overflow" {
		t.Fatalf("stored records = %v, %v; want the one message after the overflow", rows, err)
	}
	status, err := s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return summarize(status, overflowAt, disconnectAt)
}

func summarize(status history.StoreStatus, overflowAt, disconnectAt time.Time) recordedCoverage {
	label := func(at time.Time, otherwise string) string {
		switch {
		case at.Equal(overflowAt):
			return "overflow"
		case at.Equal(disconnectAt):
			return "disconnect"
		}
		return otherwise
	}
	out := recordedCoverage{}
	for _, c := range status.Captures {
		end := "open"
		if c.Ended != nil {
			end = label(*c.Ended, "exit")
		}
		out.captures = append(out.captures, c.Channel+" "+label(c.Started, "join")+"-"+end)
	}
	for _, gap := range status.Gaps {
		lost := "-"
		if gap.Lost != nil {
			lost = fmt.Sprint(*gap.Lost)
		}
		out.gaps = append(out.gaps, fmt.Sprintf("%s %s lost=%s", gap.Channel, gap.Cause, lost))
	}
	slices.Sort(out.captures)
	slices.Sort(out.gaps)
	return out
}

// TestRecorderStorageFailureGap holds ADR 0008 addendum rule 5 (ported from
// history's TestAttachmentStorageFailureGapTarget): one gap per ready channel
// (beta never joins), from the earlier of the last durable write and the
// oldest pending record to 1ns after capture ended, which is unclean.
func TestRecorderStorageFailureGap(t *testing.T) {
	h := openHistory(t, "alpha", "beta")
	oldestPending := time.Now().UTC().Add(-time.Hour)
	h.Offer(readyEvent("alpha", time.Now().UTC()))
	h.Offer(hugeMessageEvent("alpha", oldestPending))
	if err := <-h.Errors(); err == nil {
		t.Fatal("storage failure not reported")
	}
	if err := h.close(t); err == nil {
		t.Fatal("storage failure lost from Close")
	}
	status, err := h.reader(t).Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Captures) != 1 || status.Captures[0].Clean || status.Captures[0].Ended == nil {
		t.Fatalf("captures = %+v, want one ended unclean alpha capture", status.Captures)
	}
	if len(status.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want one gap for ready alpha", status.Gaps)
	}
	gap := status.Gaps[0]
	if gap.Channel != "alpha" || gap.Cause != "recorder_storage_failure" || gap.Lost != nil || !gap.Start.Equal(oldestPending) {
		t.Fatalf("gap = %+v, want alpha recorder_storage_failure from %s", gap, oldestPending)
	}
	if ended := *status.Captures[0].Ended; !gap.End.Equal(ended.Add(time.Nanosecond)) {
		t.Fatalf("gap end %s, want 1ns after the capture ended at %s", gap.End, ended)
	}
}

// hugeMessageEvent is a chat message whose stored record exceeds the 1 MiB
// payload cap, so every AppendBatch that holds it fails.
func hugeMessageEvent(channel string, at time.Time) chatservice.Event {
	return chatservice.Event{Kind: chatservice.EventReceived, At: at, Twitch: twitch.Event{
		Kind:    twitch.EventMessage,
		Message: twitch.ChatMessage{ID: "too-large", Channel: channel, AuthorLogin: "viewer", Text: strings.Repeat("x", 1<<20)},
	}}
}

func TestRecorderRuntimeJoinedChannelCoverageAndSessions(t *testing.T) {
	h := openHistory(t, "alpha")
	t0 := time.Now().UTC().Truncate(time.Millisecond)
	t1 := t0.Add(time.Second)

	h.Offer(readyEvent("alpha", t0))
	h.Offer(messageEvent("alpha", "a1", t0.Add(10*time.Millisecond)))
	// An unjoined channel's ready event opens no coverage.
	h.Offer(roomStateEvent("unjoined", t0.Add(20*time.Millisecond)))
	// Join beta at runtime; coverage starts at its ready event under the same session.
	h.JoinChannel("#Beta")
	h.Offer(roomStateEvent("beta", t1))
	h.Offer(messageEvent("beta", "b1", t1.Add(10*time.Millisecond)))

	if err := h.close(t); err != nil {
		t.Fatal(err)
	}
	s := h.reader(t)
	rows, _, err := s.ReadAfter(context.Background(), history.Query{}, 0, 10)
	if err != nil || len(rows) != 2 || rows[0].Record.ID != "a1" || rows[1].Record.ID != "b1" {
		t.Fatalf("stored rows = %+v, %v; want a1 and b1", rows, err)
	}
	sessions, err := (sqlite.SessionReader{Store: s}).Sessions(context.Background(), history.SessionQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Origin() != "tui" || !sessions[0].Clean {
		t.Fatalf("sessions = %+v, want one clean tui session", sessions)
	}
	got := map[string]time.Time{}
	for _, ch := range sessions[0].Channels {
		if len(ch.Intervals) != 1 {
			t.Fatalf("channel %s intervals = %+v, want 1", ch.Channel, ch.Intervals)
		}
		got[ch.Channel] = ch.Intervals[0].Started
	}
	if len(got) != 2 || !got["alpha"].Equal(t0) || !got["beta"].Equal(t1) {
		t.Fatalf("channel coverage starts = %+v, want alpha=%s beta=%s", got, t0, t1)
	}
}

func TestRecorderRuntimeJoinRespectsEmptyStartAndTransportLimit(t *testing.T) {
	t.Run("empty startup selection records runtime join", func(t *testing.T) {
		store := &fakeStore{}
		r, err := Open(t.Context(), store, nil, automation.TransportIRC, Options{AllowEmptySelection: true})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		r.JoinChannel("bad channel!")
		r.JoinChannel("beta")
		r.Offer(roomStateEvent("beta", at))
		r.Offer(messageEvent("beta", "b1", at))
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if want := []string{"begin:beta", "append:1", "end:clean=true"}; !slices.Equal(store.recorded(), want) {
			t.Fatalf("store calls = %q, want %q", store.recorded(), want)
		}
	})

	t.Run("runtime join stays within transport channel limit", func(t *testing.T) {
		names := make([]string, twitch.MaxEventSubReadChannels)
		for i := range names {
			names[i] = fmt.Sprintf("ch%d", i)
		}
		store := &fakeStore{}
		r, err := Open(t.Context(), store, mustChannels(t, names...), automation.TransportEventSub, Options{})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC()
		r.JoinChannel("overflow")
		r.Offer(roomStateEvent("overflow", at))
		// Parting one channel frees a slot within the limit.
		r.PartChannel("ch0", at)
		r.JoinChannel("replacement")
		r.Offer(roomStateEvent("replacement", at))
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if want := []string{"begin:replacement", "end:clean=true"}; !slices.Equal(store.recorded(), want) {
			t.Fatalf("store calls = %q, want %q", store.recorded(), want)
		}
	})
}

func TestRecorderPeriodicMaintenanceBoundsGrowth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "private", "chat.db")
		store, err := sqlite.OpenWriterContext(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		policy := history.Retention{Age: time.Hour, MaxBytes: history.DefaultMaxBytes}
		r, err := Open(t.Context(), store, mustChannels(t, "alpha"), automation.TransportIRC, Options{
			SessionPrefix: history.TUISessionPrefix,
			Maintenance:   &Maintenance{Store: store, Retention: policy, Interval: time.Second},
		})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		r.Offer(readyEvent("alpha", now))
		r.Offer(messageEvent("alpha", "expired", now.Add(-2*time.Hour)))
		r.Offer(messageEvent("alpha", "fresh", now))
		synctest.Sleep(FlushInterval + time.Second)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}

		reader, err := sqlite.OpenContext(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		rows, _, err := reader.ReadAfter(context.Background(), history.Query{}, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Record.ID != "fresh" {
			t.Fatalf("rows after periodic maintenance = %+v, want only fresh message", rows)
		}
	})
}
