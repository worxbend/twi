package render

import (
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

	contCap := rowFragmentCap(len(content), width)
	b := rowBuilder{
		rows:    make([]Row, 0, 2),
		current: Row{Fragments: make([]Fragment, 0, len(prefix)+contCap-1)},
		width:   width,
		contCap: contCap,
	}
	b.allocateScratch(prefix, content)
	b.place(prefix)
	b.indentWidth = indentWidth
	b.placeSegmented(content)
	// Nothing is appended after content, so the trailing row is emitted
	// as-is.
	return append(b.rows, b.current)
}

// rowFragmentCap sizes a row's fragment slice for contentLen content pieces
// on a row width cells wide: one per piece plus the indent, bounded by what
// a row can hold. Emoji and mentions alternate with text, so a busy row of
// two-cell chips holds about width/2 fragments.
func rowFragmentCap(contentLen, width int) int {
	if contentLen <= 1 {
		return 2
	}
	return min(contentLen+1, max(width/2, 16))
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
	contCap     int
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
