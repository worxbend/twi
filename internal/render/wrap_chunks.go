package render

import (
	"iter"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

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
