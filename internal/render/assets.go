package render

import (
	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

// emoteAssetKind is the AssetRef kind every channel emote carries, whether it
// arrived as a rich message fragment or as a legacy emote range.
const emoteAssetKind = twitch.AssetKindTwitchEmote

func emoteFragmentRef(fragment twitch.MessageFragment) twitch.AssetRef {
	ref := fragment.Ref
	if ref.Kind == "" {
		ref.Kind = emoteAssetKind
	}
	if ref.ID == "" {
		_, id, ok := twitch.StaticEmoteCDNURL(ref.URL)
		if ok {
			ref.ID = id
		}
	}
	return ref
}

func emoteAssetRef(emote twitch.Emote) twitch.AssetRef {
	ref := emote.Ref
	if ref.Kind == "" {
		ref.Kind = emoteAssetKind
	}
	if ref.ID == "" {
		ref.ID = emote.ID
	}
	return ref
}

func emojiAssetRef(text string, ref twitch.AssetRef) twitch.AssetRef {
	if ref.Kind == "" {
		ref.Kind = "emoji"
	}
	if ref.ID == "" || ref.ID == text {
		if id, ok := emoji.AssetID(text); ok {
			ref.ID = id
		} else if ref.ID == "" {
			ref.ID = text
		}
	}
	return ref
}

// badgeAssetKind is the AssetRef kind every badge carries, mirroring
// emoteAssetKind for channel emotes.
const badgeAssetKind = twitch.AssetKindBadge

func badgeAssetID(badge twitch.Badge) string {
	if badge.ID == "" {
		return badge.SetID
	}
	return badge.SetID + "/" + badge.ID
}

func badgeAssetRef(badge twitch.Badge) twitch.AssetRef {
	ref := badge.Ref
	if ref.Kind == "" {
		ref.Kind = badgeAssetKind
	}
	if ref.ID == "" {
		ref.ID = badgeAssetID(badge)
	}
	return ref
}
