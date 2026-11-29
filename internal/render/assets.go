package render

import (
	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

// Every channel emote carries twitch.AssetKindTwitchEmote, whether it arrived
// as a rich message fragment (emoteFragmentRef) or as a legacy emote range
// (emoteAssetRef).

func emoteFragmentRef(fragment twitch.MessageFragment) twitch.AssetRef {
	var cdnID string
	if fragment.Ref.ID == "" {
		if _, id, ok := twitch.StaticEmoteCDNURL(fragment.Ref.URL); ok {
			cdnID = id
		}
	}
	return withEmoteDefaults(fragment.Ref, cdnID)
}

func emoteAssetRef(emote twitch.Emote) twitch.AssetRef {
	return withEmoteDefaults(emote.Ref, emote.ID)
}

// withEmoteDefaults fills what a channel emote's ref may leave out: the
// emote asset kind, and id when the ref names no ID of its own.
func withEmoteDefaults(ref twitch.AssetRef, id string) twitch.AssetRef {
	if ref.Kind == "" {
		ref.Kind = twitch.AssetKindTwitchEmote
	}
	if ref.ID == "" {
		ref.ID = id
	}
	return ref
}

func emojiAssetRef(text string, ref twitch.AssetRef) twitch.AssetRef {
	if ref.Kind == "" {
		ref.Kind = twitch.AssetKindEmoji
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

// emojiAssetRefWithID is emojiAssetRef for a bare cluster the caller has
// already classified: id is its emoji.AssetID, so it is not computed again.
func emojiAssetRefWithID(id string) twitch.AssetRef {
	return twitch.AssetRef{Kind: twitch.AssetKindEmoji, ID: id}
}

// Every badge carries twitch.AssetKindBadge, mirroring channel emotes.

func badgeAssetID(badge twitch.Badge) string {
	if badge.ID == "" {
		return badge.SetID
	}
	return badge.SetID + "/" + badge.ID
}

func badgeAssetRef(badge twitch.Badge) twitch.AssetRef {
	ref := badge.Ref
	if ref.Kind == "" {
		ref.Kind = twitch.AssetKindBadge
	}
	if ref.ID == "" {
		ref.ID = badgeAssetID(badge)
	}
	return ref
}

// avatarAssetRef names the author's avatar by user ID, else login, else the
// shown author label.
func avatarAssetRef(msg twitch.ChatMessage, author string) twitch.AssetRef {
	ref := twitch.AssetRef{
		Kind: twitch.AssetKindAvatar,
		ID:   msg.AuthorID,
		URL:  msg.AvatarURL,
	}
	if ref.ID == "" {
		ref.ID = msg.AuthorLogin
	}
	if ref.ID == "" {
		ref.ID = author
	}
	return ref
}
