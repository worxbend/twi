package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

func TestHistorySourceReplaysFollowsAndCannotSend(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "history.sqlite3")
	writer, err := sqlite.OpenWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	record := automation.Record{SchemaVersion: 1, Type: "message", ID: "first", Channel: automation.Channel{Login: "alpha"}, Author: automation.Author{Login: "viewer"}, Text: "first observed message", EventAt: time.Now().UTC(), ReceivedAt: time.Now().UTC(), Transport: "irc"}
	if _, _, err := writer.Append(ctx, record); err != nil {
		t.Fatal(err)
	}
	source, err := livechat.NewHistorySource(ctx, sqliteHistory.historySourceOpener(path), []string{"#Alpha"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, ok := any(source).(livechat.Sender); ok {
		t.Fatal("history reader unexpectedly implements sends")
	}
	receive := func(want string) {
		t.Helper()
		select {
		case message := <-source.Messages():
			if message.ID != want {
				t.Fatalf("message=%+v wantID=%s", message, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("history message timed out")
		}
	}
	receive("first")
	// This append crosses the frozen replay boundary; following must emit it once.
	record.ID = "second"
	record.Text = "second observed message"
	record.ReceivedAt = time.Now().UTC()
	record.EventAt = record.ReceivedAt
	if _, _, err := writer.Append(ctx, record); err != nil {
		t.Fatal(err)
	}
	receive("second")
	moderation := automation.Record{SchemaVersion: 1, Type: string(twitch.ModerationMessageDeleted), Channel: record.Channel, TargetMessageID: "second", ReceivedAt: time.Now().UTC(), EventAt: time.Now().UTC()}
	if _, _, err := writer.Append(ctx, moderation); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-source.Moderations():
		if event.TargetMessageID != "second" {
			t.Fatalf("moderation=%+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow moderation timed out")
	}
	select {
	case duplicate := <-source.Messages():
		t.Fatalf("duplicate message=%+v", duplicate)
	default:
	}
}
