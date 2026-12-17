package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

func TestClosedAndZeroStoreReturnErrorsWithoutPanicking(t *testing.T) {
	closed := fixture(t)
	cursor := closed.Cursor(1)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
	if err := (*Store)(nil).Close(); err != nil {
		t.Fatalf("nil Close() = %v, want nil", err)
	}

	stores := []struct {
		name string
		s    *Store
	}{
		{"nil", nil},
		{"zero", &Store{}},
		{"closed", closed},
	}
	for _, st := range stores {
		t.Run(st.name, func(t *testing.T) {
			assertAllStoreCallsError(t, st.s, cursor)
		})
	}
}

func assertAllStoreCallsError(t *testing.T, s *Store, cursor string) {
	t.Helper()
	ctx := context.Background()
	at := time.Now().UTC()
	q := history.Query{Channels: []string{"alpha"}, Last: 1, Since: at}
	ret := history.Retention{Age: time.Hour, MaxBytes: 1 << 20, Now: at}
	calls := []struct {
		name string
		fn   func() error
	}{
		{"HighWater", func() error { _, err := s.HighWater(ctx); return err }},
		{"ValidatePosition", func() error { return s.ValidatePosition(ctx, 0) }},
		{"ParseCursor", func() error { _, err := s.ParseCursor(ctx, cursor); return err }},
		{"ReadAfter", func() error { _, _, err := s.ReadAfter(ctx, q, 0, 10); return err }},
		{"ReadThrough", func() error { _, _, err := s.ReadThrough(ctx, q, 0, 10, 10); return err }},
		{"Refresh", func() error { _, _, err := s.Refresh(ctx, history.StoredRecord{Seq: 1}, false); return err }},
		{"TailBoundary", func() error { _, err := s.TailBoundary(ctx, q); return err }},
		{"Status", func() error { _, err := s.Status(ctx); return err }},
		{"Search", func() error { _, err := s.Search(ctx, "hello", nil, 10); return err }},
		{"Healthy", func() error { return s.Healthy(ctx, []string{"alpha"}, at) }},
		{"CheckCoverage", func() error { return s.CheckCoverage(ctx, []string{"alpha"}, at, at) }},
		{"CoverageStarts", func() error { _, err := s.CoverageStarts(ctx, []string{"alpha"}, 0); return err }},
		{"CheckRetention", func() error { return s.CheckRetention(ctx, q) }},
		{"Prune dry", func() error { _, err := s.Prune(ctx, ret, true); return err }},
		{"Prune write", func() error { _, err := s.Prune(ctx, ret, false); return err }},
		{"Append", func() error { _, _, err := s.Append(ctx, message("alpha", "m1", at)); return err }},
		{"AppendBatch", func() error {
			_, err := s.AppendBatch(ctx, []automation.Record{message("alpha", "m2", at)})
			return err
		}},
		{"BeginCapture", func() error { return s.BeginCapture(ctx, "alpha", "s1", "irc", at) }},
		{"Heartbeat", func() error { return s.Heartbeat(ctx, "s1", at) }},
		{"EndCapture", func() error { return s.EndCapture(ctx, "s1", at, true) }},
		{"EndChannelCapture", func() error { return s.EndChannelCapture(ctx, "alpha", "s1", at, true) }},
		{"AddGap", func() error { return s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at, End: at, Cause: "gap"}) }},
	}
	for _, c := range calls {
		if err := c.fn(); err == nil {
			t.Errorf("%s succeeded on unusable store, want error", c.name)
		}
	}
}

func TestConcurrentCloseAndCoverageWritesAreRaceFree(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = s.BeginCapture(ctx, "alpha", "sess", "irc", at)
			_ = s.Heartbeat(ctx, "sess", at)
			_ = s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at, End: at, Cause: "gap"})
			_ = s.EndChannelCapture(ctx, "alpha", "sess", at, true)
			_ = s.EndCapture(ctx, "sess", at, true)
			_, _ = s.HighWater(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_ = s.Close()
	}()
	close(start)
	wg.Wait()
}

func TestStorageFullMappedOnCoverageMigrationAndStartupWrites(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	if err := s.BeginCapture(ctx, "alpha", "open-sess", "irc", at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA max_page_count = 1"); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 16*1024)
	if err := s.BeginCapture(ctx, "alpha", big, "irc", at); !errors.Is(err, history.ErrStorageFull) {
		t.Fatalf("BeginCapture on full DB = %v, want ErrStorageFull", err)
	}
	if err := s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at, End: at, Cause: big}); !errors.Is(err, history.ErrStorageFull) {
		t.Fatalf("AddGap on full DB = %v, want ErrStorageFull", err)
	}
	err := commitSchema(ctx, s.db, s.schema, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, "INSERT INTO capture_gaps(channel,started,ended,cause) VALUES('alpha',1,2,?)", big)
		return e
	})
	if !errors.Is(err, history.ErrStorageFull) {
		t.Fatalf("commitSchema on full DB = %v, want ErrStorageFull", err)
	}
	if _, err := s.db.ExecContext(ctx, "CREATE TEMP TRIGGER full_update BEFORE UPDATE ON capture_intervals BEGIN INSERT INTO capture_gaps(channel,started,ended,cause) VALUES('alpha',1,2,'"+big+"'); END"); err != nil {
		t.Fatal(err)
	}
	if err := recoverUncleanCaptures(ctx, s.db); !errors.Is(err, history.ErrStorageFull) {
		t.Fatalf("recoverUncleanCaptures on full DB = %v, want ErrStorageFull", err)
	}
}

func TestOpenContextAndOpenWriterContextRespectCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	existing := currentStore(t)
	if s, err := OpenContext(ctx, existing); !errors.Is(err, context.Canceled) {
		_ = s.Close()
		t.Fatalf("OpenContext(canceled) = %v, want context.Canceled", err)
	}

	missing := missingStore(t)
	if s, err := OpenWriterContext(ctx, missing); !errors.Is(err, context.Canceled) {
		_ = s.Close()
		t.Fatalf("OpenWriterContext(canceled) = %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenWriterContext created file on canceled context: %v", err)
	}
}
