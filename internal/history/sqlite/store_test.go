package sqlite

import (
	"context"
	"errors"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	s, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func message(channel, id string, at time.Time) automation.Record {
	return automation.Record{Type: "message", ID: id, Channel: automation.Channel{ID: channel, Login: channel}, Author: automation.Author{ID: "user"}, Text: "body", EventAt: at, ReceivedAt: at, Transport: "irc"}
}

// readHistory reads q the way production readers do (cli consume_history,
// app history_chat): retention check, TailBoundary for a Last query, then
// ReadThrough pages up to the captured high-water mark.
func readHistory(ctx context.Context, s *Store, q history.Query) ([]history.StoredRecord, int64, error) {
	if !q.AllowPartial {
		if err := s.CheckRetention(ctx, q); err != nil {
			return nil, 0, err
		}
	}
	high, err := s.HighWater(ctx)
	if err != nil {
		return nil, 0, err
	}
	if q.Last > 0 {
		selection, err := s.TailBoundary(ctx, q)
		if err != nil {
			return nil, high, err
		}
		high, q.ChannelStarts, q.Last = selection.HighWater, selection.Starts, 0
	}
	var records []history.StoredRecord
	for after := int64(0); after < high; {
		page, next, err := s.ReadThrough(ctx, q, after, high, 256)
		if err != nil {
			return nil, high, err
		}
		records = append(records, page...)
		after = next
	}
	return records, high, nil
}
func TestStoreDedupTailAndCursor(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	for i, id := range []string{"1", "2", "3"} {
		r := message("alpha", id, at.Add(time.Duration(i)*time.Second))
		if _, ok, err := s.Append(ctx, r); err != nil || !ok {
			t.Fatalf("append %v %v", ok, err)
		}
	}
	if _, ok, err := s.Append(ctx, message("alpha", "1", at)); err != nil || ok {
		t.Fatalf("dedup %v %v", ok, err)
	}
	if _, ok, err := s.Append(ctx, message("beta", "1", at)); err != nil || !ok {
		t.Fatal("shared observation collapsed")
	}
	records, high, err := readHistory(ctx, s, history.Query{Channels: []string{"alpha", "beta"}, Last: 1, AllowPartial: true})
	if err != nil || len(records) != 2 || records[0].Record.ID != "3" {
		t.Fatalf("tail %#v %v", records, err)
	}
	seq, err := s.ParseCursor(ctx, s.Cursor(high))
	if err != nil || seq != high {
		t.Fatal(seq, err)
	}
	reader, err := OpenContext(t.Context(), s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	more, scan, err := reader.ReadAfter(ctx, history.Query{Channels: []string{"missing"}}, 0, 10)
	if err != nil || len(more) != 0 || scan != high {
		t.Fatalf("scan %d %v", scan, err)
	}
	if _, err = s.ParseCursor(ctx, s.Cursor(high+1)); !errors.Is(err, history.ErrCursorExpired) {
		t.Fatal(err)
	}
}
func TestModerationCannotRestoreBody(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.Append(ctx, message("alpha", "1", at))
	r := message("alpha", "2", at)
	r.Reply = &automation.Reply{ParentID: "1", Text: "body"}
	s.Append(ctx, r)
	_, _, err := s.Append(ctx, automation.Record{Type: "message_deleted", Channel: r.Channel, TargetMessageID: "1", ReceivedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	s.Append(ctx, message("alpha", "1", at))
	records, _, err := readHistory(ctx, s, history.Query{Channels: []string{"alpha"}})
	if err != nil || len(records) != 1 || records[0].Record.Reply.Text != "" {
		t.Fatalf("moderation %#v %v", records, err)
	}
	all, _, err := readHistory(ctx, s, history.Query{Channels: []string{"alpha"}, AllEvents: true})
	if err != nil || all[0].Record.Text != "" || !all[0].Record.Deleted {
		t.Fatal(all, err)
	}
}
func TestCoverageAndRestart(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	if err := s.BeginCapture(ctx, "alpha", "session", "irc", at); err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Minute)
	s.Heartbeat(ctx, "session", end)
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, end); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at.Add(-time.Second), end); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
	if err := s.Healthy(ctx, []string{"alpha"}, end.Add(16*time.Second)); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
	s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(time.Second), End: at.Add(2 * time.Second), Cause: "overflow"})
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, end); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
	path := s.path
	s.Close()
	s2, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	status, err := s2.Status(ctx)
	if err != nil || status.Captures[0].Ended == nil || status.Captures[0].Clean {
		t.Fatal(status, err)
	}
}
func TestRetentionMonotonicAndLocks(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	r, _, err := s.Append(ctx, message("alpha", "1", at.Add(-2*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = OpenWriterContext(t.Context(), s.path); !errors.Is(err, history.ErrWriterBusy) {
		t.Fatal(err)
	}
	plan, err := s.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, true)
	if err != nil || plan.Records != 1 {
		t.Fatal(plan, err)
	}
	result, err := s.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, false)
	if err != nil || result.Records != 1 {
		t.Fatal(result, err)
	}
	r2, _, err := s.Append(ctx, message("alpha", "2", at))
	if err != nil || r2.Seq <= r.Seq {
		t.Fatal(r2, err)
	}
	if _, err = s.ParseCursor(ctx, s.Cursor(0)); !errors.Is(err, history.ErrCursorExpired) {
		t.Fatal(err)
	}
}
func TestPrivateFilesAndCheckpoint(t *testing.T) {
	s := fixture(t)
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		info, err := os.Stat(s.path + suffix)
		if err == nil && info.Mode().Perm() != 0600 {
			t.Fatal(suffix, info.Mode())
		}
	}
	path := filepath.Join(t.TempDir(), "cursor")
	c := history.Checkpoint{SchemaVersion: 1, UUID: s.uuid, Position: 3, Fingerprint: "x"}
	if err := history.WriteCheckpoint(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := history.ReadCheckpoint(path)
	if err != nil || got.Position != 3 {
		t.Fatal(got, err)
	}
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(s.path, link)
	if _, err = OpenContext(t.Context(), link); err == nil {
		t.Fatal("accepted symlink")
	}
	if _, err = OpenContext(t.Context(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("created reader store")
	}
}

func TestSQLiteVersionAndCancellation(t *testing.T) {
	s := fixture(t)
	var v string
	if err := s.db.QueryRow("select sqlite_version()").Scan(&v); err != nil {
		t.Fatal(err)
	}
	t.Log("embedded SQLite", v)
	if v < "3.51.3" {
		t.Fatal("SQLite lacks WAL-reset fix", v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.HighWater(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestPageBoundaryDoesNotCaptureFuture(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.Append(ctx, message("alpha", "1", at))
	high, err := s.HighWater(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Append(ctx, message("alpha", "2", at))
	rows, scan, err := s.ReadThrough(ctx, history.Query{Channels: []string{"alpha"}}, 0, high, 1)
	if err != nil || len(rows) != 1 || rows[0].Record.ID != "1" || scan != high {
		t.Fatal(rows, scan, err)
	}
}

func TestClearRedactsOtherAuthorsReply(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.Append(ctx, message("alpha", "1", at))
	r := message("alpha", "2", at)
	r.Author.ID = "other"
	r.Reply = &automation.Reply{ParentID: "1", Text: "body"}
	s.Append(ctx, r)
	if _, _, err := s.Append(ctx, automation.Record{Type: "user_banned", Channel: r.Channel, TargetUserID: "user", ReceivedAt: at}); err != nil {
		t.Fatal(err)
	}
	rows, _, err := readHistory(ctx, s, history.Query{Channels: []string{"alpha"}})
	if err != nil || len(rows) != 1 || rows[0].Record.Reply.Text != "" {
		t.Fatal(rows, err)
	}
}
func TestRefreshBufferedModeration(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	r, _, err := s.Append(ctx, message("alpha", "1", at))
	if err != nil {
		t.Fatal(err)
	}
	s.Append(ctx, automation.Record{Type: "message_deleted", Channel: r.Record.Channel, TargetMessageID: r.Record.ID, ReceivedAt: at})
	got, visible, err := s.Refresh(ctx, r, false)
	if err != nil || visible || got.Record.Text != "" {
		t.Fatal(got, visible, err)
	}
}

// TestRefreshPreparedStatement pins Refresh's prepared query: a cancelled
// first Refresh fails before it prepares anything, a prepare cut short by
// cancellation is not kept, a record refreshed once is re-read under
// moderation that lands later, and Close releases the statement.
func TestRefreshPreparedStatement(t *testing.T) {
	s := fixture(t)
	ctx := t.Context()
	at := time.Now().UTC()
	r, _, err := s.Append(ctx, message("alpha", "1", at))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = s.Refresh(cancelled, r, false); !errors.Is(err, context.Canceled) || s.refreshSQL != nil {
		t.Fatalf("Refresh under a cancelled context = %v and prepared %v, want context.Canceled and nothing prepared", err, s.refreshSQL != nil)
	}
	if stmt, err := refreshStatement(cancelled, s); !errors.Is(err, context.Canceled) || stmt != nil || s.refreshSQL != nil {
		t.Fatalf("refreshStatement under a cancelled context = %v, %v and kept %v; want context.Canceled and nothing kept", stmt, err, s.refreshSQL != nil)
	}
	if _, visible, err := s.Refresh(ctx, r, false); err != nil || !visible {
		t.Fatalf("Refresh after a cancelled one = %v, %v; want the record visible", visible, err)
	}
	if _, _, err = s.Append(ctx, automation.Record{Type: "message_deleted", Channel: r.Record.Channel, TargetMessageID: r.Record.ID, ReceivedAt: at}); err != nil {
		t.Fatal(err)
	}
	if got, visible, err := s.Refresh(ctx, r, false); err != nil || visible || got.Record.Text != "" {
		t.Fatalf("Refresh after moderation = %+v, %v, %v; want the record hidden", got.Record, visible, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDelayedMessagesRespectModerationWatermarks(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	if _, _, err := s.Append(ctx, automation.Record{Type: "chat_cleared", Channel: automation.Channel{Login: "alpha"}, EventAt: at, ReceivedAt: at}); err != nil {
		t.Fatal(err)
	}
	r, _, err := s.Append(ctx, message("alpha", "late", at.Add(-time.Second)))
	if err != nil || !r.Record.Deleted || r.Record.Text != "" {
		t.Fatal(r, err)
	}
	future := message("alpha", "future", at.Add(time.Second))
	future.Reply = &automation.Reply{ParentID: "late", Text: "deleted preview"}
	got, _, err := s.Append(ctx, future)
	if err != nil || got.Record.Reply.Text != "" {
		t.Fatal(got, err)
	}
}
func TestDelayedReplyRespectsDeletion(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.Append(ctx, automation.Record{Type: "message_deleted", Channel: automation.Channel{Login: "alpha"}, TargetMessageID: "parent", EventAt: at, ReceivedAt: at})
	r := message("alpha", "reply", at.Add(time.Second))
	r.Reply = &automation.Reply{ParentID: "parent", Text: "removed body"}
	got, _, err := s.Append(ctx, r)
	if err != nil || got.Record.Reply.Text != "" {
		t.Fatal(got, err)
	}
}
func TestQuietCaptureMetadataPruned(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.BeginCapture(ctx, "alpha", "old", "irc", at.Add(-3*time.Hour))
	s.EndCapture(ctx, "old", at.Add(-2*time.Hour), true)
	s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(-3 * time.Hour), End: at.Add(-2 * time.Hour), Cause: "network"})
	out, err := s.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, false)
	if err != nil || out.Records != 0 {
		t.Fatal(out, err)
	}
	status, err := s.Status(ctx)
	if err != nil || len(status.Captures) != 0 || len(status.Gaps) != 0 {
		t.Fatal(status, err)
	}
}
func TestMigrationPreservesIdentity(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	r, _, err := s.Append(ctx, message("alpha", "1", time.Now().UTC()))
	if err != nil {
		t.Fatal(err)
	}
	id := s.UUID()
	cursor := s.Cursor(r.Seq)
	if _, err = s.db.Exec("DROP TRIGGER event_search_insert; DROP TRIGGER event_search_update; DROP TRIGGER event_search_delete; DROP TABLE event_search; DROP TABLE moderation_boundaries; DROP TABLE retention_state; DROP TABLE store_policy; ALTER TABLE tombstones DROP COLUMN deleted_at; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	path := s.path
	s.Close()
	reopened, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.UUID() != id {
		t.Fatal("migration changed identity")
	}
	if seq, err := reopened.ParseCursor(ctx, cursor); err != nil || seq != r.Seq {
		t.Fatal(seq, err)
	}
}

func TestRetainedCoverageDoesNotHidePrunedWindow(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.BeginCapture(ctx, "alpha", "session", "irc", at.Add(-3*time.Hour))
	s.Heartbeat(ctx, "session", at)
	s.Append(ctx, message("alpha", "old", at.Add(-2*time.Hour)))
	s.Append(ctx, message("alpha", "new", at))
	if _, err := s.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, false); err != nil {
		t.Fatal(err)
	}
	q := history.Query{Channels: []string{"alpha"}, Since: at.Add(-3 * time.Hour), TimeField: history.TimeReceived}
	if err := s.CheckRetention(ctx, q); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
	if _, _, err := readHistory(ctx, s, q); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
	q.AllowPartial = true
	if rows, _, err := readHistory(ctx, s, q); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}

func TestStatusReportsRetentionHealthAndPrivacy(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.BeginCapture(ctx, "alpha", "session", "irc", at)
	s.Prune(ctx, history.Retention{Age: 2 * time.Hour, MaxBytes: 16 << 20, Now: at}, false)
	status, err := s.Status(ctx)
	if err != nil || status.DatabaseSchema != pinnedSchemaVersion || !status.PrivateFiles || status.RetentionAge != "2h0m0s" || status.MaxBytes != 16<<20 || len(status.Captures) != 1 || !status.Captures[0].Healthy {
		t.Fatal(status, err)
	}
	if err = os.Chmod(s.path, 0644); err != nil {
		t.Fatal(err)
	}
	status, err = s.Status(ctx)
	if err != nil || status.PrivateFiles {
		t.Fatal(status, err)
	}
	os.Chmod(s.path, 0600)
}

func TestTailBoundaryAvoidsPayloadsAndSelectsPerChannel(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	s.BeginCapture(ctx, "alpha", "alpha-session", "irc", at.Add(-time.Minute))
	s.BeginCapture(ctx, "beta", "beta-session", "irc", at.Add(-time.Minute))
	s.Heartbeat(ctx, "alpha-session", at)
	s.Heartbeat(ctx, "beta-session", at)
	for _, r := range []automation.Record{message("alpha", "a1", at), message("beta", "b1", at), message("alpha", "a2", at), {Type: "notice", ID: "control", Channel: automation.Channel{Login: "alpha"}, ReceivedAt: at}, message("beta", "b2", at)} {
		if _, _, err := s.Append(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	selection, err := s.TailBoundary(ctx, history.Query{Channels: []string{"alpha", "beta"}, Last: 1})
	if err != nil || selection.Starts["alpha"] != 3 || selection.Starts["beta"] != 5 {
		t.Fatal(selection, err)
	}
	rows, _, err := s.ReadThrough(ctx, history.Query{Channels: []string{"alpha", "beta"}, AllEvents: true, ChannelStarts: selection.Starts}, 0, selection.HighWater, 256)
	if err != nil || len(rows) != 3 || rows[1].Record.Type != "notice" {
		t.Fatal(rows, err)
	}
	selection, err = s.TailBoundary(ctx, history.Query{Channels: []string{"alpha", "missing"}, Last: 1000000, AllowPartial: true})
	if err != nil || len(selection.Warnings) < 2 || selection.Starts["alpha"] != 1 || selection.Starts["missing"] != selection.HighWater+1 {
		t.Fatal(selection, err)
	}
	if _, err = s.TailBoundary(ctx, history.Query{Channels: []string{"alpha"}, Last: 3}); !errors.Is(err, history.ErrIncomplete) {
		t.Fatal(err)
	}
}
