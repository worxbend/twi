package render

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

// placeHeader places a grouped header. Its author meta, the last fragment
// when drawn and the only text fragment that opens with metaSeparator, goes
// on through placeMeta.
func (b *rowBuilder) placeHeader(header []Fragment) {
	last := len(header) - 1
	if last < 0 || header[last].Kind != FragmentText || !strings.HasPrefix(header[last].Text, metaSeparator) {
		b.place(header)
		return
	}
	b.place(header[:last])
	b.placeMeta(header[last])
}

// placeMeta places author meta (authorMetaText). Meta that fits the row
// goes on as one fragment. Meta that does not breaks between its parts,
// never inside one: the part that does not fit starts the next row without
// its separator, so no row starts or ends with one. Each row's parts are one
// span of the meta text. A part wider than a whole row still wraps as text.
func (b *rowBuilder) placeMeta(meta Fragment) {
	if b.used+meta.Width() <= b.width {
		b.placeOne(meta, nil)
		return
	}
	text, run, cells := meta.Text, 0, b.used
	for at := 0; at < len(text); {
		end := len(text)
		if next := strings.Index(text[at+len(metaSeparator):], metaSeparator); next >= 0 {
			end = at + len(metaSeparator) + next
		}
		width := termtext.Width(text[at:end])
		if cells+width > b.width && cells > b.indentWidth {
			meta.Text = text[run:at]
			b.placeOne(meta, nil)
			b.breakToContinuation()
			run, cells = at+len(metaSeparator), b.used
			width -= metaSeparatorCells
		}
		cells += width
		at = end
	}
	meta.Text = text[run:]
	b.placeOne(meta, nil)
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
	fragments := make([]Fragment, 1, max(b.contCap, 2))
	fragments[0] = Fragment{
		Kind: FragmentText,
		Text: b.indent,
	}
	return Row{Fragments: fragments}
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
