package render

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// The fixed punctuation of a message prefix. These are the exact strings
// messagePrefix draws, and prefixDecorations.width measures them to budget the
// prefix, so the space reserved for the punctuation cannot drift from the
// punctuation that ends up on screen.
const (
	// firstMessageMark precedes the author's name on a viewer's first-ever
	// message in the channel.
	firstMessageMark = "✦ "
	// messageSeparator sits between the author's name and what they said.
	messageSeparator = ": "
	// actionSeparator replaces messageSeparator for a /me action, where the
	// name reads as the subject of a sentence rather than as a label.
	actionSeparator = " "
	// actionMark precedes the author's name on a /me action.
	actionMark = "* "
)

// prefixDecorations records which of the optional parts of a message prefix
// -- the avatar, the timestamp, the badges, the first-message mark -- are
// being drawn for one message.
type prefixDecorations struct {
	avatar       bool
	timestamp    bool
	badges       bool
	firstMessage bool
}

// chooseDecorations decides which decorations a message's prefix can afford.
//
// It starts from what the layout and the message allow, then drops
// decorations until the prefix plus the author's name fits the available
// width. The drop order is deliberate: badges go first because they are the
// widest and the most redundant (a moderator is usually recognisable by name
// to the person reading), then the avatar, then the timestamp, which is the
// one people scan for. If nothing is left to drop, the prefix is allowed to
// overflow rather than losing the author's name.
func chooseDecorations(msg twitch.ChatMessage, opts Options, author string) prefixDecorations {
	compact := opts.layout() == display.LayoutCompact
	d := prefixDecorations{
		// display.LayoutCompact trades every decoration for message text.
		timestamp:    !compact && opts.Width >= inlineMinWidthForTimestamp,
		badges:       !compact && opts.Width >= inlineMinWidthForBadges && len(msg.Badges) > 0 && opts.badgeMode() != display.BadgeModeOff,
		avatar:       !compact && opts.Assets.ShowAvatars && opts.Width >= inlineMinWidthForAvatar,
		firstMessage: msg.FirstMessage && !compact && opts.Width >= inlineMinWidthForFirstMessage,
	}

	for {
		if d.width(msg, opts)+termtext.Width(author) <= opts.Width {
			return d
		}
		switch {
		case d.badges:
			d.badges = false
		case d.avatar:
			d.avatar = false
		case d.timestamp:
			d.timestamp = false
		default:
			// Nothing left to give up; the name matters more than the fit.
			return d
		}
	}
}

// width is the number of cells the decorations and the fixed punctuation of
// the prefix occupy, excluding the author's name.
func (d prefixDecorations) width(msg twitch.ChatMessage, opts Options) int {
	width := termtext.Width(messageSeparator)
	if msg.Type == twitch.MessageTypeAction {
		width = termtext.Width(actionMark) + termtext.Width(actionSeparator)
	}
	if d.firstMessage {
		width += termtext.Width(firstMessageMark)
	}
	if d.timestamp {
		width += timestampWidth
	}
	if d.badges {
		width += badgeSetWidth(msg.Badges, opts)
	}
	if d.avatar {
		width += opts.Assets.AvatarWidthCells
	}
	return width
}

func messagePrefix(msg twitch.ChatMessage, opts Options) []Fragment {
	author := displayAuthor(msg)
	decorations := chooseDecorations(msg, opts, author)
	if opts.ContinuesGroup && opts.layout() == display.LayoutInline {
		return continuationPrefix(msg, opts, decorations)
	}
	// The avatar chip and the username fragment both color themselves by the
	// author's identity, so the hash-and-contrast-search in usernameColor is
	// computed once here and shared instead of running it twice per message.
	identityColor := usernameColor(msg, opts.Palette)

	fragments := make([]Fragment, 0, 4+len(msg.Badges))
	if decorations.avatar {
		fragments = append(fragments, avatarFallbackFragment(msg, opts, author, identityColor))
	}
	if decorations.timestamp {
		fragments = append(fragments, timestampFragment(msg, opts))
	}
	if decorations.badges {
		fragments = append(fragments, badgeFragments(msg, opts)...)
	}
	if decorations.firstMessage {
		fragments = append(fragments, firstMessageFragment(opts))
	}
	if msg.Type == twitch.MessageTypeAction {
		fragments = append(fragments, Fragment{
			Kind:  FragmentAction,
			Text:  actionMark,
			Style: opts.styles.action,
		})
	}

	fragments = append(fragments, usernameFragment(msg, opts, identityColor))

	separator := messageSeparator
	if msg.Type == twitch.MessageTypeAction {
		separator = actionSeparator
	}
	fragments = append(fragments, Fragment{
		Kind:  FragmentText,
		Text:  separator,
		Style: opts.styles.separator,
	})
	return fragments
}

// continuationPrefix is the inline prefix of a message that continues its
// author's group: the author's avatar column left blank, then the clock.
// The name, badges and first-message mark were drawn on the group's first
// message, so the text starts at the same column on every continuation
// row. An action keeps its mark, so it still reads as one.
func continuationPrefix(msg twitch.ChatMessage, opts Options, decorations prefixDecorations) []Fragment {
	fragments := make([]Fragment, 0, 3)
	if decorations.avatar {
		fragments = append(fragments, Fragment{Kind: FragmentAvatar, Text: " ", WidthCells: opts.Assets.AvatarWidthCells})
	}
	if decorations.timestamp {
		fragments = append(fragments, timestampFragment(msg, opts))
	}
	if msg.Type == twitch.MessageTypeAction {
		fragments = append(fragments, Fragment{Kind: FragmentAction, Text: actionMark, Style: opts.styles.action})
	}
	return fragments
}

// timestampFragment is the inline clock, right-aligned in the width of a
// clock time ("15:04 ") whatever it draws: "now" and "4m" end where an older
// message's clock does, so the name and the text keep their columns, and the
// minute a relative age turns into a clock time never moves a row's words.
func timestampFragment(msg twitch.ChatMessage, opts Options) Fragment {
	label := stampLabelOf(msg.Timestamp, opts.Meta.Now)
	pad := clockPad[:min(max(timestampWidth-1-label.width(), 0), len(clockPad))]
	return Fragment{
		Kind:  FragmentTimestamp,
		Text:  pad + label.String() + " ",
		Style: opts.styles.timestamp,
	}
}

// clockPad is the most padding a clock label needs: a clock time's width.
const clockPad = "     "

// firstMessageFragment marks a viewer's first-ever message in the channel
// before their name, where it reads as a property of the person rather than
// of what they said. Greeting a newcomer is one of the few things a streamer
// must do while it is still on screen, and Twitch's own tag is the only
// reliable source: a local roster cannot know about a viewer's first visit.
func firstMessageFragment(opts Options) Fragment {
	return Fragment{
		Kind:  FragmentFirstMessage,
		Text:  firstMessageMark,
		Style: opts.styles.firstMessage,
	}
}
