package render

import (
	"cmp"
	"slices"

	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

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

// splitTextFragments scans plain text for mentions and emoji, and keeps the
// rest as text.
//
// It walks the grapheme clusters once and slices every piece out of text
// rather than copying it: a text run, a mention and an emoji are each a
// contiguous span of the input. Each cluster is classified as emoji at most
// once, and the classification's asset ID goes straight into the fragment.
func splitTextFragments(text string, opts Options) []Fragment {
	if text == "" {
		return nil
	}

	var fragments []Fragment
	runStart := 0     // where the text not yet emitted begins
	resume := 0       // clusters before this offset belong to an emitted mention
	prevPart := false // whether the previous cluster can be part of a login
	end := 0
	for cluster := range termtext.Clusters(text) {
		start := end
		end += len(cluster)
		if start < resume {
			continue
		}
		// A mention starts at a word boundary: "@" directly after a login
		// character is part of something else, like an email address.
		if cluster == "@" && !prevPart {
			if mentionStop := mentionEnd(text, end); mentionStop > end {
				fragments = appendPlainText(fragments, text[runStart:start], opts)
				fragments = append(fragments, mentionFragment(text[start:mentionStop], opts))
				runStart, resume, prevPart = mentionStop, mentionStop, true
				continue
			}
		}
		prevPart = isMentionPart(cluster)
		if id, ok := emoji.AssetID(cluster); ok {
			fragments = appendPlainText(fragments, text[runStart:start], opts)
			fragments = append(fragments, emojiFragment(cluster, emojiAssetRefWithID(id), opts))
			runStart = end
		}
	}
	fragments = appendPlainText(fragments, text[runStart:], opts)
	return coalesceAdjacent(fragments)
}

// appendPlainText adds text as an ordinary body fragment, unless it is empty.
func appendPlainText(fragments []Fragment, text string, opts Options) []Fragment {
	if text == "" {
		return fragments
	}
	return append(fragments, Fragment{
		Kind: FragmentText,
		Text: text,
		Style: FragmentStyle{
			Foreground: opts.Palette.Foreground,
		},
	})
}

// mentionFragment highlights an "@login" found in plain text.
func mentionFragment(text string, opts Options) Fragment {
	return Fragment{
		Kind: FragmentMention,
		Text: text,
		Style: FragmentStyle{
			Foreground: opts.Palette.Accent,
			Bold:       true,
		},
	}
}
