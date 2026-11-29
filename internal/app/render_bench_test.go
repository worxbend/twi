package app

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// benchModel builds a sized model holding count backlog messages in the
// active channel, with animation off so the benchmark measures the static
// render path rather than reveal progress.
func benchModel(b *testing.B, count int) shellModel {
	b.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	// Trimming is what the cap change adds; disable it here so the benchmark
	// can still measure the cost of a large backlog directly.
	cfg.Chat.ScrollbackLimit = 0
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", cfg, clock)

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	model = updated.(shellModel)

	state := model.activeChannelState()
	state.timeline.seedSettled(make([]twitch.ChatMessage, 0, count))
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	for i := range count {
		state.timeline.seedSettled(append(state.timeline.messages, twitch.ChatMessage{
			ID:          fmt.Sprintf("bench-%d", i),
			Channel:     "example",
			AuthorLogin: fmt.Sprintf("chatter%d", i%64),
			DisplayName: fmt.Sprintf("Chatter%d", i%64),
			AuthorColor: "#9146ff",
			Text:        "this is a representative chat line with enough text to wrap on a narrow column",
			Timestamp:   base.Add(time.Duration(i) * time.Second),
			Type:        twitch.MessageTypeChat,
		}))
	}
	return model
}

// warmRenderCaches runs one View and one scroll clamp so a benchmark loop
// measures steady-state frames. b.Loop times its first iteration too, so
// without this the row-cache fill lands in the reported ns/op.
func warmRenderCaches(model shellModel) {
	_ = model.View().Content
	_ = model.maxScrollOffset()
}

func BenchmarkView(b *testing.B) {
	for _, count := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("messages=%d", count), func(b *testing.B) {
			model := benchModel(b, count)
			warmRenderCaches(model)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = model.View().Content
			}
		})
	}
}

// BenchmarkMaxScrollOffset isolates the scroll-clamp path, which several
// Update branches reach on every arriving message.
func BenchmarkMaxScrollOffset(b *testing.B) {
	for _, count := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("messages=%d", count), func(b *testing.B) {
			model := benchModel(b, count)
			warmRenderCaches(model)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = model.maxScrollOffset()
			}
		})
	}
}
