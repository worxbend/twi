package widget

import (
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// EmoteNames is the set of entries' names that chat draws as emotes when a
// message types one as plain text. It is nil when entries name no emote.
func EmoteNames(entries []assets.EmoteEntry) *render.EmoteNames {
	refs := make(map[string]twitch.AssetRef, len(entries))
	for _, entry := range entries {
		refs[entry.Name] = entry.Ref
	}
	return render.NewEmoteNames(refs)
}

// EmoteSourceTag is the emote picker's badge for an entry from source:
// "global", "#channel" for the channel chat shows, or "emoji"; "" when the
// source is not known.
func EmoteSourceTag(source assets.EmoteSource, channel string) string {
	switch source {
	case assets.EmoteSourceGlobal, assets.EmoteSourceEmoji:
		return string(source)
	case assets.EmoteSourceChannel:
		if channel != "" {
			return "#" + channel
		}
		return string(source)
	}
	return ""
}
