package sqlite

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// sessionsBase is the start of sessionsFixture's first session.
var sessionsBase = time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)

// sessionsFixture writes three sessions into the store at path:
//
//   - "1000", a `twi record` session over alpha and beta from 0m to 20m. beta
//     parts at 5m and rejoins at 10m. alpha has three messages, one of them
//     deleted, and beta one in each interval.
//   - "tui-2000", a TUI session over beta from 6m to 8m, while "1000" had
//     parted beta, with one message at 7m.
//   - "3000", a `twi record` session over gamma from 30m whose writer
//     crashed: its interval is still open, last heartbeat at 31m.
//
// The writer is closed, so the crashed interval stays open until a writer
// opens the store again.
func sessionsFixture(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "private", "chat.db")
	w, err := OpenWriterContext(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	at := func(d time.Duration) time.Time { return sessionsBase.Add(d) }
	deleted := automation.Record{Type: "message_deleted", ID: "delete-a2", TargetMessageID: "a2",
		Channel: automation.Channel{ID: "alpha", Login: "alpha"}, EventAt: at(3 * time.Minute), ReceivedAt: at(3 * time.Minute)}
	steps := []func() error{
		func() error { return w.BeginCapture(ctx, "alpha", "1000", "irc", at(0)) },
		func() error { return w.BeginCapture(ctx, "beta", "1000", "irc", at(time.Minute)) },
		appendStep(ctx, w, message("alpha", "a1", at(10*time.Second)), message("alpha", "a2", at(2*time.Minute)), message("beta", "b1", at(4*time.Minute)), deleted),
		func() error { return w.EndChannelCapture(ctx, "beta", "1000", at(5*time.Minute), true) },
		func() error { return w.BeginCapture(ctx, "beta", "tui-2000", "irc", at(6*time.Minute)) },
		appendStep(ctx, w, message("beta", "b2", at(7*time.Minute))),
		func() error { return w.EndCapture(ctx, "tui-2000", at(8*time.Minute), true) },
		func() error { return w.BeginCapture(ctx, "beta", "1000", "irc", at(10*time.Minute)) },
		appendStep(ctx, w, message("alpha", "a3", at(11*time.Minute)), message("beta", "b3", at(12*time.Minute))),
		func() error { return w.EndCapture(ctx, "1000", at(20*time.Minute), true) },
		func() error { return w.BeginCapture(ctx, "gamma", "3000", "eventsub", at(30*time.Minute)) },
		appendStep(ctx, w, message("gamma", "g1", at(30*time.Minute+30*time.Second))),
		func() error { return w.Heartbeat(ctx, "3000", at(31*time.Minute)) },
		w.Close,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func appendStep(ctx context.Context, w *Store, records ...automation.Record) func() error {
	return func() error {
		_, err := w.AppendBatch(ctx, records)
		return err
	}
}

// openSessions opens the store at path read-only, judging health at now.
func openSessions(t *testing.T, path string, now time.Time) SessionReader {
	t.Helper()
	s, err := OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.now = func() time.Time { return now }
	return SessionReader{Store: s}
}

func span(from, to time.Duration, clean bool) history.SessionInterval {
	interval := history.SessionInterval{Started: sessionsBase.Add(from), Clean: clean}
	if to >= 0 {
		interval.Ended = new(sessionsBase.Add(to))
	}
	return interval
}

// TestSessionsListCaptureSessions pins the sessions of sessionsFixture: one
// per session id, newest first, with each channel's intervals, its visible
// messages within them and the session's end, cleanliness and health.
func TestSessionsListCaptureSessions(t *testing.T) {
	t.Parallel()
	reader := openSessions(t, sessionsFixture(t), sessionsBase.Add(31*time.Minute+10*time.Second))
	got, err := reader.Sessions(t.Context(), history.SessionQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []history.Session{
		{ID: "3000", Transport: "eventsub", Started: sessionsBase.Add(30 * time.Minute), Healthy: true, Channels: []history.SessionChannel{
			{Channel: "gamma", Intervals: []history.SessionInterval{span(30*time.Minute, -1, false)}, Messages: 1},
		}},
		{ID: "tui-2000", Transport: "irc", Started: sessionsBase.Add(6 * time.Minute), Ended: new(sessionsBase.Add(8 * time.Minute)), Clean: true, Channels: []history.SessionChannel{
			{Channel: "beta", Intervals: []history.SessionInterval{span(6*time.Minute, 8*time.Minute, true)}, Messages: 1},
		}},
		{ID: "1000", Transport: "irc", Started: sessionsBase, Ended: new(sessionsBase.Add(20 * time.Minute)), Clean: true, Channels: []history.SessionChannel{
			{Channel: "alpha", Intervals: []history.SessionInterval{span(0, 20*time.Minute, true)}, Messages: 2},
			{Channel: "beta", Intervals: []history.SessionInterval{span(time.Minute, 5*time.Minute, true), span(10*time.Minute, 20*time.Minute, true)}, Messages: 2},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions:\n got %+v\nwant %+v", got, want)
	}
	if origins := []string{got[0].Origin(), got[1].Origin()}; origins[0] != "record" || origins[1] != "tui" {
		t.Fatalf("origins = %v, want record, tui", origins)
	}
	assertSessionCountsMatchReads(t, reader.Store, got)
}

// assertSessionCountsMatchReads requires each channel's message count to
// equal what a received-time read of its intervals returns, the read
// `consume --time-field received --since --until --allow-partial` makes.
func assertSessionCountsMatchReads(t *testing.T, s *Store, sessions []history.Session) {
	t.Helper()
	for _, session := range sessions {
		for _, channel := range session.Channels {
			var read int64
			for _, interval := range channel.Intervals {
				q := history.Query{Channels: []string{channel.Channel}, Since: interval.Started, TimeField: history.TimeReceived, AllowPartial: true}
				if interval.Ended != nil {
					q.Until = *interval.Ended
				}
				records, _, err := readHistory(t.Context(), s, q)
				if err != nil {
					t.Fatal(err)
				}
				read += int64(len(records))
			}
			if read != channel.Messages {
				t.Errorf("session %s #%s: message count %d, a read of its intervals returns %d", session.ID, channel.Channel, channel.Messages, read)
			}
		}
	}
}

func TestSessionsQueryFiltersAndLimit(t *testing.T) {
	t.Parallel()
	reader := openSessions(t, sessionsFixture(t), sessionsBase.Add(time.Hour))
	tests := []struct {
		name string
		q    history.SessionQuery
		want []string
	}{
		{"every session, newest first", history.SessionQuery{Limit: 10}, []string{"3000", "tui-2000", "1000"}},
		{"limit keeps the newest", history.SessionQuery{Limit: 2}, []string{"3000", "tui-2000"}},
		{"a channel selects its sessions", history.SessionQuery{Channels: []string{"beta"}, Limit: 10}, []string{"tui-2000", "1000"}},
		{"since keeps sessions capturing after it", history.SessionQuery{Since: sessionsBase.Add(15 * time.Minute), Limit: 10}, []string{"3000", "1000"}},
		{"since keeps an open session", history.SessionQuery{Since: sessionsBase.Add(50 * time.Minute), Limit: 10}, []string{"3000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := reader.Sessions(t.Context(), tt.q)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(got))
			for _, s := range got {
				ids = append(ids, s.ID)
			}
			if !reflect.DeepEqual(ids, tt.want) {
				t.Fatalf("sessions = %v, want %v", ids, tt.want)
			}
		})
	}
	// A channel filter selects sessions, not channels: 1000 still lists alpha.
	got, err := reader.Sessions(t.Context(), history.SessionQuery{Channels: []string{"beta"}, Limit: 10})
	if err != nil || len(got) != 2 || len(got[1].Channels) != 2 {
		t.Fatalf("beta sessions = %+v, %v; want 1000 with alpha and beta", got, err)
	}
	for _, limit := range []int{0, history.MaxSessions + 1} {
		if _, err := reader.Sessions(t.Context(), history.SessionQuery{Limit: limit}); err == nil {
			t.Errorf("limit %d: no error", limit)
		}
	}
}

// TestSessionsReportCrashRecovery: a writer that opens the store after a
// crash ends the open interval at its last heartbeat, unclean.
func TestSessionsReportCrashRecovery(t *testing.T) {
	t.Parallel()
	path := sessionsFixture(t)
	writer, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader := openSessions(t, path, sessionsBase.Add(time.Hour))
	got, err := reader.Sessions(t.Context(), history.SessionQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	crashed := got[0]
	if crashed.ID != "3000" || crashed.Ended == nil || !crashed.Ended.Equal(sessionsBase.Add(31*time.Minute)) || crashed.Clean || crashed.Healthy {
		t.Fatalf("crashed session = %+v, want ended at its 31m heartbeat, unclean and not healthy", crashed)
	}
}

// TestSessionsMarkRetentionPrunedChannelsPartial: once retention removed
// alpha's first message, alpha is partial in the session that recorded it
// and counts only what is left; beta, with nothing pruned, is not.
func TestSessionsMarkRetentionPrunedChannelsPartial(t *testing.T) {
	t.Parallel()
	path := sessionsFixture(t)
	writer, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := sessionsBase.Add(time.Minute)
	report, err := writer.Prune(t.Context(), history.Retention{Age: 24 * time.Hour, MaxBytes: history.DefaultMaxBytes, Now: cutoff.Add(24 * time.Hour)}, false)
	if err != nil || report.Records != 1 {
		t.Fatalf("prune = %+v, %v; want a1 removed", report, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader := openSessions(t, path, sessionsBase.Add(time.Hour))
	got, err := reader.Sessions(t.Context(), history.SessionQuery{Channels: []string{"alpha"}, Limit: 10})
	if err != nil || len(got) != 1 {
		t.Fatalf("alpha sessions = %+v, %v", got, err)
	}
	alpha, beta := got[0].Channels[0], got[0].Channels[1]
	if !alpha.Partial || alpha.Messages != 1 || beta.Partial || beta.Messages != 2 {
		t.Fatalf("channels = %+v, want alpha partial with 1 message and beta whole with 2", got[0].Channels)
	}
	assertSessionCountsMatchReads(t, reader.Store, got)
}
