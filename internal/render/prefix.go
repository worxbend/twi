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
	foreground := opts.Palette.Foreground
	muted := opts.Palette.Muted
	accent := opts.Palette.Accent

	author := displayAuthor(msg)
	decorations := chooseDecorations(msg, opts, author)
	// The avatar chip and the username fragment both color themselves by the
	// author's identity, so the hash-and-contrast-search in usernameColor is
	// computed once here and shared instead of running it twice per message.
	identityColor := usernameColor(msg, opts.Palette)

	var fragments []Fragment
	if decorations.avatar {
		fragments = append(fragments, avatarFallbackFragmentWithColor(msg, opts, author, identityColor))
	}
	if decorations.timestamp {
		fragments = append(fragments, Fragment{
			Kind: FragmentTimestamp,
			Text: timestampText(msg.Timestamp, opts.Meta.now()) + " ",
			Style: FragmentStyle{
				Foreground: muted,
			},
		})
	}
	if decorations.badges {
		fragments = append(fragments, badgeFragments(msg, opts)...)
	}
	if decorations.firstMessage {
		fragments = append(fragments, firstMessageFragment(opts))
	}
	if msg.Type == twitch.MessageTypeAction {
		fragments = append(fragments, Fragment{
			Kind: FragmentAction,
			Text: actionMark,
			Style: FragmentStyle{
				Foreground: accent,
				Bold:       true,
			},
		})
	}

	fragments = append(fragments, usernameFragmentWithColor(msg, opts, identityColor))

	separator := messageSeparator
	if msg.Type == twitch.MessageTypeAction {
		separator = actionSeparator
	}
	fragments = append(fragments, Fragment{
		Kind: FragmentText,
		Text: separator,
		Style: FragmentStyle{
			Foreground: foreground,
		},
	})
	return fragments
}

// firstMessageFragment marks a viewer's first-ever message in the channel
// before their name, where it reads as a property of the person rather than
// of what they said. Greeting a newcomer is one of the few things a streamer
// must do while it is still on screen, and Twitch's own tag is the only
// reliable source: a local roster cannot know about a viewer's first visit.
func firstMessageFragment(opts Options) Fragment {
	return Fragment{
		Kind: FragmentFirstMessage,
		Text: firstMessageMark,
		Style: FragmentStyle{
			Foreground: opts.Palette.Success,
			Bold:       true,
		},
	}
}
