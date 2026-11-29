package emoji

import "testing"

// BenchmarkAssetID classifies a mix of what chat text holds: emoji of one,
// two and several codepoints, and text clusters that are not emoji.
func BenchmarkAssetID(b *testing.B) {
	clusters := []string{"a", "😀", "👍🏽", "🇺🇸", "☕️", "👨‍👩‍👧", "こ", "1️⃣", "★"}
	b.ReportAllocs()
	for b.Loop() {
		for _, cluster := range clusters {
			AssetID(cluster)
		}
	}
}
