package app

import (
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// identityColorCap bounds the per-channel author-color memo. Past it the
// map is cleared rather than grown: a raid can introduce thousands of
// names, and the next frames refill the map from the visible window.
const identityColorCap = 4096

// chatRowCacheEntry is one message's rows and what they were drawn for:
// meta stands for the author and clock text, so a minute tick hits when
// that text is unchanged (render.AuthorKey).
type chatRowCacheEntry struct {
	continuesGroup bool
	meta           render.AuthorKey
	deleted        bool
	rows           []render.Row
	// styled is the painted lines for rows from the first paint on. It dies
	// with the entry, so a settings, meta, continuesGroup, or deleted change
	// drops it. Animating frames never write it: their text changes while
	// the key stays put. A pointer keeps the entry inline in the map.
	styled *styledLines
}

// styledLines is one entry's lines, all painted with key: lines[i] is the
// line for rows[i], or "" before it is painted. A new key clears them all,
// so a resize or recolor releases the old variants at once.
type styledLines struct {
	key   styledBlockKey
	lines []string
}

// styledBlockKey is what can change a message's painted lines without
// replacing the row entry: the row width, the card colors, and the rows they
// were painted from. rows is the first row's address, so two messages that
// share an ID (a reused local echo) never serve each other's lines.
type styledBlockKey struct {
	rowWidth   int
	background string
	rail       string
	rows       *render.Row
}

// chatLineStyle groups the width and colours for one content row so
// styledChatLine stays within the parameter budget.
type chatLineStyle struct {
	rowWidth int
	colors   blockColors
}

type blockMixKey struct {
	authorColor string
	odd         bool
}

// groupGap is the painted blank row between two author groups.
type groupGap struct {
	width      int
	background string
	line       string
}

// chatRowCache memoizes render.Rows per message for one channel.
//
// Rendering the backlog is the dominant cost of a repaint, and the same
// messages render identically frame after frame: only the newest message and
// anything still animating actually change. Without this, frame time grows
// linearly with retained history.
//
// The cache lives on channelState, which the model already shares by pointer,
// so a copied shellModel keeps the entries. Bubble Tea runs Update and View
// on one goroutine. Scrollback bounds the map: trimmed and cleared messages
// drop their entries, so there is no separate cap.
type chatRowCache struct {
	// settings are what every entry was rendered with. Any difference
	// invalidates the whole cache, because these change together rarely
	// (resize, theme swap, layout toggle) and re-rendering the backlog once
	// is cheaper than working out which messages a given change affected.
	settings render.Settings
	entries  map[string]chatRowCacheEntry
	// identityColors memoizes IdentityColor by author key for identityPalette.
	// The cache is shared by the model copies that share this pointer.
	// A palette change drops the map. At identityColorCap it is cleared.
	identityColors  map[string]string
	identityPalette theme.Palette
	blockMixes      map[blockMixKey]string
	gap             groupGap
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
	if !ok || !entry.matches(message, opts) {
		return nil, false
	}
	return entry.rows, true
}

// newRowCacheEntry holds rows rendered for message with opts, keyed as
// matches compares them.
func newRowCacheEntry(message twitch.ChatMessage, opts render.Options, rows []render.Row) chatRowCacheEntry {
	return chatRowCacheEntry{continuesGroup: opts.ContinuesGroup, meta: render.AuthorKeyOf(message, opts), deleted: message.Deleted, rows: rows}
}

// drawnLike reports whether e was drawn for message in opts' group position
// and deletion state, whatever its author key.
func (e chatRowCacheEntry) drawnLike(message twitch.ChatMessage, opts render.Options) bool {
	return e.continuesGroup == opts.ContinuesGroup && e.deleted == message.Deleted
}

func (e chatRowCacheEntry) matches(message twitch.ChatMessage, opts render.Options) bool {
	return e.drawnLike(message, opts) && e.meta == render.AuthorKeyOf(message, opts)
}

// rows returns cached rows for message rendered with opts, calling onMiss
// on a miss.
//
// Messages without a stable ID bypass the cache: local echoes and system
// notices reuse or omit IDs, so keying on one risks serving another message's
// rows. The author key stands for the time text the row draws, not Now, so a
// minute boundary re-renders only messages whose drawn time text changed.
func (c *chatRowCache) rows(message twitch.ChatMessage, opts render.Options, onMiss func() []render.Row) []render.Row {
	if c == nil || message.ID == "" {
		return onMiss()
	}
	if c.entries == nil || c.settings != opts.Settings {
		c.settings = opts.Settings
		c.entries = make(map[string]chatRowCacheEntry)
	} else if rows, ok := c.lookup(message, opts); ok {
		return rows
	} else if rows, ok := c.retime(message, opts); ok {
		return rows
	}
	rows := onMiss()
	c.entries[message.ID] = newRowCacheEntry(message, opts, rows)
	return rows
}

// retime redraws only the clock text of a cached grouped header whose
// author key differs in nothing else (render.Retime). The other rows keep
// their painted lines; the header's is painted again.
func (c *chatRowCache) retime(message twitch.ChatMessage, opts render.Options) ([]render.Row, bool) {
	entry, ok := c.entries[message.ID]
	if !ok || !entry.drawnLike(message, opts) {
		return nil, false
	}
	rows, ok := render.Retime(entry.rows, message, opts, entry.meta)
	if !ok {
		return nil, false
	}
	if entry.styled != nil {
		entry.styled.key.rows = &rows[0]
		entry.styled.lines[0] = ""
	}
	entry.meta, entry.rows = render.AuthorKeyOf(message, opts), rows
	c.entries[message.ID] = entry
	return rows, true
}

// seed remembers rows already rendered with opts. A later lookup with the
// same options does not render the message again. A cache that already holds
// rows for different settings is left alone, so a reveal painted for another
// layout cannot replace the pane the viewer is looking at.
func (c *chatRowCache) seed(message twitch.ChatMessage, opts render.Options, rows []render.Row) {
	if c == nil || message.ID == "" {
		return
	}
	switch {
	case c.entries == nil:
		c.entries = make(map[string]chatRowCacheEntry)
		c.settings = opts.Settings
	case len(c.entries) == 0:
		c.settings = opts.Settings
	case c.settings != opts.Settings:
		return
	}
	c.entries[message.ID] = newRowCacheEntry(message, opts, rows)
}

// forget drops one message's rows. A trimmed id must not keep its render.
func (c *chatRowCache) forget(id string) {
	if c == nil || id == "" {
		return
	}
	delete(c.entries, id)
}

// cachedIdentityColor returns the stable identity color for key on palette.
// A nil cache computes it directly. The map is dropped when the palette
// changes and when it reaches identityColorCap.
func cachedIdentityColor(c *chatRowCache, key string, palette theme.Palette) string {
	if c == nil || key == "" {
		return theme.IdentityColor(key, []string{palette.Background, palette.Surface}, palette.Foreground)
	}
	c.syncPalette(palette)
	if cached, ok := c.identityColors[key]; ok {
		return cached
	}
	if len(c.identityColors) >= identityColorCap {
		clear(c.identityColors)
	}
	computed := theme.IdentityColor(key, []string{palette.Background, palette.Surface}, palette.Foreground)
	c.identityColors[key] = computed
	return computed
}

// syncPalette drops the identity colors and block mixes when they were
// computed for another palette, so neither outlives a theme change.
func (c *chatRowCache) syncPalette(palette theme.Palette) {
	if c.identityColors != nil && c.identityPalette == palette {
		return
	}
	c.identityColors = make(map[string]string)
	c.identityPalette = palette
	c.blockMixes = nil
}

// cachedBlockMix returns widget.CardTint through the cache's memo. A nil
// cache computes it directly.
func cachedBlockMix(c *chatRowCache, palette theme.Palette, authorColor string, odd bool) string {
	if c == nil {
		return widget.CardTint(palette.Surface, authorColor, odd)
	}
	c.syncPalette(palette)
	key := blockMixKey{authorColor: authorColor, odd: odd}
	if cached, ok := c.blockMixes[key]; ok {
		return cached
	}
	if c.blockMixes == nil {
		c.blockMixes = make(map[blockMixKey]string)
	} else if len(c.blockMixes) >= identityColorCap {
		clear(c.blockMixes)
	}
	computed := widget.CardTint(palette.Surface, authorColor, odd)
	c.blockMixes[key] = computed
	return computed
}

// clear drops every entry. Chat-cleared removes the messages the keys name.
func (c *chatRowCache) clear() {
	if c == nil {
		return
	}
	c.entries = make(map[string]chatRowCacheEntry)
}

// styledChatLine returns the terminal line for one content row.
// A settled message with an ID reuses the line stored on its row entry.
// Animating rows and rows with no ID are painted every time.
func styledChatLine(m shellModel, block chatRowBlock, rowIndex int, row render.Row, style chatLineStyle) string {
	if block.animating || block.message == nil || block.message.ID == "" {
		return messageRowColored(block, row, style.rowWidth, style.colors)
	}
	key := styledBlockKey{rowWidth: style.rowWidth, background: style.colors.background, rail: style.colors.rail}
	if len(block.rows) > 0 {
		key.rows = &block.rows[0]
	}
	cache := rowCacheOf(m)
	if line, ok := cache.lookupStyled(block.message.ID, key, rowIndex); ok {
		return line
	}
	line := messageRowColored(block, row, style.rowWidth, style.colors)
	cache.storeStyled(block.message.ID, key, rowIndex, line)
	return line
}

func (c *chatRowCache) lookupStyled(id string, key styledBlockKey, row int) (string, bool) {
	if c == nil || id == "" {
		return "", false
	}
	entry, ok := c.entries[id]
	if !ok || entry.styled == nil || entry.styled.key != key || row < 0 || row >= len(entry.styled.lines) {
		return "", false
	}
	line := entry.styled.lines[row]
	return line, line != ""
}

// storeStyled keeps line as row's painted line. Lines are only kept for
// rows the entry holds, all painted with one key: a new key clears the old
// lines in place, and the first store allocates one slot per row.
func (c *chatRowCache) storeStyled(id string, key styledBlockKey, row int, line string) {
	if c == nil || id == "" {
		return
	}
	entry, ok := c.entries[id]
	if !ok || row < 0 || row >= len(entry.rows) {
		return
	}
	switch {
	case entry.styled == nil:
		entry.styled = &styledLines{key: key, lines: make([]string, len(entry.rows))}
		c.entries[id] = entry
	case entry.styled.key != key:
		entry.styled.key = key
		clear(entry.styled.lines)
	}
	entry.styled.lines[row] = line
}

// gapLine is the blank row between two author groups, width cells of
// background. It is painted once per width and background.
func (c *chatRowCache) gapLine(width int, background string) string {
	if c != nil && c.gap.width == width && c.gap.background == background && c.gap.line != "" {
		return c.gap.line
	}
	line := widget.BackgroundSpaces(width, background)
	if c != nil {
		c.gap = groupGap{width: width, background: background, line: line}
	}
	return line
}
