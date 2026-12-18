package widget

import "github.com/worxbend/twi/internal/assets"

// BuiltInEmojiEntries lists the emoji the Ctrl+E picker offers in every mode,
// live and mock, after the channel's resolved emotes.
func BuiltInEmojiEntries() []assets.EmoteEntry {
	names := []string{"✨", "💜", "🔥", "😂", "🎉", "👀", "🚀", "💬", "🌈", "⚡"}
	entries := make([]assets.EmoteEntry, len(names))
	for i, name := range names {
		entries[i] = assets.EmoteEntry{Name: name, Source: assets.EmoteSourceEmoji}
	}
	return entries
}
