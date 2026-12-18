package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

func chatHarnessWithMessages(t *testing.T, count int, mutate func(*config.Config)) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.ScrollbackLimit = 0
	if mutate != nil {
		mutate(&cfg)
	}
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.resize(100, 30)

	messages := make([]twitch.ChatMessage, count)
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	for i := range count {
		messages[i] = twitch.ChatMessage{
			ID:          fmt.Sprintf("m-%d", i),
			Channel:     "example",
			AuthorLogin: fmt.Sprintf("chatter%d", i%7),
			DisplayName: fmt.Sprintf("Chatter%d", i%7),
			AuthorColor: "#9146ff",
			Text:        fmt.Sprintf("message %d with enough text that it wraps across the column", i),
			Timestamp:   base.Add(time.Duration(i) * time.Second),
			Type:        twitch.MessageTypeChat,
		}
	}
	harnessSeedSettled(h, messages)
	return h
}

func chatModelWithMessages(t *testing.T, count int, mutate func(*config.Config)) shellModel {
	t.Helper()
	return chatHarnessWithMessages(t, count, mutate).m
}

// TestVisibleChatRowsMatchesFullRenderThenSlice pins the windowed viewport
// path to the behavior it replaced. chatView used to style every row and slice
// afterwards; it now styles only the window, and the two must agree at every
// scroll position or the optimization is a rendering bug.
func TestVisibleChatRowsMatchesFullRenderThenSlice(t *testing.T) {
	for _, layoutMode := range []string{"inline", "grouped", "compact"} {
		t.Run(layoutMode, func(t *testing.T) {
			h := chatHarnessWithMessages(t, 60, func(cfg *config.Config) {
				cfg.UI.MessageLayout = display.LayoutMode(layoutMode)
			})
			layout := harnessLayout(h)
			total := chatRowCount(h.m, layout)

			for _, offset := range []int{0, 1, 5, 17, total, total + 25} {
				harnessSetScroll(h, offset)
				want := visibleRows(h.chatRows(), layout.chat.contentHeight, offset)
				got := visibleChatRows(h.m, layout)
				if strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("layout=%s offset=%d: windowed rows differ from full render\n got %d rows\nwant %d rows",
						layoutMode, offset, len(got), len(want))
				}
			}
		})
	}
}

// TestChatRowCountMatchesChatRows guards the count used for scroll clamping.
// chatRowCount must equal len(chatRows) without the two paths drifting across
// filters, grouped layout, and reveals still in flight.
func TestChatRowCountMatchesChatRows(t *testing.T) {
	t.Run("backlog", func(t *testing.T) {
		for _, count := range []int{0, 1, 40} {
			assertChatRowCountMatchesRows(t, chatHarnessWithMessages(t, count, nil))
		}
	})
	t.Run("grouped", func(t *testing.T) {
		h := chatHarnessWithMessages(t, 40, func(cfg *config.Config) {
			cfg.UI.MessageLayout = display.LayoutGrouped
		})
		assertChatRowCountMatchesRows(t, h)
	})
	t.Run("mentions filter", func(t *testing.T) {
		h := chatHarnessWithMessages(t, 12, nil)
		h.m.settings.identity.Login = "viewer"
		h.messages()[1].Text = "hello @viewer"
		h.messages()[4].Text = "@viewer again"
		h.filters().Toggle(timeline.MessageFilterMentions)
		assertChatRowCountMatchesRows(t, h)
	})
	t.Run("grouped mentions", func(t *testing.T) {
		h := chatHarnessWithMessages(t, 12, func(cfg *config.Config) {
			cfg.UI.MessageLayout = display.LayoutGrouped
		})
		h.m.settings.identity.Login = "viewer"
		msgs := h.messages()
		msgs[2].Text = "@viewer"
		msgs[3].AuthorLogin = msgs[2].AuthorLogin
		msgs[3].DisplayName = msgs[2].DisplayName
		msgs[3].Text = "also @viewer"
		h.filters().Toggle(timeline.MessageFilterMentions)
		assertChatRowCountMatchesRows(t, h)
	})
	t.Run("filter hides everything", func(t *testing.T) {
		h := chatHarnessWithMessages(t, 8, nil)
		h.filters().Toggle(timeline.MessageFilterErrors)
		assertChatRowCountMatchesRows(t, h)
	})
	t.Run("reveals", func(t *testing.T) {
		assertChatRowCountMatchesRows(t, chatRowCountRevealHarness(t))
	})
}

func chatRowCountRevealHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	cfg.UI.MessageLayout = display.LayoutGrouped
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	h := newMockHarness(t, "example", cfg, clock)
	h.resize(100, 30)
	state := h.channel("example")
	state.timeline.seedSettled([]twitch.ChatMessage{{
		ID: "settled", Channel: "example", AuthorLogin: "alice", DisplayName: "Alice",
		Timestamp: clock.now, Type: twitch.MessageTypeChat, Text: "already here",
	}})
	state.timeline.dropReveals()
	incoming := mockIncomingMessage("example", "live", "still arriving from someone else")
	incoming.AuthorLogin = "bob"
	incoming.DisplayName = "Bob"
	cmd := h.send(chatArrived(incoming))
	if cmd == nil {
		t.Fatal("incoming fast message returned no reveal tick")
	}
	clock.Add(revealTickInterval)
	h.send(revealTickMsg{})
	if got := h.revealLen(); got == 0 {
		t.Fatal("reveal finished before the row-count check")
	}
	return h
}

func TestVisibleChatRowBlocksPointAtRetainedMessages(t *testing.T) {
	h := chatHarnessWithMessages(t, 3, nil)
	blocks := visibleChatRowBlocks(h.m, harnessLayout(h))
	messages := h.messages()
	if len(blocks) != len(messages) {
		t.Fatalf("blocks = %d, messages = %d", len(blocks), len(messages))
	}
	for index := range messages {
		if blocks[index].message != &messages[index] {
			t.Fatalf("block %d does not point at the retained message", index)
		}
	}
}

func assertChatRowCountMatchesRows(t *testing.T, h *shellHarness) {
	t.Helper()
	layout := harnessLayout(h)
	before := chatRowCount(h.m, layout)
	rows := h.chatRows()
	after := chatRowCount(h.m, layout)
	if before != len(rows) || after != len(rows) {
		t.Fatalf("chatRowCount = %d then %d, len(chatRows) = %d", before, after, len(rows))
	}
}

// TestChatRowCacheInvalidatesOnDeletion covers the one in-place mutation of a
// retained message: a moderator deleting it must not keep serving the cached
// pre-deletion rows.
func TestChatRowCacheInvalidatesOnDeletion(t *testing.T) {
	h := chatHarnessWithMessages(t, 5, nil)
	before := strings.Join(h.chatRows(), "\n")

	h.messages()[2].Deleted = true
	after := strings.Join(h.chatRows(), "\n")

	if before == after {
		t.Fatal("marking a message deleted did not change the rendered rows; the row cache is stale")
	}
}

// TestChatRowCacheInvalidatesOnResize covers the whole-cache invalidation
// path: width is part of the render params, not the per-message key.
func TestChatRowCacheInvalidatesOnResize(t *testing.T) {
	h := chatHarnessWithMessages(t, 5, nil)
	before := strings.Join(h.chatRows(), "\n")

	h.resize(140, 30)
	after := strings.Join(h.chatRows(), "\n")

	if before == after {
		t.Fatal("resizing did not change the rendered rows; the row cache ignored the width change")
	}
}

// TestChatRowCacheClearsWhenAnySettingChanges guards the whole-cache key
// against drifting from what render reads: changing any leaf of
// render.Settings, including the ones the app holds constant today, must
// re-render a cached message.
func TestChatRowCacheClearsWhenAnySettingChanges(t *testing.T) {
	message := twitch.ChatMessage{ID: "m-1", Text: "hello"}
	base := render.DefaultOptions(80)
	for _, leaf := range settingsLeaves(reflect.TypeFor[render.Settings](), nil, "") {
		t.Run(leaf.name, func(t *testing.T) {
			cache := newChatRowCache()
			renders := 0
			countRender := func() []render.Row { renders++; return nil }
			cache.rows(message, base, countRender)
			cache.rows(message, base, countRender)
			if renders != 1 {
				t.Fatalf("unchanged settings rendered %d times, want 1", renders)
			}

			changed := base
			changeLeaf(t, reflect.ValueOf(&changed.Settings).Elem().FieldByIndex(leaf.index))
			cache.rows(message, changed, countRender)
			if renders != 2 {
				t.Fatalf("changing %s served cached rows; the cache key misses it", leaf.name)
			}
		})
	}
}

type settingsLeaf struct {
	name  string
	index []int
}

// settingsLeaves lists every non-struct field reachable from typ, so a field
// added to a nested settings struct is covered without editing the test.
func settingsLeaves(typ reflect.Type, index []int, prefix string) []settingsLeaf {
	var leaves []settingsLeaf
	for i := range typ.NumField() {
		field := typ.Field(i)
		fieldIndex := append(slices.Clone(index), i)
		name := prefix + field.Name
		if field.Type.Kind() == reflect.Struct {
			leaves = append(leaves, settingsLeaves(field.Type, fieldIndex, name+".")...)
			continue
		}
		leaves = append(leaves, settingsLeaf{name: name, index: fieldIndex})
	}
	return leaves
}

// changeLeaf gives a settings field a different value. A field kind it does
// not know fails the test, so a new kind of setting gets a deliberate rule.
func changeLeaf(t *testing.T, field reflect.Value) {
	t.Helper()
	switch field.Kind() {
	case reflect.String:
		field.SetString(field.String() + "x")
	case reflect.Bool:
		field.SetBool(!field.Bool())
	case reflect.Int:
		field.SetInt(field.Int() + 1)
	case reflect.Pointer:
		// A set compares by identity: any new pointer is a new set.
		field.Set(reflect.New(field.Type().Elem()))
	default:
		t.Fatalf("no rule to change a %s setting", field.Kind())
	}
}

func TestRowCacheSeedSkipsRevealRerender(t *testing.T) {
	cache := newChatRowCache()
	message := twitch.ChatMessage{ID: "m-1", Text: "hello"}
	opts := render.DefaultOptions(40)
	seeded := []render.Row{{Fragments: []render.Fragment{{Text: "hello"}}}}
	cache.seed(message, opts, seeded)

	renders := 0
	got := cache.rows(message, opts, func() []render.Row {
		renders++
		return nil
	})
	if renders != 0 {
		t.Fatalf("seeded message rendered %d times, want 0", renders)
	}
	if len(got) != 1 || got[0].Fragments[0].Text != "hello" {
		t.Fatalf("rows = %#v, want the seeded row", got)
	}

	filled := newChatRowCache()
	filled.rows(message, opts, func() []render.Row { return seeded })
	wider := opts
	wider.Width = 80
	filled.seed(message, wider, []render.Row{{Fragments: []render.Fragment{{Text: "stale"}}}})
	kept := filled.rows(message, opts, func() []render.Row {
		t.Fatal("matching settings missed after a seed for other settings")
		return nil
	})
	if len(kept) != 1 || kept[0].Fragments[0].Text != "hello" {
		t.Fatalf("rows after rejected seed = %#v, want the original row", kept)
	}
}

func TestRowCacheIsPerChannel(t *testing.T) {
	set := newChannelStateSet([]string{"alpha", "beta"}, animationConfigFor("off"), nil, 4)
	alpha := set.ensure("alpha")
	beta := set.ensure("beta")
	alphaCache := alpha.timeline.rowCache
	betaCache := beta.timeline.rowCache
	if alphaCache == nil || betaCache == nil || alphaCache == betaCache {
		t.Fatal("each channel needs its own row cache")
	}
}

func TestRowCacheDropsTrimmedAndClearedMessages(t *testing.T) {
	set := newChannelStateSet([]string{"alpha"}, animationConfigFor("off"), nil, 4)
	state := set.ensure("alpha")
	for i := range 10 {
		id := fmt.Sprintf("m-%d", i)
		state.timeline.seedSettled(append(state.timeline.messages, twitch.ChatMessage{ID: id}))
		state.timeline.rowCache.entries[id] = chatRowCacheEntry{}
	}
	state.timeline.trimScrollback(4)
	for i := range 6 {
		id := fmt.Sprintf("m-%d", i)
		if _, ok := state.timeline.rowCache.entries[id]; ok {
			t.Fatalf("trimmed id %s still cached", id)
		}
	}
	for _, id := range []string{"m-6", "m-7", "m-8", "m-9"} {
		if _, ok := state.timeline.rowCache.entries[id]; !ok {
			t.Fatalf("kept id %s left the cache", id)
		}
	}
	state.timeline.Clear()
	if len(state.timeline.rowCache.entries) != 0 {
		t.Fatalf("chat clear left %d cache entries", len(state.timeline.rowCache.entries))
	}
}

func TestTrimScrollbackDropsOldestAndKeepsNewest(t *testing.T) {
	state := &channelState{name: "example"}
	for i := range 10 {
		state.timeline.seedSettled(append(state.timeline.messages, twitch.ChatMessage{ID: fmt.Sprintf("m-%d", i)}))
	}
	state.timeline.trimScrollback(4)

	if got := len(state.timeline.messages); got != 4 {
		t.Fatalf("len(messages) = %d, want 4", got)
	}
	if got, want := state.timeline.messages[0].ID, "m-6"; got != want {
		t.Fatalf("oldest retained = %q, want %q", got, want)
	}
	if got, want := state.timeline.messages[3].ID, "m-9"; got != want {
		t.Fatalf("newest retained = %q, want %q", got, want)
	}
}

func TestTrimScrollbackIsNoOpWhenUnlimitedOrUnderLimit(t *testing.T) {
	for _, limit := range []int{0, -1, 10} {
		state := &channelState{name: "example"}
		for i := range 10 {
			state.timeline.seedSettled(append(state.timeline.messages, twitch.ChatMessage{ID: fmt.Sprintf("m-%d", i)}))
		}
		state.timeline.trimScrollback(limit)
		if got := len(state.timeline.messages); got != 10 {
			t.Fatalf("limit=%d: len(messages) = %d, want 10", limit, got)
		}
	}
}

// TestApplyMessageTrimsInactiveChannel covers the buffer that grows without
// anyone looking at it: an inactive channel still accumulates every message.
func TestApplyMessageTrimsInactiveChannel(t *testing.T) {
	set := newChannelStateSet([]string{"first", "second"}, animationConfigFor("off"), nil, 3)
	for i := range 12 {
		set.applyMessage(twitch.ChatMessage{
			ID:      fmt.Sprintf("m-%d", i),
			Channel: "second",
			Text:    "hello",
		})
	}
	state := set.ensure("second")
	if got := len(state.timeline.messages); got != 3 {
		t.Fatalf("inactive channel retained %d messages, want 3", got)
	}
	if got, want := state.timeline.messages[0].ID, "m-9"; got != want {
		t.Fatalf("oldest retained = %q, want %q", got, want)
	}
}

// TestAppendStaticMessageTrimsTheActiveChannel covers the scrollback trim on
// the path messages actually arrive by.
//
// Every settled message is trimmed in one place, chatTimeline.AppendSettled.
// An inactive channel's message reaches it from channelStateSet.applyMessage,
// which TestApplyMessageTrimsInactiveChannel covers; this test covers the
// active channel's path, appendStaticMessage. Retained messages are
// re-rendered on every repaint, so an untrimmed active channel is the one that
// makes frame time grow without bound over a long stream -- the exact case the
// trim exists for.
func TestAppendStaticMessageTrimsTheActiveChannel(t *testing.T) {
	const limit = 3
	h := newMockHarness(t, "example", config.Config{}, nil)
	h.m.channels = newChannelStateSet(
		[]string{"example"}, h.m.motion.config, nil, limit)

	for i := range 12 {
		appendStaticMessage(&h.m, twitch.ChatMessage{
			ID:          fmt.Sprintf("m%d", i),
			Channel:     "example",
			AuthorLogin: "chatter",
			Text:        fmt.Sprintf("message %d", i),
		}, false)
	}

	got := h.messages()
	if len(got) != limit {
		t.Fatalf("retained %d messages, want the scrollback limit of %d", len(got), limit)
	}
	// Trimming drops from the head, keeping the newest history.
	for i, want := range []string{"m9", "m10", "m11"} {
		if got[i].ID != want {
			t.Errorf("message %d = %q, want %q: trimming must keep the newest", i, got[i].ID, want)
		}
	}
}
func TestNonpositiveScrollbackStaysBounded(t *testing.T) {
	for _, limit := range []int{0, -1} {
		state := &channelState{timeline: chatTimeline{messages: make([]twitch.ChatMessage, config.DefaultScrollbackLimit+500)}}
		state.timeline.trimScrollback(limit)
		if len(state.timeline.messages) != config.DefaultScrollbackLimit {
			t.Fatal(limit, len(state.timeline.messages))
		}
	}
}

func TestIdentityColorCacheClearsOnPaletteChangeAndAtCap(t *testing.T) {
	palette := theme.DefaultPalette()
	cache := newChatRowCache()
	first := cachedIdentityColor(cache, "alice", palette)
	if cachedIdentityColor(cache, "alice", palette) != first {
		t.Fatal("cached identity color changed for the same palette")
	}

	nord := theme.Presets()["nord"]
	if nord == palette {
		t.Fatal("nord matches the default palette, so a palette change is invisible")
	}
	cache.identityColors["alice"] = "stale"
	got := cachedIdentityColor(cache, "alice", nord)
	want := theme.IdentityColor("alice", []string{nord.Background, nord.Surface}, nord.Foreground)
	if got != want {
		t.Fatalf("after palette change = %q, want %q", got, want)
	}

	capped := newChatRowCache()
	for i := range identityColorCap {
		cachedIdentityColor(capped, fmt.Sprintf("user-%d", i), palette)
	}
	if len(capped.identityColors) != identityColorCap {
		t.Fatalf("len = %d, want %d", len(capped.identityColors), identityColorCap)
	}
	cachedIdentityColor(capped, "overflow", palette)
	if len(capped.identityColors) != 1 {
		t.Fatalf("len after cap = %d, want 1 (cleared, then the new key)", len(capped.identityColors))
	}
	if _, ok := capped.identityColors["overflow"]; !ok {
		t.Fatal("overflow key missing after the cap clear")
	}
}

// TestStyledLinesFollowTheBlockKey pins the painted-line memo: one key per
// message, a slot per row, and a new key releasing every line painted with
// the old one.
func TestStyledLinesFollowTheBlockKey(t *testing.T) {
	cache := newChatRowCache()
	message := twitch.ChatMessage{ID: "m-1", Text: "hi"}
	opts := render.DefaultOptions(40)
	cache.seed(message, opts, []render.Row{{}, {}})
	wide := styledBlockKey{rowWidth: 40, background: "#111111", rail: "#222222"}
	cache.storeStyled("m-1", wide, 0, "row 0")
	cache.storeStyled("m-1", wide, 1, "row 1")
	cache.storeStyled("m-1", wide, 2, "past the rows")
	if line, ok := cache.lookupStyled("m-1", wide, 1); !ok || line != "row 1" {
		t.Fatalf("lookupStyled(row 1) = (%q, %v), want (row 1, true)", line, ok)
	}
	if _, ok := cache.lookupStyled("m-1", wide, 2); ok {
		t.Fatal("a row the entry does not hold was cached")
	}
	narrow := wide
	narrow.rowWidth = 30
	cache.storeStyled("m-1", narrow, 0, "narrow row 0")
	if _, ok := cache.lookupStyled("m-1", wide, 1); ok {
		t.Fatal("the old key still serves a line after a new key painted")
	}
	if _, ok := cache.lookupStyled("m-1", narrow, 1); ok {
		t.Fatal("row 1 kept its old line under the new key")
	}
	if got := cache.entries["m-1"].styled.lines; !slices.Equal(got, []string{"narrow row 0", ""}) {
		t.Fatalf("styledLines = %q, want only the new key's line", got)
	}
}

// TestRowCacheEntryStaysInline keeps the entry within the 128 bytes a Go map
// stores inline. A larger value is allocated on its own for every message,
// which cost the busy-one workload about 2% of its frame time.
func TestRowCacheEntryStaysInline(t *testing.T) {
	if size := unsafe.Sizeof(chatRowCacheEntry{}); size > 128 {
		t.Fatalf("chatRowCacheEntry is %d bytes, want at most 128", size)
	}
}
