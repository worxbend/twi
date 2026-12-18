package app

import (
	"fmt"
	"testing"
)

// BenchmarkMessageAtVisibleChatRow measures the hit-test behind a chat click.
// It should cost the same at any backlog length, because it indexes only the
// window the renderer draws.
func BenchmarkMessageAtVisibleChatRow(b *testing.B) {
	for _, count := range []int{100, 2000} {
		b.Run(fmt.Sprintf("messages=%d", count), func(b *testing.B) {
			model := benchModel(b, count)
			warmRenderCaches(model)
			layout := model.layout()
			row := layout.chat.contentHeight / 2
			if _, ok := messageAtVisibleChatRow(model, layout, row); !ok {
				b.Fatalf("row %d of %d messages hit nothing, want a message", row, count)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, _ = messageAtVisibleChatRow(model, layout, row)
			}
		})
	}
}
