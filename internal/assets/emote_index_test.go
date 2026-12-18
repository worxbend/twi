package assets

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

type fakeEmoteLister struct {
	global       []twitch.EmoteMetadata
	channel      map[string][]twitch.EmoteMetadata
	globalCalls  int
	channelCalls int
	err          error
}

func (f *fakeEmoteLister) GetGlobalEmotes(context.Context) ([]twitch.EmoteMetadata, error) {
	f.globalCalls++
	if f.err != nil {
		return nil, f.err
	}
	return f.global, nil
}

func (f *fakeEmoteLister) GetChannelEmotes(_ context.Context, channelID string) ([]twitch.EmoteMetadata, error) {
	f.channelCalls++
	if f.err != nil {
		return nil, f.err
	}
	return f.channel[channelID], nil
}

func TestEmoteIndexMergesDedupesAndSortsByName(t *testing.T) {
	lister := &fakeEmoteLister{
		global: []twitch.EmoteMetadata{
			{ID: "1", Name: "Kappa", TemplateURL: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"},
			{ID: "2", Name: "PogChamp", TemplateURL: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"},
		},
		channel: map[string][]twitch.EmoteMetadata{
			"123": {
				{ID: "3", Name: "channelPog", TemplateURL: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"},
				// Same name as a global emote: channel entry should win.
				{ID: "4", Name: "Kappa", TemplateURL: "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"},
			},
		},
	}
	idx := NewEmoteIndex(lister)

	entries, err := idx.Load(context.Background(), "123")
	if err != nil {
		t.Fatalf("Load error = %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %#v, want 3 deduplicated entries", entries)
	}
	names := []string{entries[0].Name, entries[1].Name, entries[2].Name}
	if names[0] != "Kappa" || names[1] != "PogChamp" || names[2] != "channelPog" {
		t.Fatalf("names = %#v, want sorted [Kappa PogChamp channelPog]", names)
	}
	if entries[0].Ref.ID != "4" {
		t.Fatalf("Kappa ref id = %q, want channel emote id 4 (channel wins on collision)", entries[0].Ref.ID)
	}
	// Each entry remembers the list it came from, for the picker's badge.
	for index, want := range []EmoteSource{EmoteSourceChannel, EmoteSourceGlobal, EmoteSourceChannel} {
		if got := entries[index].Source; got != want {
			t.Errorf("%s source = %q, want %q", entries[index].Name, got, want)
		}
	}
}

func TestEmoteIndexCachesWithinTTL(t *testing.T) {
	lister := &fakeEmoteLister{global: []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}}
	now := time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC)
	idx := &EmoteIndex{Lister: lister, entries: make(map[string]emoteIndexEntry), Now: func() time.Time { return now }}

	if _, err := idx.Load(context.Background(), ""); err != nil {
		t.Fatalf("first Load error = %v", err)
	}
	if _, err := idx.Load(context.Background(), ""); err != nil {
		t.Fatalf("second Load error = %v", err)
	}
	if lister.globalCalls != 1 {
		t.Fatalf("globalCalls = %d, want 1 (second Load should hit cache)", lister.globalCalls)
	}

	now = now.Add(25 * time.Hour)
	if _, err := idx.Load(context.Background(), ""); err != nil {
		t.Fatalf("third Load error = %v", err)
	}
	if lister.globalCalls != 2 {
		t.Fatalf("globalCalls = %d, want 2 (expired TTL should refetch)", lister.globalCalls)
	}
}

func TestEmoteIndexNilAndErrorHandling(t *testing.T) {
	var nilIdx *EmoteIndex
	if entries, err := nilIdx.Load(context.Background(), ""); entries != nil || err != nil {
		t.Fatalf("nil index Load = (%#v, %v), want (nil, nil)", entries, err)
	}

	idx := NewEmoteIndex(nil)
	if entries, err := idx.Load(context.Background(), ""); entries != nil || err != nil {
		t.Fatalf("nil lister Load = (%#v, %v), want (nil, nil)", entries, err)
	}

	failing := &fakeEmoteLister{err: errors.New("boom")}
	idx = NewEmoteIndex(failing)
	if _, err := idx.Load(context.Background(), "123"); err == nil {
		t.Fatal("Load error = nil, want propagated lister error")
	}
}

func TestEmoteIndexEmptyChannelIDSkipsChannelLookup(t *testing.T) {
	lister := &fakeEmoteLister{global: []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}}
	idx := NewEmoteIndex(lister)
	if _, err := idx.Load(context.Background(), ""); err != nil {
		t.Fatalf("Load error = %v", err)
	}
	if lister.channelCalls != 0 {
		t.Fatalf("channelCalls = %d, want 0 for empty channel ID", lister.channelCalls)
	}
}

// TestZeroValueEmoteIndexIsUsable covers constructing the index by struct
// literal, which every field except the entries map already supported.
//
// Load wrote to that map without initializing it, so &EmoteIndex{Lister: l}
// compiled, looked correct, and panicked on the first lookup.
func TestZeroValueEmoteIndexIsUsable(t *testing.T) {
	index := &EmoteIndex{Lister: &fakeEmoteLister{
		channel: map[string][]twitch.EmoteMetadata{
			"channel-id": {{ID: "1", Name: "Kappa"}},
		},
	}}

	got, err := index.Load(context.Background(), "channel-id")
	if err != nil {
		t.Fatalf("Load on a zero-valued index returned error: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("Load returned no emotes")
	}
	// The cache must work too, not merely avoid panicking.
	if _, err := index.Load(context.Background(), "channel-id"); err != nil {
		t.Fatalf("second Load returned error: %v", err)
	}
}

func TestEmoteIndexFetchesGlobalEmotesOnceAcrossChannels(t *testing.T) {
	lister := &fakeEmoteLister{
		global:  []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}},
		channel: map[string][]twitch.EmoteMetadata{"123": {{ID: "2", Name: "chanA"}}, "456": {{ID: "3", Name: "chanB"}}},
	}
	idx := NewEmoteIndex(lister)

	for _, channelID := range []string{"123", "456"} {
		if _, err := idx.Load(context.Background(), channelID); err != nil {
			t.Fatalf("Load(%q) error = %v", channelID, err)
		}
	}
	if lister.globalCalls != 1 {
		t.Fatalf("globalCalls = %d, want 1 (the global list is shared across channels)", lister.globalCalls)
	}
}

func TestEmoteIndexReturnedSliceDoesNotShareCache(t *testing.T) {
	lister := &fakeEmoteLister{global: []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}}
	idx := NewEmoteIndex(lister)

	first, err := idx.Load(context.Background(), "")
	if err != nil {
		t.Fatalf("first Load error = %v", err)
	}
	first[0].Name = "mutated"

	second, err := idx.Load(context.Background(), "")
	if err != nil {
		t.Fatalf("second Load error = %v", err)
	}
	if second[0].Name != "Kappa" {
		t.Fatalf("cached entry name = %q, want %q (caller mutation leaked into the cache)", second[0].Name, "Kappa")
	}
}

var errEmoteFetch = errors.New("emote fetch failed")

// blockingEmoteLister holds every fetch until release is closed or the
// fetch's own context ends, and counts the fetches it was asked for. With
// failFirst, the first fetch fails once released.
type blockingEmoteLister struct {
	calls     atomic.Int32
	release   chan struct{}
	failFirst bool
}

func newBlockingEmoteLister() *blockingEmoteLister {
	return &blockingEmoteLister{release: make(chan struct{})}
}

func (l *blockingEmoteLister) GetGlobalEmotes(ctx context.Context) ([]twitch.EmoteMetadata, error) {
	call := l.calls.Add(1)
	select {
	case <-l.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if l.failFirst && call == 1 {
		return nil, errEmoteFetch
	}
	return []twitch.EmoteMetadata{{ID: "1", Name: "Kappa"}}, nil
}

func (l *blockingEmoteLister) GetChannelEmotes(ctx context.Context, _ string) ([]twitch.EmoteMetadata, error) {
	return l.GetGlobalEmotes(ctx)
}

type emoteLoadResult struct {
	entries []EmoteEntry
	err     error
}

// startLoads runs callers concurrent Loads of the global list and returns
// the channel their results arrive on.
func startLoads(ctx context.Context, idx *EmoteIndex, callers int) <-chan emoteLoadResult {
	results := make(chan emoteLoadResult, callers)
	for range callers {
		go func() {
			entries, err := idx.Load(ctx, "")
			results <- emoteLoadResult{entries: entries, err: err}
		}()
	}
	return results
}

// TestEmoteIndexConcurrentMissesShareOneFetch is the NET-024 regression:
// lookups of one uncached key used to start one Helix fetch each.
func TestEmoteIndexConcurrentMissesShareOneFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lister := newBlockingEmoteLister()
		const callers = 8
		results := startLoads(t.Context(), NewEmoteIndex(lister), callers)
		synctest.Wait()
		close(lister.release)

		for range callers {
			got := <-results
			if got.err != nil || len(got.entries) != 1 {
				t.Fatalf("Load = (%#v, %v), want the one shared entry", got.entries, got.err)
			}
		}
		if calls := lister.calls.Load(); calls != 1 {
			t.Fatalf("fetches = %d, want 1 shared by %d concurrent lookups", calls, callers)
		}
	})
}

func TestEmoteIndexSharedFailureReachesEveryCallerAndIsNotCached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lister := newBlockingEmoteLister()
		lister.failFirst = true
		idx := NewEmoteIndex(lister)
		const callers = 4
		results := startLoads(t.Context(), idx, callers)
		synctest.Wait()
		close(lister.release)

		for range callers {
			if got := <-results; !errors.Is(got.err, errEmoteFetch) {
				t.Fatalf("Load error = %v, want the shared fetch's error", got.err)
			}
		}
		if calls := lister.calls.Load(); calls != 1 {
			t.Fatalf("fetches = %d, want 1 shared by %d concurrent lookups", calls, callers)
		}

		entries, err := idx.Load(t.Context(), "")
		if err != nil || len(entries) != 1 {
			t.Fatalf("Load after a failed fetch = (%#v, %v), want a fresh successful fetch", entries, err)
		}
		if calls := lister.calls.Load(); calls != 2 {
			t.Fatalf("fetches = %d, want 2 (a failed fetch must not be cached)", calls)
		}
	})
}

// TestEmoteIndexCanceledCallerDoesNotFailSharedFetch pins that the shared
// fetch runs detached from the caller that started it: that caller giving
// up must not fail the callers still waiting on the same fetch.
func TestEmoteIndexCanceledCallerDoesNotFailSharedFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lister := newBlockingEmoteLister()
		idx := NewEmoteIndex(lister)
		starterCtx, cancelStarter := context.WithCancel(t.Context())
		starter := startLoads(starterCtx, idx, 1)
		synctest.Wait()
		joiner := startLoads(t.Context(), idx, 1)
		synctest.Wait()

		cancelStarter()
		if got := <-starter; !errors.Is(got.err, context.Canceled) {
			t.Fatalf("canceled caller's Load error = %v, want context.Canceled", got.err)
		}
		close(lister.release)
		if got := <-joiner; got.err != nil || len(got.entries) != 1 {
			t.Fatalf("waiting caller's Load = (%#v, %v), want the shared entry", got.entries, got.err)
		}
		if calls := lister.calls.Load(); calls != 1 {
			t.Fatalf("fetches = %d, want 1 shared fetch", calls)
		}
	})
}

func TestEmoteIndexEndedContextStartsNoFetch(t *testing.T) {
	lister := newBlockingEmoteLister()
	close(lister.release)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := NewEmoteIndex(lister).Load(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("Load error = %v, want context.Canceled", err)
	}
	if calls := lister.calls.Load(); calls != 0 {
		t.Fatalf("fetches = %d, want 0 for a caller whose context had already ended", calls)
	}
}

func TestEmoteIndexBoundsChannelsAndPinsGlobal(t *testing.T) {
	now := time.Date(2026, 7, 12, 0, 0, 0, 0, time.UTC)
	channelEmotes := make(map[string][]twitch.EmoteMetadata, maxCachedEmoteChannels+10)
	for i := range maxCachedEmoteChannels + 5 {
		id := fmt.Sprintf("ch-%03d", i)
		channelEmotes[id] = []twitch.EmoteMetadata{{ID: id, Name: "emote_" + id}}
	}
	lister := &fakeEmoteLister{
		global:  []twitch.EmoteMetadata{{ID: "g1", Name: "Kappa"}},
		channel: channelEmotes,
	}
	idx := &EmoteIndex{Lister: lister, Now: func() time.Time { return now }}

	for i := range maxCachedEmoteChannels + 5 {
		now = now.Add(time.Second)
		id := fmt.Sprintf("ch-%03d", i)
		if _, err := idx.Load(context.Background(), id); err != nil {
			t.Fatalf("Load(%s) error = %v", id, err)
		}
	}

	if got, want := len(idx.entries), maxCachedEmoteChannels+1; got != want {
		t.Fatalf("len(entries) = %d, want %d (max %d channels + pinned global)", got, want, maxCachedEmoteChannels)
	}
	if _, ok := idx.entries[""]; !ok {
		t.Fatal("global key \"\" was evicted, want it pinned")
	}
	for i := range 5 {
		evicted := fmt.Sprintf("ch-%03d", i)
		if _, ok := idx.entries[evicted]; ok {
			t.Fatalf("oldest channel %q still cached after eviction", evicted)
		}
	}
	newest := fmt.Sprintf("ch-%03d", maxCachedEmoteChannels+4)
	if _, ok := idx.entries[newest]; !ok {
		t.Fatalf("newest channel %q was evicted", newest)
	}
	if lister.globalCalls != 1 {
		t.Fatalf("globalCalls = %d, want 1", lister.globalCalls)
	}

	// Advancing past TTL prunes expired channel entries on the next insert.
	now = now.Add(defaultEmoteIndexTTL + time.Minute)
	if _, err := idx.Load(context.Background(), "ch-000"); err != nil {
		t.Fatalf("Load(ch-000) after expiry error = %v", err)
	}
	if got := len(idx.entries); got != 2 {
		t.Fatalf("len(entries) after TTL expiry prune = %d, want 2 (global + fresh channel)", got)
	}
}
