package render

import (
	"cmp"
	"slices"

	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

// messageContent builds everything that follows the prefix: the optional
// reply and notice lead-ins, then the message body itself.
func messageContent(msg twitch.ChatMessage, opts Options, cells []clusterCell) []segmented {
	if msg.Deleted {
		return []segmented{{fragment: deletedFragment(opts)}}
	}

	var pieces []segmented
	for _, fragment := range replyFragments(msg, opts) {
		pieces = append(pieces, segmented{fragment: fragment})
	}
	for _, fragment := range noticeFragments(msg, opts) {
		pieces = append(pieces, segmented{fragment: fragment})
	}
	return append(pieces, bodyFragments(msg, opts, cells)...)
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
	reply := "reply to " + emptyFallback(msg.Reply.ParentAuthor, "unknown")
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
	var out []segmented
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

	emotes := make([]twitch.Emote, len(msg.Emotes))
	copy(emotes, msg.Emotes)
	slices.SortStableFunc(emotes, func(a, b twitch.Emote) int {
		if a.Start != b.Start {
			return cmp.Compare(a.Start, b.Start)
		}
		return cmp.Compare(a.End, b.End)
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
			token = emptyFallback(emote.Name, ":"+emote.ID+":")
		}
		pieces = append(pieces, segmented{fragment: emoteFragment(token, emoteAssetRef(emote), opts)})
		cursor = end + 1
	}
	if cursor < len(textRunes) {
		pieces = append(pieces, splitSegmented(string(textRunes[cursor:]), nil, opts)...)
	}
	return coalesceSegmented(pieces)
}

// splitTextFragments scans plain text for mentions and emoji, and keeps the
// rest as text. Callers that already hold the clusters use splitSegmented.
func splitTextFragments(text string, opts Options) []Fragment {
	pieces := splitSegmented(text, nil, opts)
	if len(pieces) == 0 {
		return nil
	}
	out := make([]Fragment, len(pieces))
	for i, piece := range pieces {
		out[i] = piece.fragment
	}
	return out
}

// splitSegmented scans plain text for mentions and emoji. cells is the
// segmentation of text; nil means this call segments it. Each piece keeps
// the clusters it was cut from so wrapping does not segment them again.
// A text run, a mention and an emoji are contiguous spans of text, sliced
// out of it rather than copied. Each cluster is classified as emoji once,
// and that asset ID goes straight into the fragment.
func splitSegmented(text string, cells []clusterCell, opts Options) []segmented {
	if text == "" {
		return nil
	}
	if len(cells) == 0 {
		cells = segmentInto(text, nil)
	}

	var pieces []segmented
	runStart := 0 // byte where the text not yet emitted begins
	runCell := 0  // cells[runCell] is the cluster at runStart
	prevPart := false
	for i := 0; i < len(cells); {
		cell := cells[i]
		cluster := cell.cluster(text)
		// A mention starts at a word boundary: "@" directly after a login
		// character is part of something else, like an email address.
		if cluster == "@" && !prevPart {
			if stop := mentionCellsEnd(text, cells, i+1); stop > i+1 {
				end := cells[stop-1].end()
				pieces = appendPlain(pieces, text[runStart:int(cell.offset)], cells[runCell:i], opts)
				mention := mentionFragment(text[int(cell.offset):end], opts)
				pieces = append(pieces, segmented{fragment: mention, cells: cells[i:stop]})
				runStart, runCell, prevPart = end, stop, true
				i = stop
				continue
			}
		}
		prevPart = isMentionPart(cluster)
		if id, ok := emoji.AssetID(cluster); ok {
			end := cell.end()
			pieces = appendPlain(pieces, text[runStart:int(cell.offset)], cells[runCell:i], opts)
			emojiPiece := emojiFragment(cluster, emojiAssetRefWithID(id), opts)
			pieces = append(pieces, segmented{fragment: emojiPiece, cells: cells[i : i+1]})
			runStart, runCell = end, i+1
		}
		i++
	}
	pieces = appendPlain(pieces, text[runStart:], cells[runCell:], opts)
	return coalesceSegmented(pieces)
}

// mentionCellsEnd is the index after the login clusters that start at from.
// from itself is returned when the cluster there cannot be part of a login.
func mentionCellsEnd(text string, cells []clusterCell, from int) int {
	for from < len(cells) && isMentionPart(cells[from].cluster(text)) {
		from++
	}
	return from
}

// appendPlain adds text as an ordinary body piece, unless it is empty.
// cells covers that span; an empty slice leaves wrapping to segment it.
func appendPlain(pieces []segmented, text string, cells []clusterCell, opts Options) []segmented {
	if text == "" {
		return pieces
	}
	if len(cells) == 0 {
		cells = nil
	}
	return append(pieces, segmented{
		fragment: Fragment{
			Kind:  FragmentText,
			Text:  text,
			Style: opts.styles.text,
		},
		cells: cells,
	})
}

// coalesceSegmented merges neighboring pieces that would render identically,
// by the same rule Row.Append uses. A joined string is not a substring of
// either side, so the merged piece drops its clusters and wrapping segments
// the join. A slice that Append would not change is returned as-is.
func coalesceSegmented(in []segmented) []segmented {
	if !segmentedNeedsCoalesce(in) {
		return in
	}
	out := make([]segmented, 0, len(in))
	for _, piece := range in {
		if piece.fragment.Text == "" {
			continue
		}
		last := len(out) - 1
		if last >= 0 && out[last].fragment.MergesWith(piece.fragment) {
			joined := out[last].fragment
			joined.Text += piece.fragment.Text
			out[last] = segmented{fragment: joined}
			continue
		}
		out = append(out, piece)
	}
	return out
}

func segmentedNeedsCoalesce(in []segmented) bool {
	last := -1
	for i := range in {
		if in[i].fragment.Text == "" {
			return true
		}
		if last >= 0 && in[last].fragment.MergesWith(in[i].fragment) {
			return true
		}
		last = i
	}
	return false
}

// mentionFragment highlights an "@login" found in plain text.
func mentionFragment(text string, opts Options) Fragment {
	return Fragment{
		Kind:  FragmentMention,
		Text:  text,
		Style: opts.styles.mention,
	}
}
