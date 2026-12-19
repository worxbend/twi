package render

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
)

// Options controls message rendering and wrapping.
type Options struct {
	Settings
	MessageContext
	// styles is the resolved stylesheet; normalized fills it in, so every
	// builder below Rows can rely on it.
	styles *styleSheet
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
	// HighlightEmotes draws emotes on EmoteChip so they separate from
	// surrounding text. The wash is not a contrast check; EmoteOnChip is.
	// Emoji never get a chip: a pictograph on a wash reads as a blank box
	// where the font has no glyph for it.
	HighlightEmotes bool
	// DisableHyperlinks turns off OSC 8 hyperlink wrapping for http/https
	// URLs. Zero (false) emits OSC 8 links by default; true leaves URLs as
	// plain styled text for terminals or recorders that mishandle OSC 8.
	DisableHyperlinks bool
	// Emotes names the emotes a word of plain text is drawn as. Nil draws
	// only the emotes a message tags itself.
	Emotes *EmoteNames
	// Tokens are the design tokens fragments are styled from. Zero means
	// theme.For(Palette).
	Tokens theme.Tokens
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
	return Options{
		Width:   width,
		Palette: theme.DefaultPalette(),
	}
}

func (o Options) layout() display.LayoutMode {
	return display.NormalizeLayoutMode(string(o.Layout))
}

func (o Options) badgeMode() display.BadgeMode {
	return display.NormalizeBadgeMode(string(o.Badges))
}

// AssetOptions controls fixed placeholder widths for the text fallbacks
// (avatars, badges, emotes, and emoji always render as text). A zero emote
// or emoji width draws the text at its own width.
type AssetOptions struct {
	ShowAvatars      bool
	AvatarWidthCells int
	BadgeWidthCells  int
	EmoteWidthCells  int
	EmojiWidthCells  int
}

// FallbackAssetOptions returns the text fallbacks Rows draws: fixed-width
// avatar and emoji cells, and emotes at their name's own width, so a run of
// repeated emotes keeps single-space gaps.
func FallbackAssetOptions() AssetOptions {
	return AssetOptions{
		ShowAvatars:      true,
		AvatarWidthCells: 5,
		BadgeWidthCells:  6,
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
// clamped to the renderable range, the default palette, fallback asset
// widths, the design tokens and the stylesheet resolved from them.
func (o Options) normalized() Options {
	o = o.measured()
	if o.Palette == (theme.Palette{}) {
		o.Palette = theme.DefaultPalette()
	}
	resolved := resolveStyles(styleInputs{tokens: o.Tokens, palette: o.Palette, highlight: o.HighlightEmotes})
	o.Tokens = resolved.tokens
	o.styles = &resolved.sheet
	return o
}

// measured is o with the width and asset widths Rows lays out with, the
// part of normalized that row counting needs. It resolves no styles.
func (o Options) measured() Options {
	if o.Width <= 0 {
		o.Width = defaultWidth
	}
	o.Width = max(o.Width, MinimumWidth)
	o.Assets = o.Assets.withFallbackWidths()
	return o
}
