package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// benchModel builds a 120x40 model holding count backlog messages in the
// active channel; see benchModelSized.
func benchModel(b *testing.B, count int) shellModel {
	b.Helper()
	return benchModelSized(b, count, 120, 40)
}

// benchModelSized builds a width by height model holding count backlog
// messages in the active channel, with animation off so the benchmark
// measures the static render path rather than reveal progress. The backlog
// is seeded in one call. seedSettled does not trim, so all count messages
// stay even past the 2,000-message scrollback default; a ScrollbackLimit of
// 0 would not lift that cap, because trimScrollback reads 0 as the default.
func benchModelSized(b *testing.B, count, width, height int) shellModel {
	b.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	h := newMockHarness(b, "example", cfg, &appFakeClock{now: base})
	h.resize(width, height)

	messages := make([]twitch.ChatMessage, count)
	for i := range messages {
		messages[i] = twitch.ChatMessage{
			ID:          fmt.Sprintf("bench-%d", i),
			Channel:     "example",
			AuthorLogin: fmt.Sprintf("chatter%d", i%64),
			DisplayName: fmt.Sprintf("Chatter%d", i%64),
			AuthorColor: "#9146ff",
			Text:        "this is a representative chat line with enough text to wrap on a narrow column",
			Timestamp:   base.Add(time.Duration(i) * time.Second),
			Type:        twitch.MessageTypeChat,
		}
	}
	harnessSeedSettled(h, messages)
	return h.m
}

// warmRenderCaches runs one View and one scroll clamp so a benchmark loop
// measures steady-state frames. b.Loop times its first iteration too, so
// without this the row-cache fill lands in the reported ns/op.
func warmRenderCaches(model shellModel) {
	_ = model.View().Content
	_ = maxScrollOffset(model)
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

// BenchmarkViewSize draws a warm 1,000-message frame at common terminal
// sizes. Assembling and painting the frame costs per cell, so it grows with
// the window.
func BenchmarkViewSize(b *testing.B) {
	for _, size := range []struct{ width, height int }{{80, 24}, {120, 40}, {200, 60}, {320, 90}} {
		b.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(b *testing.B) {
			model := benchModelSized(b, 1000, size.width, size.height)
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
				_ = maxScrollOffset(model)
			}
		})
	}
}
