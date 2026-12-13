package render

import "github.com/worxbend/twi/internal/emoji"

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
				if pieces == nil {
					pieces = make([]segmented, 0, min(len(cells), 16))
				}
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
			if pieces == nil {
				pieces = make([]segmented, 0, min(len(cells), 16))
			}
			end := cell.end()
			pieces = appendPlain(pieces, text[runStart:int(cell.offset)], cells[runCell:i], opts)
			emojiPiece := emojiFragment(cluster, emojiAssetRefWithID(id), opts)
			pieces = append(pieces, segmented{fragment: emojiPiece, cells: cells[i : i+1]})
			runStart, runCell = end, i+1
		}
		i++
	}
	if pieces == nil {
		return []segmented{{
			fragment: Fragment{
				Kind:  FragmentText,
				Text:  text,
				Style: opts.styles.text,
			},
			cells: cells,
		}}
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
