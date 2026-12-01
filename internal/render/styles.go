package render

import (
	"sync/atomic"

	"github.com/worxbend/twi/internal/theme"
)

// styleSheet holds every fixed fragment style Rows draws, resolved once per
// theme from the design tokens. Styles that depend on the author (the
// username color, the avatar chip's fill) or on a badge set are completed
// where they are drawn.
type styleSheet struct {
	text         FragmentStyle
	mention      FragmentStyle
	emote        FragmentStyle
	emoji        FragmentStyle
	notice       FragmentStyle
	bits         FragmentStyle
	firstMessage FragmentStyle
	deleted      FragmentStyle
	reply        FragmentStyle
	meta         FragmentStyle
	timestamp    FragmentStyle
	action       FragmentStyle
	separator    FragmentStyle
	badge        FragmentStyle
	// avatar has no Background: the chip is filled with the author's
	// identity color.
	avatar FragmentStyle
}

// emoteHighlightBlend is how far the emote/emoji chip background is pulled
// from the message surface toward the accent color. It is deliberately small:
// the chip must read as a raised surface behind the token, not as a block of
// solid color that overwhelms the text drawn on it.
const emoteHighlightBlend = 0.22

// newStyleSheet resolves the fixed fragment styles. highlight tints emote and
// emoji chips: blending from the theme's own surface keeps the chip legible
// in every preset instead of hard-coding a color that only works on dark
// themes, and emoji lean toward the warning hue so they stay distinguishable
// from channel emotes. The avatar's text takes the palette background, which
// has no token.
func newStyleSheet(t theme.Tokens, p theme.Palette, highlight bool) styleSheet {
	emote := FragmentStyle{Foreground: t.Success, Bold: true}
	emoji := FragmentStyle{Foreground: t.Text}
	if highlight {
		emote.Background = theme.Mix(t.Surface, t.Accent, emoteHighlightBlend)
		emoji.Background = theme.Mix(t.Surface, t.Warning, emoteHighlightBlend)
	}
	aside := FragmentStyle{Foreground: t.MutedText, Italic: true}
	return styleSheet{
		text:         FragmentStyle{Foreground: t.Text},
		mention:      FragmentStyle{Foreground: t.Accent, Bold: true},
		emote:        emote,
		emoji:        emoji,
		notice:       FragmentStyle{Foreground: t.Warning, Bold: true},
		bits:         FragmentStyle{Foreground: t.Warning, Bold: true},
		firstMessage: FragmentStyle{Foreground: t.Success, Bold: true},
		deleted:      FragmentStyle{Foreground: t.MutedText, Italic: true, Strikethrough: true},
		reply:        aside,
		meta:         aside,
		timestamp:    FragmentStyle{Foreground: t.MutedText},
		action:       FragmentStyle{Foreground: t.Accent, Bold: true},
		separator:    FragmentStyle{Foreground: t.Text},
		badge:        FragmentStyle{Foreground: t.Accent, Bold: true},
		avatar:       FragmentStyle{Foreground: p.Background, Bold: true},
	}
}

// styleInputs are the Settings a styleSheet depends on, with Tokens as the
// caller supplied them (zero means derive them from the palette).
type styleInputs struct {
	tokens    theme.Tokens
	palette   theme.Palette
	highlight bool
}

// resolvedStyles is one theme's tokens and stylesheet.
type resolvedStyles struct {
	inputs styleInputs
	tokens theme.Tokens
	sheet  styleSheet
}

// lastStyles remembers the most recently resolved theme. Rows runs once per
// message, and a pane renders every message with the same Settings, so nearly
// every call reuses it; deriving tokens alone costs more allocations than
// rendering a short message. It is an atomic pointer because Rows may be
// called from several goroutines.
var lastStyles atomic.Pointer[resolvedStyles]

// resolveStyles returns the tokens and stylesheet for in, deriving the tokens
// with theme.For when the caller left them zero.
func resolveStyles(in styleInputs) *resolvedStyles {
	if cached := lastStyles.Load(); cached != nil && cached.inputs == in {
		return cached
	}
	tokens := in.tokens
	if tokens == (theme.Tokens{}) {
		tokens = theme.For(in.palette)
	}
	resolved := &resolvedStyles{
		inputs: in,
		tokens: tokens,
		sheet:  newStyleSheet(tokens, in.palette, in.highlight),
	}
	lastStyles.Store(resolved)
	return resolved
}
