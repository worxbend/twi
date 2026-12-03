package render

import (
	"strings"
	"unicode/utf8"
)

// wrap lays a message out across as many rows of width cells as it needs.
//
// The prefix (timestamp, badges, name) is placed first and its width becomes
// the indent for every continuation row, so a wrapped message forms a block
// under its author instead of running back to the left margin. A prefix that
// is already as wide as the terminal would leave no room for text, so the
// indent falls back to half the width.
func wrap(prefix []Fragment, content []segmented, width int) []Row {
	if width <= 0 {
		return nil
	}

	prefixWidth := fragmentsWidth(prefix)
	indentWidth := prefixWidth
	if indentWidth >= width {
		indentWidth = width / 2
	}

	b := rowBuilder{rows: make([]Row, 0, 2), width: width}
	b.allocateScratch(prefix, content)
	b.place(prefix)
	b.indentWidth = indentWidth
	b.placeSegmented(content)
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
	cells       []clusterCell // scratch for text that was not segmented with the body

	run      Fragment // the fragment being placed by text, WidthCells cleared
	runStart int      // run.Text[runStart:runEnd] is placed but not yet appended
	runEnd   int
	runBase  int // cell.offset - runBase indexes run.Text
}

// place puts fragments onto the row being built, breaking to a new row
// whenever the next piece would overflow width.
//
// Fragments that must stay whole (see Fragment.Atomic) and fragments with a
// reserved width are placed as units; anything else is broken between words,
// and then between grapheme clusters if a single word is wider than the row.
func (b *rowBuilder) place(fragments []Fragment) {
	for _, fragment := range fragments {
		b.placeOne(fragment, nil)
	}
}

// placeSegmented is place for body text that was segmented once with the
// message. Pieces that carry clusters are not segmented again.
func (b *rowBuilder) placeSegmented(pieces []segmented) {
	for _, piece := range pieces {
		b.placeOne(piece.fragment, piece.cells)
	}
}

func (b *rowBuilder) placeOne(fragment Fragment, cells []clusterCell) {
	if (fragment.WidthCells > 0 || fragment.Atomic()) && b.placeWhole(fragment) {
		return
	}
	b.placeText(fragment, cells)
}

// allocateScratch sizes the cluster buffer to the longest fragment that still
// has to be segmented here. One exact backing array replaces the geometric
// growth of appending clusters one word at a time. Fragments that already
// carry clusters, and fixed-width chips, do not use the buffer.
func (b *rowBuilder) allocateScratch(fragments []Fragment, pieces []segmented) {
	n := 0
	for _, fragment := range fragments {
		n = max(n, scratchClusters(fragment, nil))
	}
	for _, piece := range pieces {
		n = max(n, scratchClusters(piece.fragment, piece.cells))
	}
	if n == 0 {
		return
	}
	b.cells = make([]clusterCell, 0, n)
}

func scratchClusters(fragment Fragment, cells []clusterCell) int {
	if len(cells) > 0 || fragment.Text == "" || fragment.WidthCells > 0 {
		return 0
	}
	return utf8.RuneCountInString(fragment.Text)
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
func (b *rowBuilder) placeText(fragment Fragment, cells []clusterCell) {
	b.run = fragment
	b.run.WidthCells = 0
	b.runStart, b.runEnd = 0, 0
	b.runBase = 0
	if len(cells) == 0 {
		b.cells = segmentInto(fragment.Text, b.cells)
		cells = b.cells
	}
	if len(cells) > 0 {
		b.runBase = int(cells[0].offset)
	}
	b.placeCells(cells)
	b.flushRun()
}

// placeCells breaks cells into the same word-sized chunks wrap used to build
// while segmenting: a run of non-space clusters plus the spaces that follow
// it, and a newline alone. Chunks are subslices, so a body segmented once is
// not copied into a second cluster buffer.
func (b *rowBuilder) placeCells(cells []clusterCell) {
	start := 0
	width := 0
	hasWord := false
	inTrailingSpace := false
	for i, cell := range cells {
		if cell.isNewline() || (!cell.isSpace() && inTrailingSpace) {
			b.placeChunk(cells[start:i], width, hasWord)
			start = i
			width = 0
			hasWord = false
		}
		width += int(cell.width)
		if !cell.isSpace() {
			hasWord = true
		}
		inTrailingSpace = cell.isSpace()
		if cell.isNewline() {
			b.placeChunk(cells[start:i+1], width, hasWord)
			start = i + 1
			width = 0
			hasWord = false
			inTrailingSpace = false
		}
	}
	b.placeChunk(cells[start:], width, hasWord)
}

func (b *rowBuilder) placeChunk(cells []clusterCell, width int, hasWord bool) {
	if len(cells) == 0 {
		return
	}
	fitsBesideIndent := width > 0 && width <= b.width-b.indentWidth
	overflowsRow := b.used+width > b.width && b.used > b.indentWidth
	if fitsBesideIndent && overflowsRow && hasWord {
		b.breakToContinuation()
	}
	for _, cell := range cells {
		b.placeCluster(cell)
	}
}

// placeCluster places text one grapheme cluster at a time, keeping the
// styling of the fragment it came from. This is the last resort of the
// wrapper: a word too wide for the row, or an explicit newline inside a
// fragment, is handled here. Working in grapheme clusters rather than bytes or
// runes is what keeps an emoji or an accented letter from being cut in half.
func (b *rowBuilder) placeCluster(cell clusterCell) {
	if cell.isNewline() {
		b.breakToContinuation()
		return
	}
	cellWidth := int(cell.width)
	if b.used+cellWidth > b.width && b.used > b.indentWidth {
		b.breakToContinuation()
		if cell.isSpace() {
			return
		}
	}
	if b.indentIsTheObstacle(cellWidth) {
		// The cluster does not fit beside the indent, so give up the
		// indent and let it start a full-width row. The row being
		// abandoned is emitted only when it holds real fragments; an
		// indent-only row is padding, not content.
		b.dropIndent()
	}
	offset := int(cell.offset) - b.runBase
	if offset != b.runEnd {
		b.flushRun()
		b.runStart = offset
	}
	b.runEnd = offset + int(cell.bytes)
	b.used += cellWidth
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
