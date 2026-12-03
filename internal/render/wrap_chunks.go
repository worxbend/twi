package render

import (
	"strings"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/termtext"
)

const (
	clusterSpace uint8 = 1 << iota
	clusterNewline
)

// clusterCell is one grapheme cluster: where it sits in the string it was
// sliced from, and the cells it occupies.
//
// The fields are packed because Rows keeps one of these per cluster for the
// whole body. A string header on each cluster doubled the bytes an ASCII
// message allocated. A cluster is a handful of bytes and at most a few
// terminal cells, so the narrow fields hold it.
type clusterCell struct {
	offset uint32
	bytes  uint16
	width  uint8
	flags  uint8
}

func (c clusterCell) end() int { return int(c.offset) + int(c.bytes) }

func (c clusterCell) cluster(text string) string {
	start := int(c.offset)
	return text[start : start+int(c.bytes)]
}

func (c clusterCell) isSpace() bool { return c.flags&clusterSpace != 0 }

func (c clusterCell) isNewline() bool { return c.flags&clusterNewline != 0 }

// segmented is a fragment whose text was already split into clusters.
// A nil cells slice means the wrapper still segments fragment.Text.
// Offsets are bytes into the string the clusters were sliced from.
// fragment.Text is that string or a substring of it, so a cluster indexes
// the fragment at offset-cells[0].offset.
type segmented struct {
	fragment Fragment
	cells    []clusterCell
}

// segmentInto splits text into clusters, reusing buf when it has room.
// A cluster holds at least one rune, so the rune count is enough capacity;
// sizing by the byte length reserves up to four times too much.
func segmentInto(text string, buf []clusterCell) []clusterCell {
	if text == "" {
		if buf == nil {
			return nil
		}
		return buf[:0]
	}
	n := utf8.RuneCountInString(text)
	if cap(buf) < n {
		buf = make([]clusterCell, 0, n)
	} else {
		buf = buf[:0]
	}
	offset := 0
	for cluster, width := range termtext.Clusters(text) {
		var flags uint8
		if strings.TrimSpace(cluster) == "" {
			flags |= clusterSpace
		}
		if cluster == "\n" {
			flags |= clusterNewline
		}
		buf = append(buf, clusterCell{
			offset: uint32(offset),
			bytes:  uint16(len(cluster)),
			width:  uint8(width),
			flags:  flags,
		})
		offset += len(cluster)
	}
	return buf
}
