package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// TestReadOnlyStoreRefusesEveryMutator pins DATA-017: a store from
// OpenContext has no writer lock, so every write fails with ErrReadOnly, not a
// raw SQLite error.
func TestReadOnlyStoreRefusesEveryMutator(t *testing.T) {
	writer := fixture(t)
	path := writer.path
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close() })
	ctx := context.Background()
	at := time.Now().UTC()
	mutators := []struct {
		name string
		call func() error
	}{
		{"Append", func() error { _, _, err := reader.Append(ctx, message("alpha", "m1", at)); return err }},
		{"AppendBatch", func() error {
			_, err := reader.AppendBatch(ctx, []automation.Record{message("alpha", "m2", at)})
			return err
		}},
		{"Prune", func() error {
			_, err := reader.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, false)
			return err
		}},
		{"BeginCapture", func() error { return reader.BeginCapture(ctx, "alpha", "session", "irc", at) }},
		{"Heartbeat", func() error { return reader.Heartbeat(ctx, "session", at) }},
		{"EndCapture", func() error { return reader.EndCapture(ctx, "session", at, true) }},
		{"EndChannelCapture", func() error { return reader.EndChannelCapture(ctx, "alpha", "session", at, true) }},
		{"AddGap", func() error {
			return reader.AddGap(ctx, history.Gap{Channel: "alpha", Start: at, End: at, Cause: "overflow"})
		}},
	}
	for _, m := range mutators {
		if err := m.call(); !errors.Is(err, history.ErrReadOnly) {
			t.Errorf("%s on a read-only store: %v, want ErrReadOnly", m.name, err)
		}
	}
	if _, err := reader.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, true); err != nil {
		t.Fatalf("dry-run Prune on a read-only store: %v", err)
	}
}
