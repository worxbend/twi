package render

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	defaultWidth = 80
	// MinimumWidth is the narrowest content width Rows will lay out. A
	// smaller Width is clamped up to this. The chat pane shows a too-narrow
	// line instead of asking for less, because a row laid out here cannot
	// fit a narrower column without dropping its colours.
	MinimumWidth = 8
)

// Rows renders a normalized Twitch chat message into width-bounded rows.
func Rows(msg twitch.ChatMessage, opts Options) []Row {
	opts = opts.normalized()

	cells := plainBodyClusters(msg)
	if opts.layout() == display.LayoutGrouped {
		return groupedRows(msg, opts, cells)
	}

	prefix := messagePrefix(msg, opts)
	content := messageContent(msg, opts, cells)
	rows := wrap(prefix, content, opts.Width)
	if len(rows) == 0 {
		return []Row{{Fragments: prefix}}
	}
	return rows
}

// plainBodyClusters segments a plain chat body once so the tokenizer and
// the wrapper share the clusters. A cache miss then does not walk the body
// again. Rich fragments and emote ranges describe their own spans, and a
// deleted message is not shown, so those paths segment only what they render.
func plainBodyClusters(msg twitch.ChatMessage) []clusterCell {
	if msg.Text == "" || msg.Deleted || len(msg.Fragments) > 0 || len(msg.Emotes) > 0 {
		return nil
	}
	return segmentInto(msg.Text, nil)
}
