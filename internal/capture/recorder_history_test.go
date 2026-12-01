package capture

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	store, err := sqlite.OpenWriter(path)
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
	s, err := sqlite.Open(h.path)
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
	h := openHistory(t, "alpha")
	defer h.close(t)
	h.Offer(readyEvent("alpha", time.Now().UTC()))
	h.Offer(messageEvent("alpha", "quiet-partial", time.Now().UTC()))
	s := h.reader(t)
	eventually(t, func() bool {
		rows, _, err := s.ReadAfter(context.Background(), history.Query{}, 0, 10)
		return err == nil && len(rows) == 1
	}, "partial batch never became durable before close")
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
	ctx := context.Background()
	h := openHistory(t, "alpha", "beta")
	defer h.close(t)
	at := time.Now().UTC()
	h.Offer(readyEvent("alpha", at))
	h.Offer(readyEvent("beta", at))
	s := h.reader(t)
	// Healthy fails for a channel the run goroutine has not begun yet, so
	// wait for both captures first: only then does a failing alpha prove
	// the part landed.
	eventually(t, func() bool {
		return s.Healthy(ctx, []string{"alpha", "beta"}, at) == nil
	}, "ready channels never became healthy")
	h.PartChannel("alpha", at.Add(time.Millisecond))
	eventually(t, func() bool {
		return errors.Is(s.Healthy(ctx, []string{"alpha"}, at), history.ErrIncomplete)
	}, "parted channel stayed healthy")
	if err := s.Healthy(ctx, []string{"beta"}, at); err != nil {
		t.Fatal("other channel lost", err)
	}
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

// eventuallyTimeout only bounds a wait that is going to fail: a passing wait
// returns as soon as done holds, so the deadline is sized for a loaded CI
// host or -race, not for a fast run.
const eventuallyTimeout = 10 * time.Second

// eventually polls done until it holds. done must be false until the
// behaviour under test happened (see TestRecorderPartChannelLeavesOthersHealthy).
func eventually(t *testing.T, done func() bool, failure string) {
	t.Helper()
	deadline := time.Now().Add(eventuallyTimeout)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal(failure)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
