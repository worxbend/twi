package historytest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

func TestMemoryMeetsReaderContract(t *testing.T) {
	RunReaderContract(t, func(*testing.T) (history.Reader, history.Writer) {
		m := NewMemory()
		return m, m
	})
}

func TestMemoryRecordsCaptureIntervalsAndGaps(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if err := m.BeginCapture(ctx, "alpha", "s1", automation.TransportIRC, at); err != nil {
		t.Fatal(err)
	}
	if err := m.BeginCapture(ctx, "beta", "s1", automation.TransportIRC, at); err != nil {
		t.Fatal(err)
	}
	if err := m.EndChannelCapture(ctx, "beta", "s1", at.Add(time.Second), false); err != nil {
		t.Fatal(err)
	}
	if err := m.Heartbeat(ctx, "s1", at.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := m.EndCapture(ctx, "s1", at.Add(3*time.Second), true); err != nil {
		t.Fatal(err)
	}
	if err := m.AddGap(ctx, history.Gap{Channel: "beta", Start: at, End: at.Add(time.Second), Cause: "test"}); err != nil {
		t.Fatal(err)
	}
	captures := m.Captures()
	alpha, beta := captures[0], captures[1]
	if alpha.Ended == nil || !alpha.Ended.Equal(at.Add(3*time.Second)) || !alpha.Clean {
		t.Fatalf("alpha = %+v, want a clean end at +3s", alpha)
	}
	if beta.Ended == nil || !beta.Ended.Equal(at.Add(time.Second)) || beta.Clean || !beta.Heartbeat.Equal(at.Add(time.Second)) {
		t.Fatalf("beta = %+v, want an unclean end at +1s untouched by later heartbeats", beta)
	}
	if gaps := m.Gaps(); len(gaps) != 1 || gaps[0].Channel != "beta" {
		t.Fatalf("gaps = %+v", gaps)
	}
}

func TestMemoryPruneExpiresOldestByReceiveTime(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	seqs := seed(t, m, "alpha", "alpha")
	retention := history.Retention{Age: time.Hour, MaxBytes: 1, Now: time.Now().UTC().Add(2 * time.Hour)}
	report, err := m.Prune(ctx, retention, true)
	if err != nil || report.Records != 2 || report.Through != seqs[1] {
		t.Fatalf("dry run = %+v, %v; want 2 records through %d", report, err, seqs[1])
	}
	if err = m.ValidatePosition(ctx, seqs[0]); err != nil {
		t.Fatalf("dry run pruned: %v", err)
	}
	if _, err = m.Prune(ctx, retention, false); err != nil {
		t.Fatal(err)
	}
	if err = m.ValidatePosition(ctx, seqs[0]); !errors.Is(err, history.ErrCursorExpired) {
		t.Fatalf("pruned position error = %v, want ErrCursorExpired", err)
	}
	if _, err = m.Prune(ctx, history.Retention{}, false); err == nil {
		t.Fatal("Prune accepted a zero retention")
	}
}

func (m *Memory) AddGap(_ context.Context, g history.Gap) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gaps = append(m.gaps, g)
	return nil
}
