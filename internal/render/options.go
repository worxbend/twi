package render

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
)

// Options controls message rendering and wrapping.
type Options struct {
	Settings
	MessageContext
}

// Settings are the inputs to Rows that hold for a whole chat pane rather than
// for one message. A change to any of them changes how every message renders,
// so a cache of rendered rows must be dropped whenever Settings differ.
type Settings struct {
	Width   int
	Palette theme.Palette
	Assets  AssetOptions
	Layout  display.LayoutMode
	Badges  display.BadgeMode
	// FullUsername renders "DisplayName (login)" when Twitch's display name
	// differs from the login by more than capitalization, so localized or
	// stylized display names stay traceable to a real account.
	FullUsername bool
	// HighlightEmotes draws emotes and emoji on a tinted background so they
	// separate visually from surrounding text.
	HighlightEmotes bool
}

// MessageContext is what Rows needs to know about one message that the
// message cannot say about itself.
type MessageContext struct {
	// ContinuesGroup marks a message as following another from the same
	// author. [display.LayoutGrouped] uses it to suppress the repeated
	// author header.
	ContinuesGroup bool
	// Meta is optional author context rendered beside the username.
	Meta AuthorMeta
}

// DefaultOptions returns renderer options using the default theme palette.
func DefaultOptions(width int) Options {
	return Options{Settings: Settings{
		Width:   width,
		Palette: theme.DefaultPalette(),
	}}
}

func (o Options) layout() display.LayoutMode {
	return display.NormalizeLayoutMode(string(o.Layout))
}

func (o Options) badgeMode() display.BadgeMode {
	return display.NormalizeBadgeMode(string(o.Badges))
}

// emoteHighlightBlend is how far the emote/emoji chip background is pulled
// from the message surface toward the accent color. It is deliberately small:
// the chip must read as a raised surface behind the token, not as a block of
// solid color that overwhelms the text drawn on it.
const emoteHighlightBlend = 0.22

// emoteHighlight returns the background for emote tokens, or "" when
// highlighting is off. Blending from the theme's own surface keeps the chip
// legible in every preset instead of hard-coding a color that only works on
// dark themes.
func (o Options) emoteHighlight() string {
	if !o.HighlightEmotes {
		return ""
	}
	return theme.Mix(o.Palette.Surface, o.Palette.Accent, emoteHighlightBlend)
}

// emojiHighlight mirrors emoteHighlight for emoji, tinted toward the warning
// hue so emoji and channel emotes stay distinguishable from each other.
func (o Options) emojiHighlight() string {
	if !o.HighlightEmotes {
		return ""
	}
	return theme.Mix(o.Palette.Surface, o.Palette.Warning, emoteHighlightBlend)
}

// AssetOptions controls fixed placeholder widths for the text fallbacks
// (avatars, badges, emotes, and emoji always render as text).
type AssetOptions struct {
	ShowAvatars      bool
	AvatarWidthCells int
	BadgeWidthCells  int
	EmoteWidthCells  int
	EmojiWidthCells  int
}

// FallbackAssetOptions returns visually intentional text fallbacks that
// reserve stable widths for future avatar, badge, emote, and emoji images.
func FallbackAssetOptions() AssetOptions {
	return AssetOptions{
		ShowAvatars:      true,
		AvatarWidthCells: 5,
		BadgeWidthCells:  6,
		EmoteWidthCells:  6,
		EmojiWidthCells:  2,
	}
}

func (o AssetOptions) withFallbackWidths() AssetOptions {
	defaults := FallbackAssetOptions()
	if o.AvatarWidthCells <= 0 {
		o.AvatarWidthCells = defaults.AvatarWidthCells
	}
	if o.BadgeWidthCells < 0 {
		o.BadgeWidthCells = 0
	}
	if o.EmoteWidthCells < 0 {
		o.EmoteWidthCells = 0
	}
	if o.EmojiWidthCells < 0 {
		o.EmojiWidthCells = 0
	}
	return o
}

// normalized fills in what Rows needs but a caller may leave unset: a width
// clamped to the renderable range, the default palette, and fallback asset
// widths.
func (o Options) normalized() Options {
	if o.Width <= 0 {
		o.Width = defaultWidth
	}
	if o.Width < minimumRenderWidth {
		o.Width = minimumRenderWidth
	}
	if o.Palette == (theme.Palette{}) {
		o.Palette = theme.DefaultPalette()
	}
	o.Assets = o.Assets.withFallbackWidths()
	return o
}
