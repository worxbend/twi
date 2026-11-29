package render

import (
	"iter"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

// wrap lays a message out across as many rows of width cells as it needs.
//
// The prefix (timestamp, badges, name) is placed first and its width becomes
// the indent for every continuation row, so a wrapped message forms a block
// under its author instead of running back to the left margin. A prefix that
// is already as wide as the terminal would leave no room for text, so the
// indent falls back to half the width.
func wrap(prefix, content []Fragment, width int) []Row {
	if width <= 0 {
		return nil
	}

	prefixWidth := fragmentsWidth(prefix)
	indentWidth := prefixWidth
	if indentWidth >= width {
		indentWidth = width / 2
	}

	b := rowBuilder{rows: make([]Row, 0, 2), width: width}
	b.place(prefix)
	b.indentWidth = indentWidth
	b.place(content)
	// Nothing is appended after content, so the trailing row is emitted
	// as-is.
	return append(b.rows, b.current)
}

// rowBuilder is the wrapper's work in progress: the rows finished so far, the
// row still being filled, and how many cells that row has used. place lays
// down one run of fragments; wrap calls it for the prefix (no indent) and then
// for the content (indented continuation rows).
//
// Text placed cluster by cluster is not appended one cluster at a time.
// Clusters placed in a row from one fragment are a contiguous span of its
// text, so the builder only tracks that span (run) and appends it as one
// fragment, sliced from the source text, on a row break or when the fragment
// ends. Row.Append would otherwise grow the row's last string once per
// cluster.
type rowBuilder struct {
	rows        []Row
	current     Row
	used        int
	width       int
	indentWidth int
	indent      string        // indentWidth spaces, built on the first continuation row
	cells       []clusterCell // wrapChunks' buffer, kept for the next fragment

	run      Fragment // the fragment being placed by text, WidthCells cleared
	runStart int      // run.Text[runStart:runEnd] is placed but not yet appended
	runEnd   int
}

// place puts fragments onto the row being built, breaking to a new row
// whenever the next piece would overflow width.
//
// Fragments that must stay whole (see Fragment.Atomic) and fragments with a
// reserved width are placed as units; anything else is broken between words,
// and then between grapheme clusters if a single word is wider than the row.
func (b *rowBuilder) place(fragments []Fragment) {
	for _, fragment := range fragments {
		if (fragment.WidthCells > 0 || fragment.Atomic()) && b.placeWhole(fragment) {
			continue
		}
		b.placeText(fragment)
	}
}

// placeWhole places a fragment as one unit and reports whether it is done
// with: placed, or skipped because it occupies no cells. A fragment wider
// than any row is left for placeText to break apart.
func (b *rowBuilder) placeWhole(fragment Fragment) bool {
	fragmentWidth := fragment.Width()
	if fragmentWidth == 0 {
		return true
	}
	if b.used+fragmentWidth > b.width && b.used > b.indentWidth {
		b.breakToContinuation()
	}
	if b.indentIsTheObstacle(fragmentWidth) && fragmentWidth <= b.width {
		// The fragment cannot fit beside the indent but would fit on
		// a full-width row, so give up the indent.
		//
		// The row being abandoned must be emitted first if it holds
		// anything real. On the content pass, indentWidth is exactly
		// the prefix width, so `used == indentWidth` is also true on
		// the very first row -- where `current` holds the timestamp,
		// badges and author name. Discarding it unconditionally
		// dropped the whole prefix whenever a message opened with a
		// long mention or emote, leaving an unattributed line in
		// chat at ordinary terminal widths.
		b.dropIndent()
	}
	if b.used+fragmentWidth <= b.width {
		b.current.Append(fragment)
		b.used += fragmentWidth
		return true
	}
	return false
}

// placeText places a fragment's text a word at a time.
//
// Prefer a break between words. Chat is prose, and breaking mid-word
// makes it materially harder to read at the speed a busy channel
// moves. A word wider than the line still falls through to
// cluster-by-cluster wrapping below, so nothing becomes unrenderable.
func (b *rowBuilder) placeText(fragment Fragment) {
	b.run = fragment
	b.run.WidthCells = 0
	b.runStart, b.runEnd = 0, 0
	for chunk := range wrapChunks(fragment.Text, b.cells) {
		b.cells = chunk.cells[:0]
		fitsBesideIndent := chunk.width > 0 && chunk.width <= b.width-b.indentWidth
		overflowsRow := b.used+chunk.width > b.width && b.used > b.indentWidth
		if fitsBesideIndent && overflowsRow && chunk.hasWord {
			b.breakToContinuation()
		}
		for _, cell := range chunk.cells {
			b.placeCluster(cell)
		}
	}
	b.flushRun()
}

// placeCluster places text one grapheme cluster at a time, keeping the
// styling of the fragment it came from. This is the last resort of the
// wrapper: a word too wide for the row, or an explicit newline inside a
// fragment, is handled here. Working in grapheme clusters rather than bytes or
// runes is what keeps an emoji or an accented letter from being cut in half.
func (b *rowBuilder) placeCluster(cell clusterCell) {
	if cell.text == "\n" {
		b.breakToContinuation()
		return
	}
	if b.used+cell.width > b.width && b.used > b.indentWidth {
		b.breakToContinuation()
		if cell.space {
			return
		}
	}
	if b.indentIsTheObstacle(cell.width) {
		// The cluster does not fit beside the indent, so give up the
		// indent and let it start a full-width row. The row being
		// abandoned is emitted only when it holds real fragments; an
		// indent-only row is padding, not content.
		b.dropIndent()
	}
	if cell.offset != b.runEnd {
		b.flushRun()
		b.runStart = cell.offset
	}
	b.runEnd = cell.offset + len(cell.text)
	b.used += cell.width
}

// flushRun appends the placed but not yet appended span of the current text
// fragment to the row being built.
func (b *rowBuilder) flushRun() {
	if b.runStart == b.runEnd {
		return
	}
	fragment := b.run
	fragment.Text = b.run.Text[b.runStart:b.runEnd]
	b.current.Append(fragment)
	b.runStart = b.runEnd
}

// breakToContinuation ends the row being built and opens the next one. The
// finished row is queued for emission, and the new row starts with
// indentWidth cells of padding so wrapped text lines up under the first row's
// message text instead of under its timestamp and name. An indentWidth of zero
// starts a plain full-width row.
func (b *rowBuilder) breakToContinuation() {
	b.flushRun()
	b.rows = append(b.rows, b.current)
	b.current = b.continuationRow()
	b.used = b.indentWidth
}

// dropIndent abandons the row being built, which holds nothing but its indent
// so far, and starts a full-width row instead. The abandoned row is emitted
// only when it holds real fragments.
func (b *rowBuilder) dropIndent() {
	b.flushRun()
	if rowHasContent(b.current) {
		b.rows = append(b.rows, b.current)
	}
	b.current = Row{}
	b.used = 0
}

// indentIsTheObstacle reports whether the row being built holds nothing but
// its indent and the next piece of pieceWidth cells has already overflowed the
// line. Giving up the indent is then the only remaining way to make room.
//
// Callers add their own extra conditions: placeWhole also requires that the
// fragment would fit on a full-width row, because an over-long fragment gains
// nothing from the extra cells and is wrapped cluster by cluster instead.
func (b *rowBuilder) indentIsTheObstacle(pieceWidth int) bool {
	return b.used+pieceWidth > b.width && b.used == b.indentWidth && b.used > 0
}

// continuationRow starts a row pre-filled with indentWidth spaces, which is
// how wrapped text is lined up under the first row's message text. The
// padding string is built once per message and shared by its rows.
func (b *rowBuilder) continuationRow() Row {
	if b.indentWidth <= 0 {
		return Row{}
	}
	if len(b.indent) != b.indentWidth {
		b.indent = strings.Repeat(" ", b.indentWidth)
	}
	return Row{Fragments: []Fragment{{
		Kind: FragmentText,
		Text: b.indent,
	}}}
}

// rowHasContent reports whether a row holds anything other than indent
// padding, so an abandoned continuation row can be discarded while a row
// carrying real fragments is emitted.
func rowHasContent(row Row) bool {
	for _, fragment := range row.Fragments {
		if strings.TrimSpace(fragment.Text) != "" {
			return true
		}
	}
	return false
}

// clusterCell is one grapheme cluster of a fragment's text, with where it
// starts in that text and the cells it occupies.
type clusterCell struct {
	text   string
	offset int
	width  int
	space  bool
}

// textChunk is one word-sized piece of a fragment's text: its clusters, its
// total width, and whether it holds anything besides whitespace.
type textChunk struct {
	cells   []clusterCell
	width   int
	hasWord bool
}

// wrapChunks splits text into word-sized pieces, each a run of non-space
// characters together with the spaces that follow it. Keeping the trailing
// spaces attached means a break taken before a chunk lands between words
// rather than stranding a space at the start of the next row. A newline is a
// chunk of its own.
//
// The text is segmented into clusters once, here; the wrapper places the
// clusters a chunk carries instead of segmenting the chunk again. The chunks
// share one cells buffer, which starts as cells and is overwritten by the
// next chunk.
func wrapChunks(text string, cells []clusterCell) iter.Seq[textChunk] {
	return func(yield func(textChunk) bool) {
		chunk := textChunk{cells: cells[:0]}
		emit := func() bool {
			if len(chunk.cells) == 0 {
				return true
			}
			more := yield(chunk)
			chunk = textChunk{cells: chunk.cells[:0]}
			return more
		}
		inTrailingSpace := false
		offset := 0
		for cluster, width := range termtext.Clusters(text) {
			cell := clusterCell{text: cluster, offset: offset, width: width, space: strings.TrimSpace(cluster) == ""}
			offset += len(cluster)
			startsChunk := cluster == "\n" || (!cell.space && inTrailingSpace)
			if startsChunk && !emit() {
				return
			}
			chunk.cells = append(chunk.cells, cell)
			chunk.width += width
			chunk.hasWord = chunk.hasWord || !cell.space
			inTrailingSpace = cell.space
			if cluster == "\n" {
				if !emit() {
					return
				}
				inTrailingSpace = false
			}
		}
		emit()
	}
}
