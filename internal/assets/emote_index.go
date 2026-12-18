package assets

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/worxbend/twi/internal/twitch"
)

const (
	defaultEmoteIndexTTL   = 24 * time.Hour
	maxCachedEmoteChannels = 64
)

// sharedFetchTimeout bounds one shared fetch. The fetch runs detached from
// the caller that started it (see cached), so it needs a limit of its own.
const sharedFetchTimeout = 30 * time.Second

// EmoteEntry is one autocomplete-searchable emote name.
type EmoteEntry struct {
	Name string
	Ref  twitch.AssetRef
	// Source is the list the emote came from, or "" when it is not known.
	Source EmoteSource
}

// EmoteSource names the list an EmoteEntry came from, for the emote
// picker's badge.
type EmoteSource string

const (
	EmoteSourceGlobal  EmoteSource = "global"
	EmoteSourceChannel EmoteSource = "channel"
	EmoteSourceEmoji   EmoteSource = "emoji"
)

// EmoteLister resolves the full available emote set for a channel, for
// autocomplete search.
type EmoteLister interface {
	GetGlobalEmotes(context.Context) ([]twitch.EmoteMetadata, error)
	GetChannelEmotes(context.Context, string) ([]twitch.EmoteMetadata, error)
}

type emoteIndexEntry struct {
	fetchedAt time.Time
	emotes    []EmoteEntry
}

// EmoteIndex caches a name-sorted, deduplicated emote list per channel for
// Ctrl+E autocomplete search and the composer's quick-select row. It is
// purely in-memory: the storage asset cache was shaped for single image
// records, not name lists, and it went away with the image renderer (ADR
// 0003, superseded), so there is no disk-cache abstraction to reuse. Safe
// for concurrent use: concurrent misses for one key share one fetch.
type EmoteIndex struct {
	Lister EmoteLister
	TTL    time.Duration
	Now    func() time.Time

	mu      sync.Mutex
	entries map[string]emoteIndexEntry
	fetches singleflight.Group
}

// NewEmoteIndex creates an EmoteIndex backed by lister. The returned index
// performs no network I/O until Load is called.
func NewEmoteIndex(lister EmoteLister) *EmoteIndex {
	return &EmoteIndex{Lister: lister, entries: make(map[string]emoteIndexEntry)}
}

// Load returns the cached (or freshly fetched) name-sorted emote list
// combining global and channel emotes for channelID. An empty channelID
// returns global emotes only. A nil index or Lister returns (nil, nil).
func (idx *EmoteIndex) Load(ctx context.Context, channelID string) ([]EmoteEntry, error) {
	if idx == nil || idx.Lister == nil {
		return nil, nil
	}
	channelID = strings.TrimSpace(channelID)

	// The global list is identical for every channel, so it is cached under
	// its own key and merged at read time; caching it once per channel used
	// to refetch the same list for every channel that was opened.
	global, err := idx.cached(ctx, "", idx.Lister.GetGlobalEmotes)
	if err != nil {
		return nil, err
	}
	if channelID == "" {
		// Clone: the caller shares nothing with the cache, so mutating the
		// returned slice cannot corrupt the entries every later Load returns.
		return slices.Clone(global), nil
	}
	channel, err := idx.cached(ctx, channelID, func(ctx context.Context) ([]twitch.EmoteMetadata, error) {
		return idx.Lister.GetChannelEmotes(ctx, channelID)
	})
	if err != nil {
		return nil, err
	}
	return mergeEmoteEntries(channel, global), nil
}

// cached returns the emote list stored under key, fetching and caching it on
// a miss or once the TTL has expired. The returned slice is the cache's own;
// callers must not mutate it.
//
// Concurrent misses for one key share one fetch, so opening a channel does
// not spend a Helix request per lookup. The shared fetch runs on its own
// time, not on the context of the caller that started it, so that caller's
// cancellation cannot fail the others. Each caller stops waiting when its
// own context ends, and a caller whose context has already ended starts
// none. A failed fetch is not cached: the next miss fetches again.
func (idx *EmoteIndex) cached(ctx context.Context, key string, fetch func(context.Context) ([]twitch.EmoteMetadata, error)) ([]EmoteEntry, error) {
	if emotes, ok := idx.fresh(key); ok {
		return emotes, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	shared := idx.fetches.DoChan(key, func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedFetchTimeout)
		defer cancel()
		return idx.fetchAndStore(detached, key, fetch)
	})
	select {
	case result := <-shared:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.([]EmoteEntry), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// fresh returns the entry stored under key while it is within the TTL.
func (idx *EmoteIndex) fresh(key string) ([]EmoteEntry, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	entry, ok := idx.entries[key]
	if !ok || !idx.now().Before(entry.fetchedAt.Add(idx.ttl())) {
		return nil, false
	}
	return entry.emotes, true
}

// fetchAndStore fetches the list for key and caches it. It checks the cache
// first: a flight that finished between a caller's miss and its joining the
// next flight has already stored a fresh list.
func (idx *EmoteIndex) fetchAndStore(ctx context.Context, key string, fetch func(context.Context) ([]twitch.EmoteMetadata, error)) ([]EmoteEntry, error) {
	if emotes, ok := idx.fresh(key); ok {
		return emotes, nil
	}
	metadata, err := fetch(ctx)
	if err != nil {
		return nil, err
	}
	// The global list is cached under "" and each channel's under its ID.
	source := EmoteSourceChannel
	if key == "" {
		source = EmoteSourceGlobal
	}
	emotes := emoteEntries(metadata, source)

	now := idx.now()
	idx.mu.Lock()
	// Initialize here rather than requiring a constructor. EmoteIndex is
	// otherwise usable as &EmoteIndex{Lister: l} -- every other field has a
	// working zero value -- and a struct that looks constructible but panics
	// on first write is a trap for the next caller.
	if idx.entries == nil {
		idx.entries = make(map[string]emoteIndexEntry)
	}
	idx.entries[key] = emoteIndexEntry{fetchedAt: now, emotes: emotes}
	idx.pruneEntriesLocked(now, key)
	idx.mu.Unlock()
	return emotes, nil
}

// pruneEntriesLocked drops expired channel entries and, if more than
// maxCachedEmoteChannels channel keys remain, evicts the oldest channel
// entries while keeping the pinned global key ("") and keepKey.
func (idx *EmoteIndex) pruneEntriesLocked(now time.Time, keepKey string) {
	ttl := idx.ttl()
	channelCount := 0
	for k, entry := range idx.entries {
		if k == "" {
			continue
		}
		if k != keepKey && !now.Before(entry.fetchedAt.Add(ttl)) {
			delete(idx.entries, k)
			continue
		}
		channelCount++
	}
	for channelCount > maxCachedEmoteChannels {
		oldestKey := ""
		var oldestAt time.Time
		for k, entry := range idx.entries {
			if k == "" || k == keepKey {
				continue
			}
			if oldestKey == "" || entry.fetchedAt.Before(oldestAt) || (entry.fetchedAt.Equal(oldestAt) && k < oldestKey) {
				oldestKey = k
				oldestAt = entry.fetchedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(idx.entries, oldestKey)
		channelCount--
	}
}

func (idx *EmoteIndex) ttl() time.Duration {
	if idx.TTL > 0 {
		return idx.TTL
	}
	return defaultEmoteIndexTTL
}

func (idx *EmoteIndex) now() time.Time {
	if idx.Now != nil {
		return idx.Now()
	}
	return time.Now()
}

// emoteEntries converts one fetched metadata list, all from source, into
// name-sorted, deduplicated entries.
func emoteEntries(metadata []twitch.EmoteMetadata, source EmoteSource) []EmoteEntry {
	seen := make(map[string]bool, len(metadata))
	entries := make([]EmoteEntry, 0, len(metadata))
	for _, emote := range metadata {
		name := strings.TrimSpace(emote.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		entries = append(entries, EmoteEntry{
			Name:   name,
			Ref:    twitch.AssetRef{Kind: twitch.AssetKindTwitchEmote, ID: strings.TrimSpace(emote.ID), URL: emote.ImageURL()},
			Source: source,
		})
	}
	sortEmoteEntries(entries)
	return entries
}

// mergeEmoteEntries merges two name-sorted, deduplicated slices in O(m+n)
// without allocating a map. On name collision, primary wins (callers pass
// channel emotes before global emotes). The returned slice is freshly
// allocated so callers cannot mutate cached inputs.
func mergeEmoteEntries(primary, fallback []EmoteEntry) []EmoteEntry {
	entries := make([]EmoteEntry, 0, len(primary)+len(fallback))
	i, j := 0, 0
	for i < len(primary) && j < len(fallback) {
		a, b := primary[i], fallback[j]
		if a.Name == "" {
			i++
			continue
		}
		if b.Name == "" {
			j++
			continue
		}
		switch cmp := strings.Compare(a.Name, b.Name); {
		case cmp < 0:
			entries = append(entries, a)
			i++
		case cmp > 0:
			entries = append(entries, b)
			j++
		default:
			entries = append(entries, a)
			i++
			j++
		}
	}
	for ; i < len(primary); i++ {
		if primary[i].Name != "" {
			entries = append(entries, primary[i])
		}
	}
	for ; j < len(fallback); j++ {
		if fallback[j].Name != "" {
			entries = append(entries, fallback[j])
		}
	}
	return entries
}

// sortEmoteEntries orders entries by name, the order autocomplete search and
// the composer's quick-select row present them in.
func sortEmoteEntries(entries []EmoteEntry) {
	slices.SortFunc(entries, func(a, b EmoteEntry) int { return strings.Compare(a.Name, b.Name) })
}
