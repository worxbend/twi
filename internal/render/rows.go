package render

import (
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	defaultWidth       = 80
	minimumRenderWidth = 8
)

// Rows renders a normalized Twitch chat message into width-bounded rows.
func Rows(msg twitch.ChatMessage, opts Options) []Row {
	opts = opts.normalized()

	if opts.layout() == display.LayoutGrouped {
		return groupedRows(msg, opts)
	}

	prefix := messagePrefix(msg, opts)
	content := messageContent(msg, opts)
	rows := wrap(prefix, content, opts.Width)
	if len(rows) == 0 {
		return []Row{{Fragments: prefix}}
	}
	return rows
}
