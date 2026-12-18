package capture

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/twitch"
)

const burstChannel = "perf"

// TestRecorderSurvivesBurst pins PERF-015: the chat UI recorder must absorb
// 2,000 records at about 2,000/s into a 50k-row store (10% replies, 1%
// moderation) without overflowing and ending capture. T-097 moved it here
// from internal/history with the recorder; T-098 enables it. It measures real
// SQLite commit throughput, so host load decides it as much as the code does:
// like the history wall-clock budgets, it runs only with TWI_PERF_BUDGETS=1
// (T-212). TestRecorderAbsorbsBurstWhileCommitsLag holds the same contract
// on a fake clock in every run.
func TestRecorderSurvivesBurst(t *testing.T) {
	if os.Getenv("TWI_PERF_BUDGETS") != "1" {
		t.Skip("wall-clock burst test; set TWI_PERF_BUDGETS=1 to run it")
	}
	if testing.Short() {
		t.Skip("wall-clock burst test; seeds 50k rows")
	}
	if raceEnabled {
		t.Skip("wall-clock burst test; race instrumentation slows every commit")
	}
	const seeded, burst, perTick = 50_000, 2_000, 20
	store, err := sqlite.OpenWriterContext(t.Context(), filepath.Join(t.TempDir(), "private", "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Now().UTC().Add(-time.Hour)
	seedBurstStore(t, store, seeded, at)
	r, err := Open(context.Background(), store, mustChannels(t, burstChannel), automation.TransportIRC, Options{SessionPrefix: "tui-"})
	if err != nil {
		t.Fatal(err)
	}
	r.Offer(readyEvent(burstChannel, time.Now().UTC()))
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for start := 0; start < burst; start += perTick {
		<-ticker.C
		for index := seeded + start; index < seeded+start+perTick; index++ {
			r.Offer(burstEvent(index, seeded, at))
		}
	}
	if err = r.Close(); err != nil {
		t.Fatalf("recorder ended with %v after the burst", err)
	}
}

func burstMessageID(index int) string { return fmt.Sprintf("m%d", index) }

// seedBurstStore appends count plain messages through AppendBatch, so the
// seeded rows match what capture writes.
func seedBurstStore(t *testing.T, store *sqlite.Store, count int, at time.Time) {
	t.Helper()
	for start := 0; start < count; start += history.MaxBatch {
		batch := make([]automation.Record, 0, history.MaxBatch)
		for index := start; index < min(start+history.MaxBatch, count); index++ {
			recordAt := at.Add(time.Duration(index) * time.Millisecond)
			batch = append(batch, automation.Record{
				SchemaVersion: 1, Type: "message", ID: burstMessageID(index), Text: "seeded",
				Channel: automation.Channel{ID: burstChannel, Login: burstChannel},
				Author:  automation.Author{ID: fmt.Sprintf("u%d", index%500), Login: fmt.Sprintf("viewer%d", index%500)},
				EventAt: recordAt, ReceivedAt: recordAt, TimeSource: automation.TimeSourceReceived,
				Transport: automation.TransportIRC, Source: automation.SourceLive,
			})
		}
		if _, err := store.AppendBatch(context.Background(), batch); err != nil {
			t.Fatal(err)
		}
	}
}

// burstEvent mixes 1% message deletions and 10% replies into plain traffic,
// all aimed at the first seeded messages.
func burstEvent(index, seeded int, at time.Time) chatservice.Event {
	eventAt := at.Add(time.Duration(index) * time.Millisecond)
	if index%100 == 0 {
		return chatservice.Event{Kind: chatservice.EventReceived, At: eventAt, Twitch: twitch.Event{
			Kind: twitch.EventModeration,
			Moderation: twitch.ModerationEvent{
				Type: twitch.ModerationMessageDeleted, Channel: burstChannel, RoomID: burstChannel,
				TargetMessageID: burstMessageID(index % seeded),
			},
		}}
	}
	message := twitch.ChatMessage{
		ID: burstMessageID(index), Channel: burstChannel, ChannelID: burstChannel, Text: "burst",
		AuthorID: fmt.Sprintf("u%d", index%500), AuthorLogin: fmt.Sprintf("viewer%d", index%500),
	}
	if index%10 == 0 {
		message.Reply = &twitch.Reply{ParentMessageID: burstMessageID((index * 7919) % seeded), ParentText: "parent body"}
	}
	return chatservice.Event{Kind: chatservice.EventReceived, At: eventAt, Twitch: twitch.Event{Kind: twitch.EventMessage, Message: message}}
}
