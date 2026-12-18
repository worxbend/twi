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

// authorMetaKey is the author context a cached row draws, minus the raw
// clock. timeKey stands for the drawn timestamp and age text, so a minute
// tick hits when that text is unchanged.
type authorMetaKey struct {
	Role             string
	SubscribedMonths int
	FollowKnown      bool
	timeKey          render.TimeKey
}

// authorMetaKeyOf keys a row on the author text it draws. Only a grouped
// header wide enough for author meta draws the roster context. Every other
// row keys on its timestamp alone, so a "seen" age ticking over cannot make
// a row miss that never shows it.
func authorMetaKeyOf(message twitch.ChatMessage, opts render.Options) authorMetaKey {
	meta := opts.Meta
	if !opts.Settings.RendersAuthorMeta() || opts.ContinuesGroup {
		meta = render.AuthorMeta{Now: meta.Now}
	}
	return authorMetaKey{meta.Role, meta.SubscribedMonths, meta.FollowKnown, render.TimeKeyOf(message, meta)}
}

type chatRowCacheEntry struct {
	continuesGroup bool
	meta           authorMetaKey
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
// replacing the row entry. gutter is the gutter width in cells.
// separatorBefore is the rail corner: trim clears it on the new head while
// the wrapped rows stay cached.
type styledBlockKey struct {
	rowWidth        int
	background      string
	rail            string
	gutter          int
	groupEnd        bool
	separatorBefore bool
}

// chatLineStyle groups the width and colours for one content row so
// styledChatLine stays within the parameter budget.
type chatLineStyle struct {
	rowWidth int
	colors   blockColors
	muted    string
}

// groupSeparatorKey identifies one painted message-group separator line in
// chatRowCache.separators.
type groupSeparatorKey struct {
	label, color, background, border, surface string
	rowWidth                                  int
}

type blockMixKey struct {
	authorColor string
	odd         bool
}

type blockMixColors struct {
	background string
	rail       string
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
	blockMixes      map[blockMixKey]blockMixColors
	separators      map[groupSeparatorKey]string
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
	return chatRowCacheEntry{continuesGroup: opts.ContinuesGroup, meta: authorMetaKeyOf(message, opts), deleted: message.Deleted, rows: rows}
}

// sameWidths reports whether rows keyed k and other wrap alike: the same
// author text but for clock labels of the same widths.
func (k authorMetaKey) sameWidths(other authorMetaKey) bool {
	return k.Role == other.Role && k.SubscribedMonths == other.SubscribedMonths &&
		k.FollowKnown == other.FollowKnown && k.timeKey.SameWidths(other.timeKey)
}

func (e chatRowCacheEntry) matches(message twitch.ChatMessage, opts render.Options) bool {
	return e.continuesGroup == opts.ContinuesGroup &&
		e.deleted == message.Deleted &&
		e.meta == authorMetaKeyOf(message, opts)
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
		c.separators = nil
	} else if rows, ok := c.lookup(message, opts); ok {
		return rows
	}
	rows := onMiss()
	c.entries[message.ID] = newRowCacheEntry(message, opts, rows)
	return rows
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

// cachedBlockMix returns blockMix through the cache's memo. A nil cache
// computes it directly.
func cachedBlockMix(c *chatRowCache, palette theme.Palette, authorColor string, odd bool) blockMixColors {
	if c == nil {
		return blockMix(palette, authorColor, odd)
	}
	c.syncPalette(palette)
	key := blockMixKey{authorColor: authorColor, odd: odd}
	if cached, ok := c.blockMixes[key]; ok {
		return cached
	}
	if c.blockMixes == nil {
		c.blockMixes = make(map[blockMixKey]blockMixColors)
	} else if len(c.blockMixes) >= identityColorCap {
		clear(c.blockMixes)
	}
	computed := blockMix(palette, authorColor, odd)
	c.blockMixes[key] = computed
	return computed
}

// blockMix is an authored block's tint: its stripe (the surface on odd
// blocks) pulled toward the author's color by messageGroupTint, and the
// border pulled toward it by messageRailTint for the rail.
func blockMix(palette theme.Palette, authorColor string, odd bool) blockMixColors {
	base := palette.Background
	if odd {
		base = palette.Surface
	}
	return blockMixColors{
		background: theme.Mix(base, authorColor, messageGroupTint),
		rail:       theme.Mix(palette.Border, authorColor, messageRailTint),
	}
}

// clear drops every entry. Chat-cleared removes the messages the keys name.
func (c *chatRowCache) clear() {
	if c == nil {
		return
	}
	c.entries = make(map[string]chatRowCacheEntry)
	c.separators = nil
}

// styledChatLine returns the terminal line for one content row.
// A settled message with an ID reuses the line stored on its row entry.
// Animating rows and rows with no ID are painted every time.
func styledChatLine(m shellModel, block chatRowBlock, rowIndex int, row render.Row, style chatLineStyle) string {
	style.colors.muted = style.muted
	if block.animating || block.message == nil || block.message.ID == "" {
		return messageRowColored(block, rowIndex, row, style.rowWidth, style.colors)
	}
	key := styledBlockKey{
		rowWidth:        style.rowWidth,
		background:      style.colors.background,
		rail:            style.colors.rail,
		gutter:          widget.MessageGutterWidth(style.rowWidth),
		groupEnd:        block.groupEnd,
		separatorBefore: block.separatorBefore,
	}
	cache := rowCacheOf(m)
	if line, ok := cache.lookupStyled(block.message.ID, key, rowIndex); ok {
		return line
	}
	line := messageRowColored(block, rowIndex, row, style.rowWidth, style.colors)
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

func (c *chatRowCache) storeSeparator(key groupSeparatorKey, line string) {
	if c == nil {
		return
	}
	if c.separators == nil {
		c.separators = make(map[groupSeparatorKey]string)
	} else if len(c.separators) >= identityColorCap {
		clear(c.separators)
	}
	c.separators[key] = line
}
