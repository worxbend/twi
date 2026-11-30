package app

import (
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// identityColorCap bounds the per-channel author-color memo. Past it the
// map is cleared rather than grown: a raid can introduce thousands of
// names, and the next frames refill the map from the visible window.
const identityColorCap = 4096

// authorMetaKey is the author context that changes rendered rows, minus the
// raw clock. timeText is the rendered timestamp and duration text, so a
// minute tick hits when that text is unchanged.
type authorMetaKey struct {
	Role             string
	SubscribedMonths int
	FollowKnown      bool
	timeText         string
}

func authorMetaKeyOf(message twitch.ChatMessage, meta render.AuthorMeta) authorMetaKey {
	return authorMetaKey{
		Role:             meta.Role,
		SubscribedMonths: meta.SubscribedMonths,
		FollowKnown:      meta.FollowKnown,
		timeText:         render.TimeDependentKey(message, meta),
	}
}

type chatRowCacheEntry struct {
	continuesGroup bool
	meta           authorMetaKey
	deleted        bool
	rows           []render.Row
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

func (e chatRowCacheEntry) matches(message twitch.ChatMessage, opts render.Options) bool {
	return e.continuesGroup == opts.ContinuesGroup &&
		e.deleted == message.Deleted &&
		e.meta == authorMetaKeyOf(message, opts.Meta)
}

// rows returns cached rows for message rendered with opts, calling onMiss
// on a miss.
//
// Messages without a stable ID bypass the cache: local echoes and system
// notices reuse or omit IDs, so keying on one risks serving another message's
// rows. The author key uses the rendered time text, not Now, so a minute
// boundary re-renders only messages whose timestamp or duration text changed.
func (c *chatRowCache) rows(message twitch.ChatMessage, opts render.Options, onMiss func() []render.Row) []render.Row {
	if c == nil || message.ID == "" {
		return onMiss()
	}
	if c.entries == nil || c.settings != opts.Settings {
		c.settings = opts.Settings
		c.entries = make(map[string]chatRowCacheEntry)
	} else if rows, ok := c.lookup(message, opts); ok {
		return rows
	}
	rows := onMiss()
	c.entries[message.ID] = chatRowCacheEntry{
		continuesGroup: opts.ContinuesGroup,
		meta:           authorMetaKeyOf(message, opts.Meta),
		deleted:        message.Deleted,
		rows:           rows,
	}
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
	c.entries[message.ID] = chatRowCacheEntry{
		continuesGroup: opts.ContinuesGroup,
		meta:           authorMetaKeyOf(message, opts.Meta),
		deleted:        message.Deleted,
		rows:           rows,
	}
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
	if c.identityColors == nil || c.identityPalette != palette {
		c.identityColors = make(map[string]string)
		c.identityPalette = palette
	}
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

// clear drops every entry. Chat-cleared removes the messages the keys name.
func (c *chatRowCache) clear() {
	if c == nil {
		return
	}
	c.entries = make(map[string]chatRowCacheEntry)
}
