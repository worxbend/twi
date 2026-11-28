package assets

import "github.com/worxbend/twi/internal/twitch"

// Asset kind identifiers used to tag twitch.AssetRef.Kind across chat
// message fragments (avatars, badges, emotes, emoji).
const (
	KindAvatar      = twitch.AssetKindAvatar
	KindBadge       = twitch.AssetKindBadge
	KindTwitchEmote = twitch.AssetKindTwitchEmote
	KindEmoji       = twitch.AssetKindEmoji
)
