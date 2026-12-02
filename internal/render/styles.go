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

// newStyleSheet resolves the fixed fragment styles. Highlighted emotes use
// EmoteChip and EmoteOnChip. Emoji use EmojiChip and EmojiOnChip, a different
// wash, so the two stay distinguishable. Notices, bits, and the first-message
// mark use WarningText and SuccessText. With the chip off, emote text uses
// SuccessText. Mentions, actions, and text badges use AccentText. The washes
// are not a contrast check. The avatar's text takes the palette background,
// which has no token.
func newStyleSheet(t theme.Tokens, p theme.Palette, highlight bool) styleSheet {
	emote := FragmentStyle{Foreground: t.SuccessText, Bold: true}
	emoji := FragmentStyle{Foreground: t.Text}
	if highlight {
		emote.Foreground = t.EmoteOnChip
		emote.Background = t.EmoteChip
		emoji.Foreground = t.EmojiOnChip
		emoji.Background = t.EmojiChip
	}
	aside := FragmentStyle{Foreground: t.MutedText, Italic: true}
	return styleSheet{
		text:         FragmentStyle{Foreground: t.Text},
		mention:      FragmentStyle{Foreground: t.AccentText, Bold: true},
		emote:        emote,
		emoji:        emoji,
		notice:       FragmentStyle{Foreground: t.WarningText, Bold: true},
		bits:         FragmentStyle{Foreground: t.WarningText, Bold: true},
		firstMessage: FragmentStyle{Foreground: t.SuccessText, Bold: true},
		deleted:      FragmentStyle{Foreground: t.MutedText, Italic: true, Strikethrough: true},
		reply:        aside,
		meta:         aside,
		timestamp:    FragmentStyle{Foreground: t.MutedText},
		action:       FragmentStyle{Foreground: t.AccentText, Bold: true},
		separator:    FragmentStyle{Foreground: t.Text},
		badge:        FragmentStyle{Foreground: t.AccentText, Bold: true},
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
