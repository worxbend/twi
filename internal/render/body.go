package render

import (
	"cmp"
	"slices"

	"github.com/worxbend/twi/internal/twitch"
)

// messageContent builds everything that follows the prefix: the optional
// reply and notice lead-ins, then the message body itself.
func messageContent(msg twitch.ChatMessage, opts Options, cells []clusterCell) []segmented {
	if msg.Deleted {
		return []segmented{{fragment: deletedFragment(opts)}}
	}

	reply, notice := replyFragments(msg, opts), noticeFragments(msg, opts)
	body := bodyFragments(msg, opts, cells)
	if len(reply) == 0 && len(notice) == 0 {
		return body
	}
	pieces := make([]segmented, 0, len(reply)+len(notice)+len(body))
	for _, fragment := range reply {
		pieces = append(pieces, segmented{fragment: fragment})
	}
	for _, fragment := range notice {
		pieces = append(pieces, segmented{fragment: fragment})
	}
	return append(pieces, body...)
}

// deletedFragment stands in for a message a moderator removed. The text is
// kept in place, struck through and muted, rather than erased: a reader who
// saw the original needs to know that what they read was taken down.
func deletedFragment(opts Options) Fragment {
	return Fragment{
		Kind:  FragmentDeleted,
		Text:  "[message deleted]",
		Style: opts.styles.deleted,
	}
}

// replyFragments renders the "reply to <author>: <quoted text>" lead-in that
// precedes a threaded reply, or nothing when the message is not a reply.
func replyFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	if msg.Reply == nil {
		return nil
	}
	reply := "reply to " + cmp.Or(msg.Reply.ParentAuthor, "unknown")
	if msg.Reply.ParentText != "" {
		reply += ": " + compactWhitespace(msg.Reply.ParentText)
	}
	return []Fragment{{
		Kind:  FragmentReply,
		Text:  reply + " ",
		Style: opts.styles.reply,
	}}
}

// noticeFragments marks server notices and twi's own status lines, so a line
// the client wrote is never mistaken for something a viewer said.
func noticeFragments(msg twitch.ChatMessage, opts Options) []Fragment {
	if msg.Type != twitch.MessageTypeNotice && msg.Type != twitch.MessageTypeSystem {
		return nil
	}
	return []Fragment{{
		Kind:  FragmentNotice,
		Text:  "[notice] ",
		Style: opts.styles.notice,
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
func bodyFragments(msg twitch.ChatMessage, opts Options, cells []clusterCell) []segmented {
	if len(msg.Fragments) > 0 {
		return normalizedFragments(msg.Fragments, opts)
	}
	if len(msg.Emotes) > 0 {
		return emoteFallbackFragments(msg, opts)
	}
	return splitSegmented(msg.Text, cells, opts)
}

func normalizedFragments(in []twitch.MessageFragment, opts Options) []segmented {
	out := make([]segmented, 0, len(in))
	for _, fragment := range in {
		text := fragment.Text
		if text == "" && fragment.Ref.ID != "" {
			text = ":" + fragment.Ref.ID + ":"
		}
		switch fragment.Type {
		case twitch.FragmentMention:
			out = append(out, segmented{fragment: Fragment{
				Kind:  FragmentMention,
				Text:  text,
				Style: opts.styles.mention,
				Ref:   fragment.Ref,
			}})
		case twitch.FragmentEmote:
			out = append(out, segmented{fragment: emoteFragment(text, emoteFragmentRef(fragment), opts)})
		case twitch.FragmentEmoji:
			out = append(out, segmented{fragment: emojiFragment(text, emojiAssetRef(text, fragment.Ref), opts)})
		case twitch.FragmentBits:
			out = append(out, segmented{fragment: Fragment{
				Kind:  FragmentText,
				Text:  text,
				Style: opts.styles.bits,
				Ref:   fragment.Ref,
			}})
		default:
			out = append(out, splitSegmented(text, nil, opts)...)
		}
	}
	return coalesceSegmented(out)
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
		Style:      opts.styles.emote,
		Ref:        ref,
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
		Style:      opts.styles.emoji,
		Ref:        ref,
	}
}

func emoteFallbackFragments(msg twitch.ChatMessage, opts Options) []segmented {
	textRunes := []rune(msg.Text)
	if len(textRunes) == 0 {
		return nil
	}

	emotes := slices.Clone(msg.Emotes)
	slices.SortStableFunc(emotes, func(a, b twitch.Emote) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})

	pieces := make([]segmented, 0, len(emotes)*2+1)
	cursor := 0
	for _, emote := range emotes {
		start := emote.Start
		end := emote.End
		if start < cursor || start < 0 || end < start || end >= len(textRunes) {
			continue
		}
		if cursor < start {
			pieces = append(pieces, splitSegmented(string(textRunes[cursor:start]), nil, opts)...)
		}
		token := string(textRunes[start : end+1])
		if token == "" {
			token = cmp.Or(emote.Name, ":"+emote.ID+":")
		}
		pieces = append(pieces, segmented{fragment: emoteFragment(token, emoteAssetRef(emote), opts)})
		cursor = end + 1
	}
	if cursor < len(textRunes) {
		pieces = append(pieces, splitSegmented(string(textRunes[cursor:]), nil, opts)...)
	}
	return coalesceSegmented(pieces)
}
