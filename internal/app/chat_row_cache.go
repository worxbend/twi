package app

import (
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// chatRowCacheLimit bounds the entry map. The backlog is capped per channel,
// but switching channels and trimming both leave entries behind, so the map
// is cleared wholesale once it outgrows a few channels' worth of history.
const chatRowCacheLimit = 8192

type chatRowCacheEntry struct {
	context render.MessageContext
	deleted bool
	rows    []render.Row
}

// chatRowCache memoizes render.Rows per message.
//
// Rendering the backlog is the dominant cost of a repaint, and the same
// messages render identically frame after frame: only the newest message and
// anything still animating actually change. Without this, frame time grows
// linearly with retained history.
//
// shellModel is copied by value on every Update, so the cache is held
// behind a pointer that every copy shares; it would otherwise be discarded on
// each keystroke. Sharing is safe because Bubble Tea runs Update and View on
// a single goroutine.
type chatRowCache struct {
	// settings are what every entry was rendered with. Any difference
	// invalidates the whole cache, because these change together rarely
	// (resize, theme swap, layout toggle) and re-rendering the backlog once
	// is cheaper than working out which messages a given change affected.
	settings render.Settings
	entries  map[string]chatRowCacheEntry
}

func newChatRowCache() *chatRowCache {
	return &chatRowCache{entries: make(map[string]chatRowCacheEntry)}
}

// lookup reports cached rows without rendering or mutating the cache.
// A miss, a settings change, an empty id, and a nil cache are all false.
func (c *chatRowCache) lookup(message twitch.ChatMessage, opts render.Options) ([]render.Row, bool) {
	if c == nil || message.ID == "" || c.entries == nil || c.settings != opts.Settings {
		return nil, false
	}
	entry, ok := c.entries[message.ID]
	if !ok || entry.context != opts.MessageContext || entry.deleted != message.Deleted {
		return nil, false
	}
	return entry.rows, true
}

// rows returns cached rows for message rendered with opts, calling renderRows
// on a miss.
//
// Messages without a stable ID bypass the cache: local echoes and system
// notices reuse or omit IDs, so keying on one risks serving another message's
// rows. The message context is compared in full because author context
// (role, sub tenure, follow age) changes as the roster learns more, and
// because its Meta.Now is quantized by the caller to the granularity the
// renderer actually displays.
func (c *chatRowCache) rows(message twitch.ChatMessage, opts render.Options, renderRows func() []render.Row) []render.Row {
	if c == nil || message.ID == "" {
		return renderRows()
	}
	if c.entries == nil || c.settings != opts.Settings {
		c.settings = opts.Settings
		c.entries = make(map[string]chatRowCacheEntry)
	} else if rows, ok := c.lookup(message, opts); ok {
		return rows
	}
	rows := renderRows()
	if len(c.entries) >= chatRowCacheLimit {
		c.entries = make(map[string]chatRowCacheEntry)
	}
	c.entries[message.ID] = chatRowCacheEntry{
		context: opts.MessageContext,
		deleted: message.Deleted,
		rows:    rows,
	}
	return rows
}
