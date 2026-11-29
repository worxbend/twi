package twitch

import (
	"testing"
	"time"
	"unsafe"
)

// BenchmarkEventChannelThroughput measures the cost of handing a chat Event
// to a consumer through a buffered channel, the way every transport delivers
// events. Event carries every payload by value, so each send copies the whole
// union; the event-bytes metric records that copy size. Switching payloads to
// pointers is only worth it if this benchmark shows a material cost (NET-011).
func BenchmarkEventChannelThroughput(b *testing.B) {
	event := Event{Kind: EventMessage, Message: benchmarkChatMessage()}
	events := make(chan Event, 128)
	received := make(chan int)
	go func() {
		count := 0
		for ev := range events {
			if ev.Kind == EventMessage {
				count++
			}
		}
		received <- count
	}()
	b.ReportAllocs()
	sent := 0
	for b.Loop() {
		events <- event
		sent++
	}
	close(events)
	if got := <-received; got != sent {
		b.Fatalf("consumer received %d events, want %d", got, sent)
	}
	b.ReportMetric(float64(unsafe.Sizeof(event)), "event-bytes")
}

func benchmarkChatMessage() ChatMessage {
	return ChatMessage{
		ID:          "msg-1",
		Channel:     "example",
		ChannelID:   "1001",
		Timestamp:   time.Unix(1_700_000_000, 0),
		AuthorLogin: "viewer",
		AuthorID:    "2002",
		DisplayName: "Viewer",
		AuthorColor: "#1E90FF",
		Badges:      []Badge{{SetID: "subscriber", ID: "12"}},
		Text:        "hello chat Kappa",
		Fragments: []MessageFragment{
			{Type: FragmentText, Text: "hello chat "},
			{Type: FragmentEmote, Text: "Kappa", Ref: EmoteAssetRef("25")},
		},
		Emotes: []Emote{{ID: "25", Name: "Kappa", Start: 11, End: 15}},
		Type:   MessageTypeChat,
	}
}
