package render

import (
	"github.com/worxbend/twi/internal/emoji"
	"github.com/worxbend/twi/internal/twitch"
)

// splitSegmented scans plain text for mentions, emote names and emoji.
// cells is the segmentation of text; nil means this call segments it. Each
// piece keeps the clusters it was cut from so wrapping does not segment them
// again. A text run, a mention, an emote and an emoji are contiguous spans of
// text, sliced out of it rather than copied. Each cluster is classified as
// emoji once, and that asset ID goes straight into the fragment. An emote is
// a whole space-separated word that Options.Emotes names.
func splitSegmented(text string, cells []clusterCell, opts Options) []segmented {
	if text == "" {
		return nil
	}
	if len(cells) == 0 {
		cells = segmentInto(text, nil)
	}

	s := bodySplitter{text: text, cells: cells, opts: opts}
	var links []linkSpan
	if !opts.DisableHyperlinks {
		links = findHyperlinks(text)
	}
	linkIdx := 0
	prevPart := false
	for i := 0; i < len(cells); {
		cell := cells[i]
		for linkIdx < len(links) && links[linkIdx].end <= int(cell.offset) {
			linkIdx++
		}
		if linkIdx < len(links) && int(cell.offset) == links[linkIdx].start {
			if stop := linkCellsEnd(cells, i, links[linkIdx].end); stop > i {
				s.cut(i, stop, linkFragment(text[links[linkIdx].start:links[linkIdx].end], links[linkIdx].url, opts))
				prevPart, i = true, stop
				linkIdx++
				continue
			}
		}
		cluster := cell.cluster(text)
		// A mention starts at a word boundary: "@" directly after a login
		// character is part of something else, like an email address.
		if cluster == "@" && !prevPart {
			if stop := mentionCellsEnd(text, cells, i+1); stop > i+1 {
				s.cut(i, stop, mentionFragment(text[int(cell.offset):cells[stop-1].end()], opts))
				prevPart, i = true, stop
				continue
			}
		}
		if stop, ref, ok := emoteWordAt(text, cells, i, opts.Emotes); ok {
			s.cut(i, stop, emoteFragment(text[int(cell.offset):cells[stop-1].end()], ref, opts))
			prevPart, i = false, stop
			continue
		}
		prevPart = isMentionPart(cluster)
		if id, ok := emoji.AssetID(cluster); ok {
			s.cut(i, i+1, emojiFragment(cluster, emojiAssetRefWithID(id), opts))
		}
		i++
	}
	return s.finish()
}

// linkCellsEnd returns the cluster index after the span ending at byte offset
// endByte, or from when endByte does not align with a grapheme cluster end.
func linkCellsEnd(cells []clusterCell, from, endByte int) int {
	stop := from
	for stop < len(cells) && int(cells[stop].offset) < endByte {
		stop++
	}
	if stop > from && cells[stop-1].end() == endByte {
		return stop
	}
	return from
}

// bodySplitter is splitSegmented's work in progress: the pieces cut so far
// and where the plain text not yet emitted begins.
type bodySplitter struct {
	text     string
	cells    []clusterCell
	opts     Options
	pieces   []segmented
	runStart int // byte where the text not yet emitted begins
	runCell  int // cells[runCell] is the cluster at runStart
}

// cut emits the plain text before cells[from], then fragment over the
// clusters cells[from:stop], and moves the plain run past them.
func (s *bodySplitter) cut(from, stop int, fragment Fragment) {
	if s.pieces == nil {
		s.pieces = make([]segmented, 0, min(len(s.cells), 16))
	}
	s.pieces = appendPlain(s.pieces, s.text[s.runStart:int(s.cells[from].offset)], s.cells[s.runCell:from], s.opts)
	s.pieces = append(s.pieces, segmented{fragment: fragment, cells: s.cells[from:stop]})
	s.runStart, s.runCell = s.cells[stop-1].end(), stop
}

// finish emits the trailing plain text. Text with nothing cut out of it is
// one plain piece.
func (s *bodySplitter) finish() []segmented {
	if s.pieces == nil {
		return []segmented{{
			fragment: Fragment{
				Kind:  FragmentText,
				Text:  s.text,
				Style: s.opts.styles.text,
			},
			cells: s.cells,
		}}
	}
	s.pieces = appendPlain(s.pieces, s.text[s.runStart:], s.cells[s.runCell:], s.opts)
	return coalesceSegmented(s.pieces)
}

// emoteWordAt reports the emote that names the word starting at cells[i]:
// the index after its last cluster and its asset reference. Only a whole
// word matches, one that starts the text or follows a space and runs to a
// space or the end, so "Kappa" matches and "Kappas" does not.
func emoteWordAt(text string, cells []clusterCell, i int, names *EmoteNames) (int, twitch.AssetRef, bool) {
	if names == nil || cells[i].isSpace() || (i > 0 && !cells[i-1].isSpace()) {
		return 0, twitch.AssetRef{}, false
	}
	stop := i + 1
	for stop < len(cells) && !cells[stop].isSpace() {
		stop++
	}
	ref, ok := names.lookup(text[int(cells[i].offset):cells[stop-1].end()])
	return stop, ref, ok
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
