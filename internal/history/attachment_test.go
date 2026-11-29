package history

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

func TestExplicitAttachmentFlushesOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(context.Background(), path, []string{"alpha"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Ready(context.Background(), "alpha", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("other", "rejected", time.Now().UTC())); err == nil {
		t.Fatal("unselected record accepted")
	}
	if err = a.Submit(message("alpha", "accepted", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("alpha", "late", time.Now().UTC())); err == nil {
		t.Fatal("closed recorder accepted record")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, _, err := s.ReadAfter(context.Background(), Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "accepted" {
		t.Fatal(rows, err)
	}
	status, err := s.Status(context.Background())
	if err != nil || len(status.Captures) != 1 || !status.Captures[0].Clean {
		t.Fatal(status, err)
	}
}

func TestAttachmentReadinessAndDisconnectCoverage(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err = a.Submit(message("alpha", "observed-before-ready", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(ctx)
	if err != nil || len(status.Captures) != 0 {
		t.Fatal("opening invented coverage", status, err)
	}
	at := time.Now().UTC()
	if err = a.Ready(ctx, "alpha", at); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("alpha", "ready", at)); err != nil {
		t.Fatal(err)
	}
	if err = a.Lost(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("alpha", "observed-late", at)); err != nil {
		t.Fatal(err)
	}
	if err = a.Ready(ctx, "alpha", at.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err = s.CheckCoverage(ctx, []string{"alpha"}, at, at.Add(3*time.Second)); err == nil {
		t.Fatal("reconnect gap hidden")
	}
}

func TestAttachmentFlushesQuietPartialBatch(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err = a.Ready(ctx, "alpha", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("alpha", "quiet-partial", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	deadline := time.After(time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("partial batch never became durable before close")
		case <-poll.C:
			rows, _, err := s.ReadAfter(ctx, Query{}, 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 1 {
				return
			}
		}
	}
}

func TestAttachmentOverflowRemainsUncleanAfterErrorRead(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Ready(ctx, "alpha", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	// Hold the sole SQLite connection so ingestion cannot drain batches indefinitely.
	tx, err := a.store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	overflow := false
	for i := 0; i < 301; i++ {
		r := message("alpha", fmt.Sprint(i), time.Now().UTC())
		if err = a.Submit(r); err == ErrAttachmentOverflow {
			overflow = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !overflow {
		t.Fatal("bounded queue did not reject overload")
	}
	if err = <-a.Errors(); err != ErrAttachmentOverflow {
		t.Fatal(err)
	}
	tx.Rollback()
	if err = a.Close(); err != ErrAttachmentOverflow {
		t.Fatal("consumed error lost from final result", err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(ctx)
	if err != nil || len(status.Captures) != 1 || status.Captures[0].Clean || len(status.Gaps) != 1 {
		t.Fatal("overflow incorrectly recorded clean coverage", status, err)
	}
}

func TestAttachmentLossCountAndBounds(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha", "beta"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	at := time.Now().UTC()
	if err = a.Ready(ctx, "alpha", at); err != nil {
		t.Fatal(err)
	}
	if err = a.Loss(ctx, at, at, 3); err != nil {
		t.Fatal(err)
	}
	if err = a.Loss(ctx, at, at, 1<<63); err == nil {
		t.Fatal("loss count overflow accepted")
	}
	if err = a.Loss(ctx, at.Add(time.Second), at, 1); err == nil {
		t.Fatal("reverse interval accepted")
	}
	if err = a.Ready(ctx, "beta", at); err != nil {
		t.Fatal(err)
	}
	if err = a.Loss(ctx, at, at.Add(time.Second), 4); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(ctx)
	if err != nil || len(status.Gaps) != 3 {
		t.Fatal(status, err)
	}
	known := 0
	unknown := 0
	for _, g := range status.Gaps {
		if g.Cause != "upstream_overflow" {
			t.Fatalf("persisted gap cause = %q, want the upstream_overflow wire value", g.Cause)
		}
		if g.Lost == nil {
			unknown++
		} else {
			known++
			if *g.Lost != 3 {
				t.Fatal(g)
			}
		}
	}
	if known != 1 || unknown != 2 {
		t.Fatal("aggregate loss misattributed", status.Gaps)
	}
}

func TestAttachmentIntegrationFailureEndsCoverage(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if err = a.Ready(ctx, "alpha", at); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("transport recording callback failed")
	a.Fail(failure)
	if err = <-a.Errors(); err != failure {
		t.Fatal(err)
	}
	if err = a.Close(); err != failure {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(ctx)
	if err != nil || len(status.Gaps) != 1 || len(status.Captures) != 1 || status.Captures[0].Ended == nil {
		t.Fatal(status, err)
	}
	if err = s.CheckCoverage(ctx, []string{"alpha"}, at, *status.Captures[0].Ended); !errors.Is(err, ErrIncomplete) {
		t.Fatal("failed callback claimed complete capture", err)
	}
}

func TestAttachmentChannelLostLeavesOthersHealthy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, []string{"alpha", "beta"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	at := time.Now().UTC()
	for _, c := range []string{"alpha", "beta"} {
		if err = a.Ready(ctx, c, at); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.ChannelLost(ctx, "alpha", at.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Healthy(ctx, []string{"alpha"}, at); !errors.Is(err, ErrIncomplete) {
		t.Fatal("parted channel healthy", err)
	}
	if err = s.Healthy(ctx, []string{"beta"}, at); err != nil {
		t.Fatal("other channel lost", err)
	}
	if err = a.Ready(ctx, "alpha", at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	status, err := s.Status(ctx)
	if err != nil || len(status.Captures) != 3 {
		t.Fatal(status, err)
	}
}

// TestAttachmentChannelCapKeepsItsText pins the 100-channel cap and its
// wording (NET-017).
func TestAttachmentChannelCapKeepsItsText(t *testing.T) {
	channels := make([]string, 101)
	for i := range channels {
		channels[i] = fmt.Sprintf("channel%d", i)
	}
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	if _, err := OpenAttachment(context.Background(), path, channels, "irc"); err == nil || err.Error() != "recorder attachment requires explicit channels" {
		t.Fatalf("attachment over the cap: %v", err)
	}
	if _, err := OpenAttachment(context.Background(), path, channels[:100], "smoke"); err == nil || err.Error() != "recorder attachment requires explicit channels" {
		t.Fatalf("attachment with an unknown transport: %v", err)
	}
}

// attachmentCoverage is the history an attachment left behind, as sorted
// one-line summaries. A capture reads "<channel> <start>-<end>", where a
// boundary is overflow or disconnect when it falls on that instant, else join
// (start) or exit (end). A gap reads "<channel> <cause> lost=<n|->".
type attachmentCoverage struct {
	captures []string
	gaps     []string
}

type attachmentOverflowCase struct {
	name     string
	selected []string
	ready    []string
	// today pins what the TUI recorder writes now; target is the ADR 0008
	// addendum rule that T-097's shared recorder must meet.
	today, target attachmentCoverage
}

// attachmentOverflowCases mirror recordOverflowCases in internal/cli, so the
// two recorders can be compared row for row.
var attachmentOverflowCases = []attachmentOverflowCase{
	{
		name:     "two ready, one selected channel never ready",
		selected: []string{"alpha", "beta", "gamma"},
		ready:    []string{"alpha", "beta"},
		today: attachmentCoverage{
			captures: []string{"alpha join-disconnect", "beta join-disconnect"},
			gaps:     []string{"alpha upstream_overflow lost=-", "beta upstream_overflow lost=-"},
		},
		target: attachmentCoverage{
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
		today: attachmentCoverage{
			captures: []string{"alpha join-disconnect"},
			gaps:     []string{"alpha upstream_overflow lost=5"},
		},
		target: attachmentCoverage{
			captures: []string{"alpha join-disconnect"},
			gaps:     []string{"alpha disconnected lost=-", "alpha upstream_overflow lost=5"},
		},
	},
}

// TestAttachmentOverflowCoverage pins the coverage and gap rows the TUI
// recorder writes for ready, overflow(lost=5), message, disconnect, as
// ServiceChatSource drives it: Ready, Loss, Submit, Lost.
func TestAttachmentOverflowCoverage(t *testing.T) {
	for _, tt := range attachmentOverflowCases {
		t.Run(tt.name, func(t *testing.T) {
			got := runAttachmentOverflowScript(t, tt.selected, tt.ready)

			assertAttachmentCoverage(t, got, tt.today)
		})
	}
}

// TestAttachmentOverflowCoverageTarget holds the ADR 0008 addendum rule for
// the whole script: a disconnect also writes a gap row with its reason for
// each ready channel. Attachment.Lost takes no reason, so T-097 ports this
// test to capture.Recorder and enables it.
func TestAttachmentOverflowCoverageTarget(t *testing.T) {
	t.Skip("T-097: port to capture.Recorder, whose disconnect carries the gap reason (ADR 0008 addendum)")
	for _, tt := range attachmentOverflowCases {
		t.Run(tt.name, func(t *testing.T) {
			got := runAttachmentOverflowScript(t, tt.selected, tt.ready)

			assertAttachmentCoverage(t, got, tt.target)
		})
	}
}

// runAttachmentOverflowScript records the overflow script through an
// attachment and summarizes the store it leaves behind.
func runAttachmentOverflowScript(t *testing.T, selected, ready []string) attachmentCoverage {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	a, err := OpenAttachment(ctx, path, selected, "irc")
	if err != nil {
		t.Fatal(err)
	}
	joinAt := time.Now().UTC()
	overflowSince := joinAt.Add(time.Millisecond)
	overflowAt := joinAt.Add(2 * time.Millisecond)
	disconnectAt := joinAt.Add(3 * time.Millisecond)
	for _, channel := range ready {
		if err = a.Ready(ctx, channel, joinAt); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.Loss(ctx, overflowSince, overflowAt, 5); err != nil {
		t.Fatal(err)
	}
	if err = a.Submit(message("alpha", "after-overflow", overflowAt)); err != nil {
		t.Fatal(err)
	}
	if err = a.Lost(ctx, disconnectAt); err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, _, err := s.ReadAfter(ctx, Query{}, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "after-overflow" {
		t.Fatalf("stored records = %v, %v; want the one message after the overflow", rows, err)
	}
	status, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return summarizeAttachmentCoverage(status, overflowAt, disconnectAt)
}

func summarizeAttachmentCoverage(status StoreStatus, overflowAt, disconnectAt time.Time) attachmentCoverage {
	label := func(at time.Time, otherwise string) string {
		switch {
		case at.Equal(overflowAt):
			return "overflow"
		case at.Equal(disconnectAt):
			return "disconnect"
		}
		return otherwise
	}
	out := attachmentCoverage{}
	for _, capture := range status.Captures {
		end := "open"
		if capture.Ended != nil {
			end = label(*capture.Ended, "exit")
		}
		out.captures = append(out.captures, capture.Channel+" "+label(capture.Started, "join")+"-"+end)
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

func assertAttachmentCoverage(t *testing.T, got, want attachmentCoverage) {
	t.Helper()
	if !slices.Equal(got.captures, want.captures) {
		t.Errorf("captures = %q, want %q", got.captures, want.captures)
	}
	if !slices.Equal(got.gaps, want.gaps) {
		t.Errorf("gaps = %q, want %q", got.gaps, want.gaps)
	}
}

// attachmentStorageFailure is what an attachment leaves behind after a
// batch it cannot store.
type attachmentStorageFailure struct {
	opened        time.Time // just before the attachment opened
	oldestPending time.Time // ReceivedAt of the record that failed
	gaps          []Gap
	captures      []Capture
}

// runAttachmentStorageFailure readies alpha of alpha and beta, then submits
// one record received an hour ago that history refuses (a local record), so
// every AppendBatch holding it fails and the attachment stops.
func runAttachmentStorageFailure(t *testing.T) attachmentStorageFailure {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	out := attachmentStorageFailure{opened: time.Now().UTC()}
	out.oldestPending = out.opened.Add(-time.Hour)
	a, err := OpenAttachment(ctx, path, []string{"alpha", "beta"}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Ready(ctx, "alpha", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	refused := message("alpha", "refused", out.oldestPending)
	refused.Source = automation.SourceLocal
	if err = a.Submit(refused); err != nil {
		t.Fatal(err)
	}
	if err = <-a.Errors(); err == nil {
		t.Fatal("storage failure not reported")
	}
	if err = a.Close(); err == nil {
		t.Fatal("storage failure lost from final result")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	status, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out.gaps, out.captures = status.Gaps, status.Captures
	return out
}

// TestAttachmentStorageFailureGap pins the gap the TUI recorder writes when a
// batch cannot be stored: cause recorder_storage_failure for every selected
// channel (beta never became ready), starting at the last durable write even
// though the failed record was received earlier, ending 1ns after the
// capture ended.
func TestAttachmentStorageFailureGap(t *testing.T) {
	got := runAttachmentStorageFailure(t)

	if len(got.captures) != 1 || got.captures[0].Channel != "alpha" || got.captures[0].Clean || got.captures[0].Ended == nil {
		t.Fatalf("captures = %+v, want one ended unclean alpha capture", got.captures)
	}
	ended := *got.captures[0].Ended
	channels := make([]string, 0, len(got.gaps))
	for _, gap := range got.gaps {
		channels = append(channels, gap.Channel)
		if gap.Cause != "recorder_storage_failure" || gap.Lost != nil {
			t.Errorf("gap = %+v, want a recorder_storage_failure gap without a count", gap)
		}
		if gap.Start.Before(got.opened) {
			t.Errorf("gap start %s before the attachment opened at %s, want the last durable write", gap.Start, got.opened)
		}
		if !gap.End.Equal(ended.Add(time.Nanosecond)) {
			t.Errorf("gap end %s, want 1ns after the capture ended at %s", gap.End, ended)
		}
	}
	slices.Sort(channels)
	if !slices.Equal(channels, []string{"alpha", "beta"}) {
		t.Fatalf("gap channels = %v, want every selected channel", channels)
	}
}

// TestAttachmentStorageFailureGapTarget holds the ADR 0008 addendum rule: one
// gap per ready channel, starting at the earlier of the last durable write
// and the oldest pending record, as `twi record` does. T-097 enables it.
func TestAttachmentStorageFailureGapTarget(t *testing.T) {
	t.Skip("T-097: enable when capture.Recorder owns the storage-failure gap (ADR 0008 addendum)")
	got := runAttachmentStorageFailure(t)

	if len(got.gaps) != 1 {
		t.Fatalf("gaps = %+v, want one gap for ready alpha", got.gaps)
	}
	gap := got.gaps[0]
	if gap.Channel != "alpha" || gap.Cause != "recorder_storage_failure" || !gap.Start.Equal(got.oldestPending) {
		t.Fatalf("gap = %+v, want alpha recorder_storage_failure from %s", gap, got.oldestPending)
	}
}
