package render

import (
	"cmp"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	defaultWidth       = 80
	minimumRenderWidth = 8
)

// Rows renders a normalized Twitch chat message into width-bounded rows.
func Rows(msg twitch.ChatMessage, opts Options) []Row {
	opts = opts.normalized()

	if opts.layout() == LayoutGrouped {
		return groupedRows(msg, opts)
	}

	prefix := messagePrefix(msg, opts)
	content := messageContent(msg, opts)
	rows := wrap(prefix, content, opts.Width)
	if len(rows) == 0 {
		return []Row{{Fragments: prefix}}
	}
	return rows
}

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
	compact := opts.layout() == LayoutCompact
	d := prefixDecorations{
		// LayoutCompact trades every decoration for message text.
		timestamp:    !compact && opts.Width >= inlineMinWidthForTimestamp,
		badges:       !compact && opts.Width >= inlineMinWidthForBadges && len(msg.Badges) > 0 && opts.badgeMode() != BadgeModeOff,
		avatar:       !compact && opts.Assets.ShowAvatars && opts.Width >= inlineMinWidthForAvatar,
		firstMessage: msg.FirstMessage && !compact && opts.Width >= inlineMinWidthForFirstMessage,
	}

	for {
		if d.width(msg, opts)+textWidth(author) <= opts.Width {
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
	width := textWidth(messageSeparator)
	if msg.Type == twitch.MessageTypeAction {
		width = textWidth(actionMark) + textWidth(actionSeparator)
	}
	if d.firstMessage {
		width += textWidth(firstMessageMark)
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

// messageContent builds everything that follows the prefix: the optional
// reply and notice lead-ins, then the message body itself.
func messageContent(msg twitch.ChatMessage, opts Options) []Fragment {
	if msg.Deleted {
		return []Fragment{deletedFragment(opts)}
	}

	var fragments []Fragment
	fragments = append(fragments, replyFragments(msg, opts)...)
	fragments = append(fragments, noticeFragments(msg, opts)...)
	fragments = append(fragments, bodyFragments(msg, opts)...)
	return fragments
}

// deletedFragment stands in for a message a moderator removed. The text is
// kept in place, struck through and muted, rather than erased: a reader who
// saw the original needs to know that what they read was taken down.
func deletedFragment(opts Options) Fragment {
	return Fragment{
		Kind: FragmentDeleted,
		Text: "[message deleted]",
		Style: FragmentStyle{
			Foreground:    opts.Palette.Muted,
			Italic:        true,
			Strikethrough: true,
		},
	}
}

// replyFragments renders the "reply to <author>: <quoted text>" lead-in that
// precedes a threaded reply, or nothing when the message is not a reply.
func replyFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	if msg.Reply == nil {
		return nil
	}
	reply := "reply to " + emptyFallback(msg.Reply.ParentAuthor, "unknown")
	if msg.Reply.ParentText != "" {
		reply += ": " + compactWhitespace(msg.Reply.ParentText)
	}
	return []Fragment{{
		Kind: FragmentReply,
		Text: reply + " ",
		Style: FragmentStyle{
			Foreground: opts.Palette.Muted,
			Italic:     true,
		},
	}}
}

// noticeFragments marks server notices and twi's own status lines, so a line
// the client wrote is never mistaken for something a viewer said.
func noticeFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	if msg.Type != twitch.MessageTypeNotice && msg.Type != twitch.MessageTypeSystem {
		return nil
	}
	return []Fragment{{
		Kind: FragmentNotice,
		Text: "[notice] ",
		Style: FragmentStyle{
			Foreground: opts.Palette.Warning,
			Bold:       true,
		},
	}}
}

// bodyFragments renders what the author actually typed, from the richest
// description of it the message carries.
//
// Twitch describes a message's emotes in one of two ways depending on where it
// came from: the EventSub/Helix path hands over pre-split fragments, while the
// IRC path hands over the raw text plus index ranges naming which parts of it
// are emotes. Messages from neither path (twi's own status lines, for example)
// have only text, which is scanned for mentions and emoji.
func bodyFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	if len(msg.Fragments) > 0 {
		return normalizedFragments(msg.Fragments, opts)
	}
	if len(msg.Emotes) > 0 {
		return emoteFallbackFragments(msg, opts)
	}
	return splitTextFragments(msg.Text, opts)
}

func normalizedFragments(in []twitch.MessageFragment, opts Options) []Fragment {
	var out []Fragment
	for _, fragment := range in {
		text := fragment.Text
		if text == "" && fragment.Ref.ID != "" {
			text = ":" + fragment.Ref.ID + ":"
		}
		switch fragment.Type {
		case twitch.FragmentMention:
			out = append(out, Fragment{
				Kind: FragmentMention,
				Text: text,
				Style: FragmentStyle{
					Foreground: opts.Palette.Accent,
					Bold:       true,
				},
				Ref: fragment.Ref,
			})
		case twitch.FragmentEmote:
			out = append(out, emoteFragment(text, emoteFragmentRef(fragment), opts))
		case twitch.FragmentEmoji:
			out = append(out, emojiFragment(text, emojiAssetRef(text, fragment.Ref), opts))
		case twitch.FragmentBits:
			out = append(out, Fragment{
				Kind: FragmentText,
				Text: text,
				Style: FragmentStyle{
					Foreground: opts.Palette.Warning,
					Bold:       true,
				},
				Ref: fragment.Ref,
			})
		default:
			out = append(out, splitTextFragments(text, opts)...)
		}
	}
	return coalesceAdjacent(out)
}

// emoteFragment builds the text stand-in for one channel emote. Emotes are
// never drawn as images, so the token keeps its own text but reserves a fixed
// number of cells (Options.Assets.EmoteWidthCells): every emote then occupies
// the same width, which stops a row of emotes from reflowing the text around
// it. ref is the already-resolved asset reference for the emote; the two call
// sites resolve it differently (rich message fragments carry one, the legacy
// emote ranges do not) and hand in the result.
func emoteFragment(text string, ref twitch.AssetRef, opts Options) Fragment {
	return Fragment{
		Kind:       FragmentEmoteFallback,
		Text:       text,
		WidthCells: opts.Assets.EmoteWidthCells,
		Style: FragmentStyle{
			Foreground: opts.Palette.Success,
			Background: opts.emoteHighlight(),
			Bold:       true,
		},
		Ref: ref,
	}
}

// emojiFragment builds the stand-in for one emoji grapheme cluster. It mirrors
// emoteFragment but uses the emoji width and highlight, so emoji and channel
// emotes stay visually distinguishable. cluster is a single grapheme cluster
// (a flag or a skin-toned face is several codepoints but one cluster).
func emojiFragment(cluster string, ref twitch.AssetRef, opts Options) Fragment {
	return Fragment{
		Kind:       FragmentEmojiFallback,
		Text:       cluster,
		WidthCells: opts.Assets.EmojiWidthCells,
		Style: FragmentStyle{
			Foreground: opts.Palette.Foreground,
			Background: opts.emojiHighlight(),
		},
		Ref: ref,
	}
}

// emoteAssetKind is the AssetRef kind every channel emote carries, whether it
// arrived as a rich message fragment or as a legacy emote range.
const emoteAssetKind = "twitch_emote"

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

func emoteFallbackFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	textRunes := []rune(msg.Text)
	if len(textRunes) == 0 {
		return nil
	}

	emotes := make([]twitch.Emote, len(msg.Emotes))
	copy(emotes, msg.Emotes)
	slices.SortStableFunc(emotes, func(a, b twitch.Emote) int {
		if a.Start != b.Start {
			return cmp.Compare(a.Start, b.Start)
		}
		return cmp.Compare(a.End, b.End)
	})

	fragments := make([]Fragment, 0, len(emotes)*2+1)
	cursor := 0
	for _, emote := range emotes {
		start := emote.Start
		end := emote.End
		if start < cursor || start < 0 || end < start || end >= len(textRunes) {
			continue
		}
		if cursor < start {
			fragments = append(fragments, splitTextFragments(string(textRunes[cursor:start]), opts)...)
		}
		token := string(textRunes[start : end+1])
		if token == "" {
			token = emptyFallback(emote.Name, ":"+emote.ID+":")
		}
		fragments = append(fragments, emoteFragment(token, emoteAssetRef(emote), opts))
		cursor = end + 1
	}
	if cursor < len(textRunes) {
		fragments = append(fragments, splitTextFragments(string(textRunes[cursor:]), opts)...)
	}
	return coalesceAdjacent(fragments)
}

func splitTextFragments(text string, opts Options) []Fragment {
	if text == "" {
		return nil
	}

	var fragments []Fragment
	var textBuffer strings.Builder
	flushText := func() {
		if textBuffer.Len() == 0 {
			return
		}
		fragments = append(fragments, Fragment{
			Kind: FragmentText,
			Text: textBuffer.String(),
			Style: FragmentStyle{
				Foreground: opts.Palette.Foreground,
			},
		})
		textBuffer.Reset()
	}

	graphemes := graphemeStrings(text)
	for i := 0; i < len(graphemes); {
		cluster := graphemes[i]
		// A mention starts at a word boundary: "@" directly after a login
		// character is part of something else, like an email address.
		atBoundary := i == 0 || !isMentionPart(graphemes[i-1])
		if cluster == "@" && atBoundary && i+1 < len(graphemes) && isMentionPart(graphemes[i+1]) {
			flushText()
			start := i
			i += 2
			for i < len(graphemes) && isMentionPart(graphemes[i]) {
				i++
			}
			fragments = append(fragments, Fragment{
				Kind: FragmentMention,
				Text: strings.Join(graphemes[start:i], ""),
				Style: FragmentStyle{
					Foreground: opts.Palette.Accent,
					Bold:       true,
				},
			})
			continue
		}
		if emoji.IsCluster(cluster) {
			flushText()
			fragments = append(fragments, emojiFragment(cluster, emojiAssetRef(cluster, twitch.AssetRef{}), opts))
			i++
			continue
		}
		textBuffer.WriteString(cluster)
		i++
	}
	flushText()
	return coalesceAdjacent(fragments)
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
