package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

// benchNow fixes the clock so timestamp formatting cannot drift between runs.
var benchNow = time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)

func BenchmarkRowsASCII(b *testing.B) {
	benchmarkRows(b, display.LayoutInline, strings.Repeat("the quick brown fox jumps over the lazy dog ", 4))
}

func BenchmarkRowsCJK(b *testing.B) {
	benchmarkRows(b, display.LayoutInline, strings.Repeat("こんにちは世界、今日はいい天気ですね。", 4))
}

func BenchmarkRowsEmoji(b *testing.B) {
	benchmarkRows(b, display.LayoutInline, strings.Repeat("gg 😀 👍🏽 🇺🇸 ☕️ nice ", 6))
}

func BenchmarkRowsMention(b *testing.B) {
	benchmarkRows(b, display.LayoutInline, strings.Repeat("@bench_streamer that clutch 😀 was unreal, gg @other_viewer ", 3))
}

func BenchmarkRowsGrouped(b *testing.B) {
	benchmarkRows(b, display.LayoutGrouped, strings.Repeat("the quick brown fox jumps over the lazy dog ", 4))
}

func benchmarkRows(b *testing.B, layout display.LayoutMode, text string) {
	msg := twitch.ChatMessage{
		Timestamp:   benchNow.Add(-10 * time.Minute),
		AuthorID:    "1001",
		AuthorLogin: "bench_viewer",
		DisplayName: "Bench_Viewer",
		Badges:      []twitch.Badge{{SetID: "subscriber", ID: "12"}},
		Type:        twitch.MessageTypeChat,
		Text:        text,
	}
	opts := DefaultOptions(80)
	opts.Layout = layout
	opts.Assets = FallbackAssetOptions()
	opts.Meta.Now = benchNow
	b.ReportAllocs()
	for b.Loop() {
		Rows(msg, opts)
	}
}
