# Lane: render

Scope: `internal/render`, `internal/theme`, `internal/animation`, `internal/emoji`, `internal/textsafe`, and the app code that calls them: `internal/app/chat_row_cache.go`, `gradient.go`, `animated_text.go`, and the chat-row pipeline inside `internal/app/shell.go` (lines 1043-1071, 1428-1672, 1755-2014, 2545-2653).

Verification pass: an adversarial re-check of the first reviewer's findings. I opened every cited location again. Every count and contrast number below was recomputed:
- Contrast: a scratch copy of `theme/palette.go`, `presets.go` and `tokens.go`, using theme's own `contrastRatio`.
- uniseg widths: `github.com/rivo/uniseg v0.4.7`, the version in `go.mod`.
- Allocation claims: `go build -gcflags=-m`.

`go vet` and `go tool staticcheck` are clean on all five lane packages (I ran both).

## Summary

**State.** The packages compile clean and are well commented, and their dependency direction is mostly sound: `theme` is stdlib-only, `emoji` and `textsafe` are leaves, and `render` imports `theme`, `emoji`, `textsafe`, `twitch` and lipgloss. The main structural debt:

1. **God file.** `render/message.go` (869 lines) mixes eight concerns. Splitting it is purely mechanical (UI-001).
2. **Misplaced config vocabulary.** The value lists live in UI packages (`render.LayoutModes`, `render.BadgeModes`, `animation.Modes`). As a result `internal/doctor` links `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2` only to validate strings (verified with `go list -deps ./internal/doctor`). `internal/cli` imports `internal/app` anyway, so the cost there is only conceptual (UI-002).
3. **`animation` holds three contexts.** The chat reveal queue (needs `render`), chrome text effects (need `theme`) and a Bubble Tea clock adapter live in one package (UI-003).
4. **No home for author identity.** The "who is the author" rule is written in at least six places with three different precedence orders (UI-030, new).
5. **No home for the chat-row pipeline.** It lives in `shell.go`, mixed with unrelated view code (UI-032, new; coordinate with the app lane's A10 split).
6. **`render` bypasses the token layer.** It reads raw `Palette` fields and does color math per fragment instead of using `theme.Tokens` (UI-019).

**Performance.** Baseline: `docs/tui-performance.md` profile. `visibleChatRowBlocks` takes about 28% CPU and 55% of allocations, Lip Gloss 33% CPU, ANSI width 19%. The idle `quiet-many` case renders 10.3 views/s.
- **UI-031 (new, missed).** `visibleChatRowBlocks` copies every retained `twitch.ChatMessage` (about 400 B each by field count) into a fresh `[]chatRowBlock` on every call. It is called from `View` and from every `chatRowCount`, `maxScrollOffset`, `completeReveals` and `appendStaticMessage`. This is the most direct explanation of the 55% allocation share.
- **UI-004.** The row-cache key includes `AuthorMeta.Now` truncated to the minute, so the whole retained backlog (up to 2,000 messages per channel) re-renders at every minute boundary.
- **UI-005.** The cache-invalidation key is a hand-copied mirror of `render.Options`.
- **UI-006.** Reveal frames are rebuilt with quadratic string concatenation on every call.
- **UI-007.** The 100 ms frame clock repaints even when the only moving thing is on a 200 ms or slower cadence.
- **UI-008.** `theme.For` is re-derived at 22 call sites.
- **UI-009.** The identity color is recomputed twice per visible row per frame, plus once per group header.
- **UI-010.** Styled row strings are never cached, and `Row.Width()` is measured twice per row.
- **UI-016 (downgraded).** The emoji classifier allocates only on hits, not per grapheme as first claimed: the compiler keeps the `[]rune` on the stack. It still does the work twice for each emoji.

**Accessibility, recomputed over all 57 presets.**
- **Muted (UI-011).** Muted is drawn as information text (timestamp, reply quote, "[message deleted]", author meta). It is below 4.5:1 on Background in 21 presets and below 3:1 in 6. On Surface: below 4.5 in 28, below 3 in 13. The first review said "below 3:1 in 9", which was wrong: dracula, monokai and btop measure 3.03-3.04.
- **Faint (UI-012).** Faint is used for status text and is below 3:1 on Surface in all 57 presets (maximum 2.51, toxic).
- **Emote chip and semantic text (UI-013).** The emote chip is below 4.5 in 15 presets. Success text on Background is below 4.5 in 6, Warning in 4.
- **SoftBadge and Selection (UI-014).** SoftBadge is below 4.5 for at least one Kind in 54 presets. Foreground on Selection is below 4.5 in 7.
- **Emoji classifier (UI-015).** Text-presentation symbols (★ ✓ © ™ ♪ ▶, ☺︎ with FE0E, 🄰) are classified as emoji and drawn as 2-cell highlighted chips. uniseg measures all of them as width 1.

**Duplication and smells.** Cell arithmetic is copied six or more times (UI-017). The tab bar has its own sanitizer (UI-018). There are near-duplicate helpers (UI-020), dead or over-exposed API (UI-021), stale comments (UI-022), a hidden `time.Now()` (UI-026), and two implementations of the grouping rule (UI-028).

**PLAN.md status.**
- **A20** (measure before optimizing): the profile exists, but the hotspots it names are open: UI-031, UI-004, UI-006, UI-010.
- **A16** (doc drift on the graphics path): partly open. Image and lipgloss-v1 wording remains (UI-022).
- **A10** (split `shell.go`): open. The chat-row slice is UI-032.
- **A18** (reuse `textsafe`): holds in `render`. `app/tabs.go` still keeps its own sanitizer (UI-018).
- **§2** (`render/message.go` 869 lines): open (UI-001).
- **§9** ("split shared ... values from UI theme/animation concerns", PLAN.md:783): open (UI-002, UI-003).

No finding in this lane needs a new dependency.

**Recommended order.**
1. Pins: UI-029 benchmarks plus the UI-001 golden test.
2. UI-001, then UI-002, UI-030 and UI-032.
3. Performance: UI-031, UI-004, UI-010, UI-006, UI-009.
4. Tokens and contrast: UI-019, then UI-011, UI-012, UI-013, UI-014.
5. Everything else.

## Findings

### UI-001 — render/message.go is a god file (options, author identity, prefix budget, timestamps, body tokenizer, asset refs)

- **Severity:** high
- **Category:** god-file
- **Effort:** M
- **Locations:**
  - `internal/render/message.go:21-156` (AuthorMeta, Options, AssetOptions, emote/emoji highlight)
  - `internal/render/message.go:158-182` (Rows)
  - `internal/render/message.go:184-274` (username fragments, authorMetaFragments, humanizeDuration)
  - `internal/render/message.go:276-439` (prefix consts, timestampWidth, prefixDecorations, chooseDecorations, messagePrefix, firstMessageFragment)
  - `internal/render/message.go:441-713` (messageContent, deleted/reply/notice/body, normalizedFragments, emoteFragment, emojiFragment, emoteFragmentRef, emoteFallbackFragments, splitTextFragments)
  - `internal/render/message.go:715-806` (usernameColor, displayAuthor, avatar fallback, initials)
  - `internal/render/message.go:808-844` (relativeTimestampWindow, timestampText, relativeMessageAge)
  - `internal/render/message.go:846-869` (emoteAssetRef, emojiAssetRef)
  - `internal/render/message_test.go` (792 lines, 25 `Test*` funcs)
- **Evidence:** 869 lines, the largest file in the package. The next largest are `badges.go` at 269 and `wrap.go` at 216. PLAN.md §2 (line 71) lists it among the largest files.
- **Problem:** Divergent Change. A badge budget change, a timestamp format change, an EventSub fragment change and an emoji asset-ID change all edit the same file. A reviewer cannot tell from the file list which concern a diff touches, and the test file mirrors the sprawl.
- **Recommendation (Move Function only; same package; no exported API change; one commit per step; run `go test ./internal/render/...` after each):**
  1. Pin first. Add `internal/render/golden_test.go` that runs `Rows` over a table:
     - layouts: inline, grouped, compact;
     - widths: 8, 24, 40, 80;
     - messages: plain, action, notice, system, deleted, reply, first-message, IRC emote range, EventSub fragments (mention, emote, emoji, bits), emoji text, CJK text, a mention inside an email address.
     Use a fixed `AuthorMeta{Now: fixed}` and a fixed `time.Local` (set `time.Local = time.UTC` in the test). Serialize each row as `Plain()` plus `Kind`, `Style` and `WidthCells` per fragment into `testdata/rows.golden`, with an `-update` flag. Every later step must keep this file byte-identical.
  2. `timestamp.go`: `relativeTimestampWindow`, `timestampText`, `relativeMessageAge`, `humanizeDuration`, `timestampWidth`.
  3. `author.go`: `AuthorMeta` with `empty()` and `now()`, `displayAuthor`, `usernameColor`, `usernameFragment`, `usernameFragmentWithColor`, `avatarFallbackFragment`, `avatarFallbackFragmentWithColor`, `avatarFallbackText`, `initials`, `authorMetaFragments`.
  4. `prefix.go`: the consts `firstMessageMark`, `messageSeparator`, `actionSeparator`, `actionMark`, plus `prefixDecorations`, `chooseDecorations`, `(prefixDecorations).width`, `messagePrefix`, `firstMessageFragment`.
  5. `body.go`: `messageContent`, `deletedFragment`, `replyFragments`, `noticeFragments`, `bodyFragments`, `normalizedFragments`, `emoteFragment`, `emojiFragment`, `emoteFallbackFragments`, `splitTextFragments`. These build fragments, so they belong here and not in assets.go.
  6. `assets.go`: `emoteAssetKind`, `emoteFragmentRef`, `emoteAssetRef`, `emojiAssetRef`. In the same step move `badgeAssetKind`, `badgeAssetID` and `badgeAssetRef` out of `badges.go`.
  7. `options.go`: `Options`, `DefaultOptions`, `layout()`, `badgeMode()`, `AssetOptions`, `FallbackAssetOptions`, `withFallbackWidths`, `emoteHighlightBlend`, `emoteHighlight`, `emojiHighlight`. Extract the head of `Rows` (lines 160-169) into `func (o Options) normalized() Options`.
  8. Rename what is left of `message.go` to `rows.go` (`Rows`, `defaultWidth`, `minimumRenderWidth`).
  9. Split `message_test.go` along the same seams: `author_test.go`, `prefix_test.go`, `body_test.go`, `timestamp_test.go`, `assets_test.go`.
  10. Stop condition: no file in `internal/render` over about 300 lines, and each file has one reason to change. Verify with `go vet ./internal/render/... && go test ./internal/render/... && wc -l internal/render/*.go`.
- **Target:** `internal/render/{rows,options,author,prefix,body,timestamp,assets}.go`
- **Depends on:** UI-029 (golden test, step 1)
- **Skills:** code-perfection, refactoring-guru, code-complete
- **Initial-review ref:** PLAN.md §2 (largest files), §10 A20

### UI-031 — visibleChatRowBlocks copies the whole retained backlog by value on every call, and it is called several times per Update (new)

- **Severity:** high
- **Category:** performance
- **Effort:** M
- **Locations:**
  - `internal/app/shell.go:368-383` (`chatRowBlock` holds `message twitch.ChatMessage` by value)
  - `internal/app/shell.go:1515-1559` (`visibleChatRowBlocks`)
  - `internal/app/shell.go:1488-1498` (`chatRowCount`)
  - `internal/app/shell.go:2077-2085` (`maxScrollOffset`)
  - `internal/app/shell.go:2404-2442` (`completeReveals`, `appendStaticMessage`: two `chatRowCount` calls each)
  - `internal/app/shell.go:1047-1071` (`visibleChatRows`)
  - `internal/app/mouse.go:138`
  - `internal/app/shell.go:2627-2653` (`authorMeta`, called per message)
  - `internal/twitch/messages.go:50-89` (`ChatMessage`)
- **Evidence:**
  - Line 1519 runs `blocks := make([]chatRowBlock, 0, len(active.messages)+len(active.activeOrder))`, and line 1524 runs `blocks = append(blocks, chatRowBlock{message: message})` for every visible retained message.
  - `ChatMessage` has 15 string fields, 4 slices, a `time.Time`, a pointer, a map and scalars. That is about 400 B by field count (estimate; confirm with `unsafe.Sizeof`). At the 2,000-message default (`config.DefaultScrollbackLimit`, config.go:147) one call allocates and copies roughly 0.9 MB.
  - For every message the loop also calls `m.authorMeta`, which calls `activeChannelState()` and `metricsNow()` and does a roster lookup, plus one `rowCache.rows` map lookup.
  - Callers: View (via `visibleChatRows`), `chatRowCount`, which `clampScroll`/`maxScrollOffset` run on every scroll, `completeReveals` (twice per completed reveal while scrolled), `appendStaticMessage` (twice when preserving the view), and mouse hit-testing.
  - `docs/tui-performance.md:55` attributes about 55% of allocation to `visibleChatRowBlocks`.
- **Problem:** The row cache (UI-004/005) avoids re-wrapping, but the pipeline still rebuilds an O(backlog) slice of large structs on every call, several times per Update. The cost grows with retained history and channel activity, which is exactly the busy case.
- **Recommendation:**
  1. Pin: run the existing `BenchmarkView` and `BenchmarkMaxScrollOffset` (`internal/app/render_bench_test.go:47,62`) with `-benchmem` and record the baseline. Existing shell tests pin row output.
  2. Change `chatRowBlock.message` to `*twitch.ChatMessage`.
     - Backlog messages: in `visibleChatRowBlocks` use `&active.messages[i]` (iterate by index).
     - Animating messages: map values are not addressable, so copy each into a small local `[]twitch.ChatMessage` sized `len(activeOrder)` first, then take addresses.
     - This is safe because blocks never outlive the call. All four callers (`shell.go:1058,1492,1506`, `mouse.go:138`) use them locally, and nothing appends to `active.messages` while the blocks are alive.
     - Update the 7 non-test `block.message` uses in `shell.go`, and the `chatRowBlock{message: ...}` literals in `message_group_test.go`, `display_toggles_test.go` and `visual_polish_test.go`.
  3. Hoist the per-call invariants out of the loop. Compute `now := m.metricsNow().Truncate(time.Minute)` and `state` once, and change `authorMeta` to `authorMetaAt(state, now, message)`.
  4. Give `chatRowCount` a count-only path. It needs neither the `rows` slices nor the copied messages: walk `active.messages` and the reveal frames, add `len(rows)` from the cache plus separators, and allocate nothing. Keep `chatRowBlockCount` semantics identical by sharing the separator rule through `assignChatAuthorGroups` logic. Pin with a test that `chatRowCount == len(chatRows)` across filters, grouped layout and reveals.
  5. Re-run the benchmarks and `scripts/profile-tui.py`, and record before/after in `docs/tui-performance.md`.
- **Target:** `internal/app/shell.go` (or `internal/app/chat_rows.go` after UI-032)
- **Depends on:** none (pairs with UI-032)
- **Skills:** performance-engineering, performance-optimization, code-complete
- **Initial-review ref:** PLAN.md §10 A20; docs/tui-performance.md:55

### UI-004 — Row cache keys on AuthorMeta.Now truncated to the minute, so every minute boundary re-renders the entire retained backlog

- **Severity:** high
- **Category:** performance
- **Effort:** S
- **Locations:**
  - `internal/app/chat_row_cache.go:63-94` (`entry.meta == meta` at line 80)
  - `internal/app/shell.go:2627-2653` (`authorMeta`; line 2632 `now := m.metricsNow().Truncate(time.Minute)`, set even for authors with no roster entry, lines 2635/2643)
  - `internal/app/shell.go:1544-1557`
  - `internal/render/message.go:808-844`
  - `internal/render/message.go:220-253`
- **Evidence:**
  - `visibleChatRowBlocks` renders every visible retained message, not just the viewport.
  - `timestampText` only uses `now` when the message is younger than `relativeTimestampWindow` (5 min, line 813).
  - `authorMetaFragments` only uses `now` when `FollowKnown && !FollowsSince.IsZero()` or `!FirstSeen.IsZero()`.
  - Yet `Now` is part of the cache comparison for every entry.
- **Problem:** Once a minute every entry misses at once, and `render.Rows` reruns for the whole backlog (2,000 per channel in the benchmark). Most messages render byte-identically because they are older than 5 minutes and have no follow/seen data. The result is a periodic frame-time and allocation spike, which the cache was built to prevent.
- **Recommendation:**
  1. Pin: an app test that fills the cache with 500 messages timestamped 10+ minutes in the past and no roster entries. Wrap `renderRows` in a counting closure (or add a `misses int` field to `chatRowCache` for tests), advance `frames.lastFrameAt` by 61 s, call `visibleChatRowBlocks`, and assert 0 misses. A second case: a message 2 minutes old must miss once.
  2. In render (`timestamp.go` after UI-001) add `func (m AuthorMeta) CacheEpoch(msg twitch.ChatMessage) time.Time`. It returns the zero time when nothing time-relative will render, that is all of:
     - `msg.Timestamp` is zero, or `m.Now.Sub(msg.Timestamp)` is negative or at least `relativeTimestampWindow`;
     - and not (`FollowKnown && !FollowsSince.IsZero()`);
     - and `FirstSeen.IsZero()`.
     Otherwise it returns `m.Now` truncated to the coarsest unit any displayed duration needs:
     - minute when the message is under 5 min old, or any meta duration is under 1 h;
     - hour when the smallest meta duration is under 24 h;
     - else day (`humanizeDuration` only changes per day or coarser past 24 h).
     Document that it must change whenever `timestampText` or `authorMetaFragments` change.
  3. In `chatRowCache.rows` compare a key: a copy of `meta` with `Now` replaced by `meta.CacheEpoch(message)`. Store that key in the entry, not the raw meta.
  4. Keep passing the full `meta` (with real `Now`) to the render closure.
  5. Verify: `go test ./internal/app/... ./internal/render/...`, plus `BenchmarkView` before and after.
- **Target:** `internal/app/chat_row_cache.go`, `internal/render/timestamp.go`
- **Depends on:** UI-001 (file placement only)
- **Skills:** performance-engineering, code-perfection
- **Initial-review ref:** PLAN.md §10 A20; docs/tui-performance.md profile

### UI-006 — Reveal frames are rebuilt with quadratic string concatenation on every visibleChatRowBlocks call

- **Severity:** high
- **Category:** performance
- **Effort:** M
- **Locations:**
  - `internal/animation/reveal.go:162-180` (`Frame`)
  - `internal/animation/reveal.go:298-305` (`Queue.Frames`)
  - `internal/animation/reveal.go:86-95`, `336-355` (`Units`, `fragmentUnits`)
  - `internal/render/fragment.go:101-111` (`Row.Append`, line 107 `r.Fragments[last].Text += fragment.Text`)
  - `internal/app/shell.go:1526`
  - `internal/app/shell.go:31` (`mockRevealDelay = 20 * time.Millisecond`)
- **Evidence:**
  - `Frame` calls `rows[unit.Row].Append(unit.Fragment)` once per visible grapheme unit. Consecutive same-style plain-text units merge through `+=`, so a run of k clusters copies O(k²) bytes.
  - `Queue.Frames` allocates a new map and calls `Frame` for every queued item (`defaultMaxQueued = 32`).
  - `Frames()` runs inside `visibleChatRowBlocks` (shell.go:1526), so it runs once per View and once per `chatRowCount` (UI-031 lists the callers).
  - busy-animated allocates 514.2 MB/s (`docs/tui-performance.md:42`).
  - The first review's claim that "Done sequences clone on every Frame" is minor: `Queue.Advance` removes done items, so the `Done()` branch at 167-168 runs about once per message via `completedReveal`.
- **Problem:** During busy animated chat each tick rebuilds every in-flight partial message from scratch, several times per Update, with quadratic copying inside each text run. The cost grows with message length times queue depth.
- **Recommendation:**
  1. Pin:
     - `BenchmarkSequenceFrame` (one 500-character plain message, `visibleUnits` at 50% and 100%) and `BenchmarkQueueFrames32` in `internal/animation/bench_test.go`, with `b.ReportAllocs()`;
     - a table test asserting that `Frame()` output (fragments and texts) at `visibleUnits` 0, 1, 7, half and all equals the current implementation's output for rows that mix plain text, styled atomic fragments and multiple rows.
  2. Change `RevealUnit` to positions: `type revealUnit struct{ row, frag, end int }`, where `end` is a byte offset into `rows[row].Fragments[frag].Text` (`end == len(Text)` for atomic units). `Units` and `RevealUnit` have no production callers outside the package; only `reveal_test.go` uses them (lines 92, 115, 168-172, 364). Unexport them (UI-021) and update those tests.
  3. New `Frame()`: for each row, copy the whole fragments up to the boundary fragment, then append the boundary fragment with `Text = Text[:end]` (a substring, no copy) and `WidthCells = 0`. That is O(fragments) per frame, not O(bytes²). It keeps today's rule of zeroing `WidthCells` for partial units (`fragmentUnits` line 351).
  4. Memoize: cache `lastFrame []render.Row` and `lastVisible int` on `Sequence`, and return the cached slice when `visibleUnits` is unchanged. Document the returned rows as read-only; app never mutates them, so verify by grepping for writes to `block.rows[`.
  5. In app, call `Frames()` once per `visibleChatRowBlocks` (already the case) and rely on step 4 for repeated calls within one Update.
  6. Re-run the benchmarks and the busy-animated profile.
- **Target:** `internal/animation/reveal.go` (or `internal/reveal/reveal.go` after UI-003)
- **Depends on:** UI-029 (benchmarks)
- **Skills:** performance-engineering, refactoring-guru
- **Initial-review ref:** docs/tui-performance.md busy-animated; PLAN.md §10 A20

### UI-010 — Styled row strings are rebuilt every frame, and terminalRowString measures Row.Width() twice

- **Severity:** high
- **Category:** performance
- **Effort:** M
- **Locations:**
  - `internal/render/fragment.go:152-158` (`TerminalStringWithBackground`)
  - `internal/render/fragment.go:187-205` (`renderFragment`: a fresh `lipgloss.NewStyle()` plus up to five setters per fragment)
  - `internal/render/fragment.go:133-136` (`Row.Width` walks fragments with uniseg)
  - `internal/app/shell.go:1786-1798` (`terminalRowString`: `row.Width()` at 1790 and 1794)
  - `internal/app/shell.go:1812-1844` (`messageRowString`: two more `lipgloss.NewStyle()` renders per row for rail and icon)
  - `internal/app/chat_row_cache.go:29-34` (the entry stores `[]render.Row`, not strings)
- **Evidence:** Profile: Lip Gloss style rendering 33% CPU, ANSI width 19% (`docs/tui-performance.md:55`). Every visible row is re-styled on every View even when the row cache hits.
- **Problem:** The cache keeps the cheap half (wrapping) and repeats the expensive half (SGR styling and width measurement) every frame. A non-animating row's styled output depends only on (row, content width, background, rail color, icon color, glyph), and all of those are stable between frames for non-animating blocks.
- **Recommendation:**
  1. Pin: a golden test on `messageRowString` output for a few representative blocks (first row, middle row, last row, animating, notice) at widths 10, 20 and 60.
  2. In `terminalRowString` compute `w := row.Width()` once. Behavior-neutral; do it first.
  3. Add `styled map[styledRowKey]string` to `chatRowCacheEntry`, with `type styledRowKey struct{ row, rowWidth int; background, rail string; groupEnd bool }`. In `styleChatRowWindow`, for non-animating blocks with a non-empty `message.ID`, look up and fill this map around the `messageRowString` call. The map dies with the entry, so it is invalidated by the same rules (params, meta, continuesGroup, deleted). Keep animating blocks uncached.
  4. Do not add a global style memo (`sync.Map`) in render. Step 3 removes the per-frame work for the steady state, and a global mutable cache in a library package is unneeded complexity (YAGNI).
  5. Optional, only if the profile still shows width at the top after step 3: have `wrap`/`appendWrappedFragments` record the row width they already track (`used`) in an unexported `Row.width` field returned by `Width()` when set. `Append` must keep it current, and any code that writes `Row.Fragments` directly must reset it. Grep `\.Fragments = \|\.Fragments\[` across the repo before choosing this.
  6. Re-run `BenchmarkView` and the profile.
- **Target:** `internal/app/chat_row_cache.go`, `internal/app/shell.go` (`terminalRowString`, `styleChatRowWindow`)
- **Depends on:** UI-009 (rail and background computed per block), UI-031
- **Skills:** performance-engineering
- **Initial-review ref:** docs/tui-performance.md profile; PLAN.md §10 A20

### UI-011 — Muted carries information text (timestamp, reply, deleted, author meta) but is below 4.5:1 in 21 presets, and tests exclude it

- **Severity:** high
- **Category:** accessibility
- **Effort:** S
- **Locations:**
  - `internal/theme/palette_test.go:60-65` (exclusion comment: "Muted is deliberately excluded")
  - `internal/render/message.go:383-390` (timestamp)
  - `internal/render/message.go:458-468` (deleted)
  - `internal/render/message.go:472-487` (reply)
  - `internal/render/message.go:245-252` (author meta)
  - `internal/render/layout.go:139-145` (grouped timestamp)
  - `internal/theme/tokens.go:47-50` (`Muted` token is the raw palette Muted)
- **Evidence:** Recomputed with theme's own `contrastRatio` over all 57 presets.
  - Muted on Background: below 4.5 in 21, below 3.0 in 6. Examples: nord 1.69, one-dark 2.32, solarized-light 2.48, solarized-dark 2.79.
  - Muted on Surface: below 4.5 in 28, below 3.0 in 13. Examples: nord 1.36, solarized-light 2.33, solarized-dark 2.42.
  - Correction: the first review listed dracula, monokai and btop as failing 3:1. They measure 3.03-3.04.
- **Problem:** The test exclusion keeps upstream scheme identity for decorative color, which is a fair choice for borders and glyphs. But `render` draws text the reader needs in Muted: when a message arrived, who it replies to, that a moderator removed it. On those presets that text is close to invisible, which fails WCAG 1.4.3 for normal text.
- **Recommendation:**
  1. In `theme/palette.go` add `func readableTint(base, toward string, against []string, minRatio float64) string`. It returns `base` canonicalized when it already meets `minRatio` against every entry of `against`. Otherwise it returns the first `Mix(base, toward, k/10)` for k = 1..10 that meets it, else `toward`. Reuse `parseHexColor` and `contrastRatio`. Invalid hex returns `base` (matches the package's degrade rule).
  2. Add a token `MutedText string` to `theme.Tokens`, set in `For` to `readableTint(p.Muted, p.Foreground, []string{p.Background, p.Surface}, minimumTextContrast)`. Leave `Muted` unchanged for borders, tracks and decoration.
  3. Have render draw timestamp, deleted, reply and author-meta in `MutedText` through the stylesheet from UI-019. Before UI-019 lands, call `theme.For(opts.Palette).MutedText` once in `Options.normalized()` and store it in an unexported field.
  4. Add `TestTokensMutedTextIsReadable`: `MutedText` at least 4.5 on Background and Surface for every preset.
  5. CHANGELOG entry: presets that already pass keep their exact Muted.
  6. Verify: `go test ./internal/theme/... ./internal/render/...`. The UI-001 golden changes only for the failing presets; regenerate it deliberately in this commit.
- **Target:** `internal/theme/tokens.go`, `internal/theme/palette.go`, `internal/render/styles.go`
- **Depends on:** UI-019 (preferred carrier), UI-001
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** PLAN.md §14 UI v2 follow-up

### UI-012 — Faint is used for status text but is below 3:1 on Surface in all 57 presets

- **Severity:** high
- **Category:** accessibility
- **Effort:** S
- **Locations:**
  - `internal/theme/tokens.go:51-53` (doc: "separators, track glyphs, hint text"), `tokens.go:94` (`Faint: Mix(p.Muted, p.Background, 0.45)`)
  - `internal/app/shell.go:964` (status detail `" - " + active.status.Detail`)
  - `internal/app/shell.go:967,969` (`focus=… animation=…`)
  - `internal/app/shell.go:996` (twi's own vitals in `statusMetricRuns`)
  - `internal/app/shell.go:1713` (help `": "`)
  - `internal/app/components.go:94-97` (`separatorRun`, decorative)
- **Evidence:** Faint on Surface over 57 presets: maximum 2.51 (toxic), nord 1.08, solarized-light 1.49, solarized-dark 1.50. Line 972 draws these runs on `tokens.Surface`.
- **Problem:** Connection status detail (useful when diagnosing a disconnect), focus and animation state, and the vitals cannot be read on any shipped theme.
- **Recommendation:**
  1. Add a token `HintText = readableTint(p.Muted, p.Foreground, []string{p.Surface, p.Background}, 4.5)` (helper from UI-011). If that equals `MutedText`, alias it, but keep the separate role name.
  2. Keep `Faint` for non-text decoration only: separators and track glyphs. Raise it to the non-text 3:1 bar with `readableTint(Mix(p.Muted, p.Background, 0.45), p.Foreground, []string{p.Surface}, 3.0)`.
  3. Switch shell.go:964, 967, 969 and 996 to `tokens.HintText`. Keep `separatorRun` (components.go:96), the joining space at shell.go:985, and the help separator at 1713 on `Faint`.
  4. Fix the token doc at tokens.go:51-53 so "hint text" moves to `HintText`.
  5. Add tests in `tokens_test.go`: `HintText` at least 4.5 and `Faint` at least 3.0 on Surface for every preset.
- **Target:** `internal/theme/tokens.go`, `internal/app/shell.go` (status line)
- **Depends on:** UI-011
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** PLAN.md §14

### UI-002 — Display-preference vocabulary (layout, badge, motion mode) lives in UI packages, so doctor links Bubble Tea and Lip Gloss to validate strings

- **Severity:** medium
- **Category:** boundary
- **Effort:** S
- **Locations:**
  - `internal/render/layout.go:9-53`
  - `internal/render/badges.go:10-40`, `135-139`
  - `internal/animation/reveal.go:29-45`
  - `internal/doctor/doctor.go:458`, `470`, `473`
  - `internal/cli/setup.go:47`
  - `internal/config/config.go:23-29`
  - `internal/app/shell.go:2561-2572` (`animationConfigFor`)
  - `internal/app/shell.go:2477`, `internal/app/gradient.go:13,17`, `internal/app/composer.go:262,266` (raw-string mode comparisons)
- **Evidence:**
  - `go list -deps ./internal/doctor` includes `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2`, reached only through `animation.Modes()` and `render.LayoutModes()`/`BadgeModes()`.
  - `config.go:23-26` documents the split ("published by their owner: render.LayoutModes, render.BadgeModes, animation.Modes").
  - `shellModel.animationMode` is a raw `string` compared to `string(animation.ModeOff)` 9 times in app.
  - `cli` also imports `internal/app`, so the cost there is conceptual only.
- **Problem:** These are user-preference values in the settings language. Today the dependency points the wrong way: config validation depends on terminal-rendering packages. Mode normalization exists in three places (`NormalizeLayoutMode`, `NormalizeBadgeMode`, and `animationConfigFor` plus `Config.withDefaults`), and app keeps the motion mode as an untyped string (Primitive Obsession).
- **Recommendation:**
  1. Create the leaf package `internal/display` (stdlib only, plus `doc.go`) holding:
     - `type LayoutMode string` with its consts, `DefaultLayoutMode`, `LayoutModes()` and `NormalizeLayoutMode` (moved verbatim from render/layout.go:9-53);
     - `type BadgeMode string` with its consts, `DefaultBadgeMode`, `BadgeModes()` and `NormalizeBadgeMode`;
     - `type MotionMode string` with `MotionOff`, `MotionReduced`, `MotionFast`, `MotionModes()` and `NormalizeMotionMode(string) MotionMode` (default fast, matching `animationConfigFor`).
  2. In render keep aliases so no caller breaks: `type LayoutMode = display.LayoutMode`, `const LayoutInline = display.LayoutInline`, and so on, plus forwarding `LayoutModes`/`NormalizeLayoutMode`/`BadgeModes`/`NormalizeBadgeMode`. In animation: `type Mode = display.MotionMode` and `const ModeOff = display.MotionOff`, and so on.
  3. Point `doctor/doctor.go:458,470,473` and `cli/setup.go:47` at `display.*`. Update the comment at `config.go:23-26`.
  4. Replace `animationConfigFor`'s switch with `cfg.Mode = display.NormalizeMotionMode(mode)`.
  5. Change `shellModel.animationMode` to `display.MotionMode`, and replace the 9 `== string(animation.ModeOff)` comparisons with typed comparisons.
  6. Add `internal/doctor/deps_test.go`, which runs `go list -deps` through `os/exec` (skip when `go` is not on PATH), or a simpler import-graph assertion via `golang.org/x/tools/go/packages` if it is already a dependency (it is not; prefer exec). Assert that the result has no `charm.land/` entries.
  7. When callers have moved, delete the aliases in a follow-up commit.
- **Target:** `internal/display` (new)
- **Depends on:** none
- **Skills:** code-perfection, refactoring-guru, api-and-interface-design
- **Initial-review ref:** PLAN.md §9 (line 783: "split shared auth/channel/history values from UI theme/animation concerns")

### UI-003 — internal/animation bundles three bounded contexts: reveal queue, chrome text effects, Bubble Tea frame clock

- **Severity:** medium
- **Category:** god-package
- **Effort:** M
- **Locations:**
  - `internal/animation/reveal.go:1-465`
  - `internal/animation/text.go:1-481`
  - `internal/animation/clock.go:1-29`
  - `internal/animation/doc.go:1-6`
  - `internal/app/command_palette.go:115`
- **Evidence:**
  - `go list`: animation imports `charm.land/bubbletea/v2` (clock.go), `internal/render` (reveal.go) and `internal/theme` (text.go).
  - There are two package doc comments: reveal.go:1-11 and doc.go:1-5.
  - The reveal queue is reused for the command palette (`animation.NewSequence(paletteLinesToRows(lines), ...)`).
  - 8 non-test app files import animation, plus `cli/setup.go` and `doctor/doctor.go` (only for `Modes()`).
- **Problem:** Each part changes for a different reason: reveal follows render's Row model, text effects follow design tokens, and the clock is a framework adapter. Importing the package for `Modes()` drags in all three. The two package comments disagree on scope.
- **Recommendation:**
  1. After UI-002, move `clock.go` (`FrameMsg`, `ScheduleFrame`, `DefaultFrameInterval`) into `internal/app/frame_clock.go`. Only app uses it, and it is the only tea import. Keep `FrameElapsed` in animation (text effects use it) or move it to app (only `animated_text.go:29` calls it). Move `clock_test.go` with it.
  2. Move `reveal.go` into a new package `internal/reveal`: `Sequence`, `NewSequence`, `Queue`, `NewQueue`, `Config`, `DefaultConfig`, `Clock`, `CompletedReveal`, `CompletionReason` plus its consts, `EnqueueResult`, `AdvanceResult`. `Mode` comes from `display.MotionMode`. Migrate the importers in the same PR (`channel_state.go`, `command_palette.go`, `shell.go`, `mock_source.go`, tests). Move `reveal_test.go` with it.
  3. `internal/animation` keeps `TextFrame`, `TextConfig`, `TextCell`, `TextEffect`, `TextDone`, `FrameElapsed`, and depends on `theme` only.
  4. Keep one package comment per package (doc.go), and drop the image wording (UI-022).
  5. Verify: `go list -deps ./internal/animation | grep charm` is empty, then `go test ./internal/... `.
- **Target:** `internal/reveal` (new), `internal/animation` (effects only), `internal/app/frame_clock.go`
- **Depends on:** UI-002
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** PLAN.md §9 (line 783)

### UI-005 — chatRenderParams copies render.Options by hand: Shotgun Surgery and an incomplete invalidation key

- **Severity:** medium
- **Category:** smell
- **Effort:** S
- **Locations:**
  - `internal/app/chat_row_cache.go:9-22`
  - `internal/app/shell.go:1561-1574`
  - `internal/app/shell.go:2574-2594`
  - `internal/render/message.go:56-75`, `119-127`
- **Evidence:**
  - shell.go:1561: "chatRenderParams mirrors the non-message inputs of renderOptions".
  - The key leaves out `Assets.AvatarWidthCells`, `BadgeWidthCells`, `EmoteWidthCells` and `EmojiWidthCells`, which render reads (message.go:362, 574, 592; badges.go:192-230). They are constant today (`FallbackAssetOptions()`), so the bug is latent.
  - Every field of `render.Options` is comparable.
- **Problem:** Adding a render option means three edits. Forgetting the third leaves rows silently stale.
- **Recommendation:**
  1. In render (options.go after UI-001), split `Options` into:
     - `type Settings struct{ Width int; Palette theme.Palette; Assets AssetOptions; Layout LayoutMode; Badges BadgeMode; FullUsername, HighlightEmotes bool }`
     - `type MessageContext struct{ ContinuesGroup bool; Meta AuthorMeta }`
     - `type Options struct{ Settings; MessageContext }`
     Field access (`opts.Width`) still works through promotion. Promoted fields cannot be used in composite literals, so update the two literals: `render/message.go:79` (`DefaultOptions`) and `render/layout_test.go:270`. `grep -rn 'render\.Options{\|[^a-zA-Z]Options{' internal` finds no others.
  2. Delete `chatRenderParams` and the `shellModel.chatRenderParams` method. The cache stores `params render.Settings` and compares `c.params != opts.Settings`. Build `opts` once per `visibleChatRowBlocks` call and pass `opts.Settings`.
  3. Test: a table that mutates each `Settings` field through reflection (`reflect.ValueOf(&s).Elem().Field(i)`) and asserts the cache clears.
  4. `go test ./internal/render/... ./internal/app/...`.
- **Target:** `internal/render/options.go`, `internal/app/chat_row_cache.go`
- **Depends on:** UI-001
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** PLAN.md §10 A10

### UI-007 — The 100 ms frame clock repaints even when the fastest visible motion runs at 200 ms or slower

- **Severity:** medium
- **Category:** performance
- **Effort:** M
- **Locations:**
  - `internal/app/shell.go:2472-2482` (`scheduleFrameTick`; comment: "runs continuously ... whenever animation is enabled")
  - `internal/animation/clock.go:12` (`DefaultFrameInterval = 100 * time.Millisecond`)
  - `internal/app/gradient.go:12-21` (rail phase changes every 200 ms fast / 400 ms reduced)
  - `internal/app/status_metrics.go:262-264` (pulse: 500 ms)
  - `internal/app/composer.go:258-270` (cursor: 500 ms / 1 s)
  - `internal/animation/text.go:455-481` (text-effect steps 45-200 ms)
  - `internal/app/shell.go:1149-1186` and `internal/app/splash.go:159,169` (the only text-effect users: empty state and splash)
- **Evidence:** `quiet-many` (animation fast) runs 10.3 views/s at 5.9% CPU, vs `quiet-one` (off) at 0.3 views/s and 0.4% (`docs/tui-performance.md:39-40`). Once the chat pane has messages and no splash, palette or empty state is visible, the fastest moving element is the focused-pane gradient rail at 200 ms. Every second tick then repaints identical output, three of four in reduced mode.
- **Problem:** An idle TUI with messages on screen repaints at twice the needed rate (four times in reduced mode). The first review said the clock "never stops"; it cannot fully stop while a focused rail animates, but its interval can follow what is on screen.
- **Recommendation:**
  1. Add `func (m shellModel) frameInterval() time.Duration`:
     - 45 ms while the command palette typewriter is mid-reveal;
     - the text-effect step (`defaultTextStep`, exported as `animation.Step(effect, mode)`) while the splash or the empty state is visible;
     - otherwise the gradient period (200 ms fast, 400 ms reduced).
     Keep `0` (do not schedule) for `MotionOff`, and also for reduced mode with no visible motion once UI-024 lands.
  2. `scheduleFrameTick` uses `animation.ScheduleFrame(m.frameInterval())`.
  3. Re-arming already happens on each `FrameMsg`, so the interval is picked per tick.
  4. Check that FPS sampling (`advanceFrame` → `frameTimestamps`) and `sampleResourceUsage` tolerate a 200 ms cadence, and update any status label that assumes 10 fps.
  5. Pin: app tests that assert `frameInterval()` is 200 ms for "messages present, fast, nothing else animating", 45 ms with the palette open, and the step value with the splash visible.
  6. Re-run `scripts/profile-tui.py` and record quiet-many views/s in `docs/tui-performance.md`.
- **Target:** `internal/app/frame_clock.go` (see UI-003), `internal/app/gradient.go`
- **Depends on:** UI-003 (file placement only)
- **Skills:** performance-engineering, frontend-ui-engineering
- **Initial-review ref:** docs/tui-performance.md quiet-many

### UI-009 — Author identity color is recomputed twice per visible row per frame, plus once per group header

- **Severity:** medium
- **Category:** performance
- **Effort:** S
- **Locations:**
  - `internal/app/shell.go:1812-1844` (`messageRowString`, per row)
  - `internal/app/shell.go:1860-1870` (`messageGroupBackground`)
  - `internal/app/shell.go:1876-1888` (`messageRailColor`)
  - `internal/app/shell.go:1893-1906` (`messageAuthorColor`)
  - `internal/app/shell.go:1948-1958` (separator header)
  - `internal/render/layout.go:129-135` (grouped header calls `usernameColor` twice)
  - `internal/render/message.go:374-377`
  - `internal/theme/palette.go:222-267`
- **Evidence:**
  - `messageRowString` runs for every visible row, and each run calls `messageGroupBackground` and `messageRailColor`. Each of those calls `IdentityColor` and `Mix`, and both depend only on the block.
  - In grouped layout, render computes the color twice: once through `avatarFallbackFragment` at layout.go:132 and once through `usernameFragment` at layout.go:134. The inline path shares it on purpose (message.go:374-377). The render-side cost only applies on a row-cache miss.
  - Correction: `IdentityColor` does not allocate the hasher, the byte slice or the slices. `go build -gcflags=-m` reports fnv inlined and devirtualized, the conversion zero-copy, and `make`/literals not escaping. The cost is CPU: up to 4 candidates × 2 backgrounds × 2 `relativeLuminance` (3 `math.Pow` each), plus `canonicalHex` → `fmt.Sprintf`, and `strings.ToLower` when there are uppercase letters.
- **Problem:** One rule computed per row instead of per block, on every frame. The render fix was applied to one path only (Oddball Solution).
- **Recommendation:**
  1. Add `background, rail string` to `chatRowBlock`. Fill them once per block at the top of the block loop in `styleChatRowWindow` (shell.go:1449). Change `messageRowString(block, …)` to read `block.background`/`block.rail` and remove its two calls. The separator (1953) reuses the same author color, so cache `authorColor string` on the block as well.
  2. In `render/layout.go:groupedHeaderFragments`, compute `color := usernameColor(msg, opts.Palette)` once and call `avatarFallbackFragmentWithColor`/`usernameFragmentWithColor`.
  3. Add `identityColors map[string]string` to the pointer-held `chatRowCache` (shared across model copies). Key it by identity, cap it at 4,096 entries (clear when full), and clear it when params change. `messageAuthorColor` consults it.
  4. Benchmark: `BenchmarkIdentityColor` in `internal/theme/bench_test.go`, plus `BenchmarkView` before and after.
- **Target:** `internal/app/shell.go` (or `internal/app/chat_rows.go` after UI-032), `internal/render/layout.go`
- **Depends on:** UI-030 (single identity rule), UI-032 (placement)
- **Skills:** performance-engineering, refactoring-guru
- **Initial-review ref:** new

### UI-013 — Emote chip and semantic message text use raw palette colors with no contrast check

- **Severity:** medium
- **Category:** accessibility
- **Effort:** M
- **Locations:**
  - `internal/render/message.go:93-117` (`emoteHighlight`, `emojiHighlight`; comment at 100-102 claims "legible in every preset")
  - `internal/render/message.go:570-599` (`emoteFragment`, `emojiFragment`)
  - `internal/render/message.go:430-439` (first-message mark, Success)
  - `internal/render/message.go:492-504` (notice, Warning)
  - `internal/render/message.go:546-555` (bits, Warning)
- **Evidence:** Recomputed over 57 presets.
  - Success on `Mix(Surface, Accent, 0.22)` (the chip): below 4.5 in 15 presets. Examples: zenburn 1.72, rose-pine 1.84, catppuccin-latte 2.02, solarized-light 2.19, solarized-dark 3.05.
  - Success on Background (chip off): below 4.5 in 6. Examples: catppuccin-latte 2.96, solarized-light 2.97, rose-pine 3.38.
  - Warning on Background: below 4.5 in 4. Examples: rose-pine-dawn 2.05, catppuccin-latte 2.31, solarized-light 2.98.
- **Problem:** The code claims legibility it does not deliver on several ported themes. WCAG counts bold text as large from 14 pt, and terminal size is unknown, so 4.5:1 is the safe floor.
- **Recommendation:**
  1. Add theme tokens built with `readableTint` (UI-011): `EmoteChip` (`Mix(Surface, Accent, 0.22)`), `EmoteOnChip` (Success tinted toward Foreground until it reaches 4.5 on EmoteChip), `EmojiChip`, `SuccessText`, `WarningText` (each against Background and Surface).
  2. render uses these through the UI-019 stylesheet instead of `opts.Palette.Success`/`Warning` and `theme.Mix`.
  3. Fix the comment at message.go:99-102.
  4. Add `TestEveryRenderedPairIsReadable` in render: for every preset, render a fixture message with every fragment kind, and for each fragment with text assert `contrast(fg, bg or row background) >= 4.5`. Export a test helper `theme.Contrast(a, b string) float64` (small, pure, documented).
- **Target:** `internal/theme/tokens.go`, `internal/render/styles.go`
- **Depends on:** UI-011, UI-019
- **Skills:** frontend-design, frontend-ui-engineering
- **Initial-review ref:** PLAN.md §14

### UI-014 — SoftBadge, Selection and the neutral on-color are never contrast-checked; AccentSoft/Selection and OnInfo/OnAccent are duplicate derivations

- **Severity:** medium
- **Category:** accessibility
- **Effort:** S
- **Locations:**
  - `internal/theme/tokens.go:84-114` (lines 97 and 112 are the same `Mix(p.Surface, p.Accent, 0.25)`; lines 98 and 110 are the same `ContrastCorrectedForeground(p.Foreground, p.Accent, p.Background)`)
  - `internal/theme/tokens.go:139-161`
  - `internal/app/shell.go:1020-1025` (`badgeTextRun` soft variant)
  - `internal/app/components.go:221-223`, `265-267` (picker selected rows)
  - `internal/app/theme_settings.go:226`
- **Evidence:** SoftBadge (kind hue on `Mix(Surface, hue, 0.18)`): the minimum over Neutral/Accent/Success/Warning/Error is below 4.5 in 54 of 57 presets (nord 1.28, catppuccin-latte 1.88, rose-pine-dawn 1.89). Foreground on Selection is below 4.5 in 7 presets (solarized-dark 2.99, zenburn 3.42, solarized-light 3.56).
- **Problem:** The LIVE/REC dim beat and selected picker rows can be unreadable. The duplicated derivations can drift apart silently.
- **Recommendation:**
  1. In `For`: `accentWash := Mix(p.Surface, p.Accent, 0.25)`, then `AccentSoft: accentWash, Selection: accentWash`. Compute `onAccent` once and use it for both `OnAccent` and `OnInfo`.
  2. `SoftBadge(kind)` foreground becomes `readableTint(color, t.Text, []string{bg}, 4.5)`. Precompute it in `For` into an unexported `soft [KindInfo+1][2]string` so the call is a lookup.
  3. Add `SelectionText = readableTint(p.Foreground, <black or white, whichever contrasts more>, []string{Selection}, 4.5)` and use it in components.go:223/267 and theme_settings.go.
  4. Extend `TestForOnColorsAreReadable` (tokens_test.go) to cover SoftBadge for every Kind, SelectionText on Selection, and `OnColor(KindNeutral)` on `Color(KindNeutral)`.
- **Target:** `internal/theme/tokens.go`
- **Depends on:** UI-011 (helper)
- **Skills:** frontend-design, code-perfection
- **Initial-review ref:** PLAN.md §14

### UI-015 — The emoji classifier treats text-presentation symbols as emoji and draws them as 2-cell highlighted chips

- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:**
  - `internal/emoji/emoji.go:113-152` (`isBase` accepts all of 0x2600-0x27BF and 0x1F000-0x1FAFF, plus ©, ®, ™, ‼ and others)
  - `internal/emoji/emoji.go:80`, `166-168` (FE0E skipped like FE0F)
  - `internal/render/message.go:702-706`
  - `internal/render/message.go:588-599` (`EmojiWidthCells` = 2, chip background, atomic in wrap)
- **Evidence:**
  - By the code path: ★ (U+2605), ✓ (U+2713), ♪, ▶ (U+25B6), ⚔, © (U+00A9), ™ (U+2122), 🄰 (U+1F130) and ☺ followed by FE0E all pass `isStandardCluster` as single-base clusters.
  - uniseg v0.4.7 widths: all of these are 1. ☺+FE0F, ❤+FE0F, 😀, 🀄, ⚡, ✨, 👍🏽 and 🇺🇦 are 2.
  - Note: uniseg reports keycap `1️⃣` as width 1, so a width test must not be applied to keycaps.
- **Problem:** Ordinary typography ("Product™", "©2024", "✓ done", "♪") gets padded to 2 cells, chip-highlighted, and wrapped as an atomic unit. FE0E is the sender explicitly asking for text presentation, and it is ignored.
- **Recommendation:**
  1. Pin: a table test in `emoji_test.go`.
     - Expect `IsCluster == false` for `★`, `✓`, `©`, `™`, `☺︎`, `🄰`, `❤` (bare, text-default).
     - Expect true for `☺️`, `❤️`, `😀`, `⚡`, `👍🏽`, `🇺🇦`, `1️⃣`, `#⃣`, `👨‍👩‍👧`.
  2. In `isStandardCluster`, after the keycap and flag checks:
     - if any rune is FE0E, return false;
     - if the cluster is a single base rune (optionally followed by FE0F), accept it only when FE0F is present or `uniseg.StringWidth(cluster) == 2`. uniseg widens Emoji_Presentation and FE0F sequences. That makes `emoji` import uniseg, which render already depends on, so there is no new module.
     - Multi-rune modifier and ZWJ sequences stay as they are.
  3. UX note for the PR: bare ❤ (text-default) stops being a chip, while ❤️ stays a chip. That matches Unicode presentation defaults.
  4. Regenerate the UI-001 golden only if its fixtures contain such symbols, and review the diff.
- **Target:** `internal/emoji/emoji.go`
- **Depends on:** none
- **Skills:** code-perfection, test-driven-development
- **Initial-review ref:** new

### UI-017 — Terminal cell arithmetic is written six or more times across render, app and animation

- **Severity:** medium
- **Category:** duplication
- **Effort:** M
- **Locations:**
  - `internal/render/text.go:15-93` (`fitCells`, `truncateCells`, `takeCells`, `graphemeStrings`, `textWidth`)
  - `internal/app/shell.go:1755-1776` (`fitLine`: pad or cut, no ellipsis)
  - `internal/app/splash.go:222-239` (`revealDisplayCells`, line for line the same as `render.takeCells`)
  - `internal/app/composer.go:163-185` (`tailDisplayCells`)
  - `internal/app/tabs.go:190-192` (`truncateDisplayWidth` = `fitLine` + `TrimRight`)
  - `internal/app/components.go:311-322` (`splitCells`)
  - `internal/animation/text.go:170-181` (`textClusters`)
- **Evidence:** 11 non-test app files import `github.com/rivo/uniseg` directly. The render helpers are unexported, so app had to copy them.
- **Problem:** The rule "never split a grapheme, count in cells, drop a wide cluster that would cross the limit" is copied around. A fix for one edge case lands in only one copy.
- **Recommendation:**
  1. Create the leaf package `internal/termtext` (stdlib + uniseg) with:
     - `Width(s string) int`
     - `Take(s string, cells int) string`
     - `TakeTail(s string, cells int) string`
     - `Fit(s string, cells int) string` (pad or cut, no ellipsis; today's `fitLine`)
     - `FitEllipsis(s string, cells int) string` (today's `fitCells` with `truncateCells`)
     - `Truncate(s string, cells int) string` (`truncateCells`)
     - `Clusters(s string) iter.Seq2[string, int]` (cluster and width, no slice allocation)
  2. Pin: `termtext_test.go`, a shared table covering ASCII, CJK, ZWJ family, flag, combining accent, a wide cluster at the boundary, and limit ≤ 0.
  3. Move the bodies from `render/text.go`. Keep the unexported render wrappers for one commit, then inline them.
  4. Replace the app copies one file per commit: `fitLine` → `termtext.Fit`, `revealDisplayCells` → `termtext.Take`, `tailDisplayCells` → `termtext.TakeTail`, `truncateDisplayWidth` → `strings.TrimRight(termtext.Fit(...), " ")`. The existing app tests pin behavior.
  5. `animation.textClusters` iterates `termtext.Clusters`.
  6. Verify: `go test ./internal/...`, and `grep -ln rivo/uniseg internal/app/*.go` shrinks.
- **Target:** `internal/termtext` (new)
- **Depends on:** none
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** new

### UI-019 — render bypasses the design-token layer: per-fragment color math and repeated style literals

- **Severity:** medium
- **Category:** ddd
- **Effort:** M
- **Locations:**
  - `internal/theme/tokens.go:32-34` ("Nothing in the app package should name a Palette field for a layered or blended surface")
  - `internal/render/message.go:103-117` (`theme.Mix` per emote and emoji fragment)
  - `internal/render/message.go:533-541`, `692-699` (duplicate mention style)
  - `internal/render/message.go:245-252`, `480-487` (duplicate Muted+Italic style)
  - `internal/render/badges.go:60-69` (`color func(theme.Palette) string` plus five accessor funcs)
- **Evidence:**
  - `emoteHighlight()` runs `theme.Mix(o.Palette.Surface, o.Palette.Accent, 0.22)` for every emote fragment, and `emojiHighlight()` for every emoji: hex parse plus `fmt.Sprintf` each time.
  - The mention literal `{Foreground: Accent, Bold: true}` appears twice.
  - The muted-italic literal appears twice.
- **Problem:** render is the chat-presentation adapter of the theme design system, yet it consumes raw palette primitives. The contrast fixes in UI-011/013 would otherwise have to be made in several places, and the blending runs per fragment instead of once per theme.
- **Recommendation:**
  1. Add `internal/render/styles.go`: `type styleSheet struct{ text, mention, emote, emoji, notice, bits, firstMessage, deleted, reply, meta, timestamp, action, separator FragmentStyle }` and `func newStyleSheet(t theme.Tokens, p theme.Palette, highlight bool) styleSheet`. Fill it with exactly today's values (byte-identical golden).
  2. Build it once in `Rows` after `normalized()`. Pass it as an unexported field on the normalized `Options` (`opts.styles`) so internal builder signatures do not change. Replace the literals with `opts.styles.X`.
  3. Let the caller supply tokens: add `Tokens theme.Tokens` to `render.Settings` (UI-005). When it is zero, `normalized()` computes `theme.For(Palette)`. App passes its stored tokens (UI-008).
  4. Badge colors: replace `color func(theme.Palette) string` with `kind theme.Kind` in `badgeStyles`, resolve through `tokens.Color(kind)`, and delete `paletteError`, `paletteSuccess`, `paletteAccent`, `paletteWarning` and `paletteMuted`.
  5. The UI-001 golden must stay byte-identical. Token value changes (UI-011/013) land in later commits.
- **Target:** `internal/render/styles.go`
- **Depends on:** UI-001, UI-005
- **Skills:** refactoring-guru, code-perfection, frontend-design
- **Initial-review ref:** new

### UI-030 — "Author identity" has no home in the domain: six or more ad hoc implementations with three different precedence orders (new)

- **Severity:** medium
- **Category:** ddd
- **Effort:** S
- **Locations:**
  - `internal/render/message.go:715-724` (`usernameColor`: login → display → ID)
  - `internal/app/shell.go:1615-1625` (`chatGroupIdentityOf`: login → ID → display → message ID)
  - `internal/app/shell.go:1635-1646` (`chatAuthorGroupKey`: same order, string form)
  - `internal/app/shell.go:1893-1906` (`messageAuthorColor`: login → display, none for notice/system)
  - `internal/app/shell.go:2637-2640` (`authorMeta`: login → display)
  - `internal/app/roster.go:134-137` (login → display)
  - `internal/render/message.go:726-740` (`displayAuthor`: display → login → notice/system/unknown)
  - `internal/app/shell.go:1930-1935` (`messageGroupAuthorLabel`: display → login)
  - `internal/app/activity.go:100-106` (`cheerActivityText`: display → login → "someone")
  - `internal/twitch/messages.go:50` (`ChatMessage` has no methods)
- **Evidence:**
  - A message with an `AuthorID` but no login or display name groups by ID (shell.go:1616). Its username is colored by ID in render (message.go:721). But it gets no rail or background tint, because `messageAuthorColor` returns "" (1902-1903).
  - Grouping trims whitespace. `usernameColor` does not trim before `IdentityColor`, which trims internally.
- **Problem:** Two ubiquitous-language concepts, "author key" (stable identity used for grouping, color and roster) and "author label" (what to print), are re-derived in every caller with drifting rules. Each new feature (history, automation, filters) adds another copy.
- **Recommendation:**
  1. Pin current behavior: a table test in app and render over (login only, ID only, display only, all three, whitespace-only login, notice, system, anonymous) that records today's group key, color identity and label.
  2. In `internal/twitch/messages.go` (domain) add:
     - `func (m ChatMessage) AuthorKey() string`: trimmed, lowercased; login → ID → display; "" when none.
     - `func (m ChatMessage) AuthorLabel() string`: display → login; "" when none.
     - `func (m ChatMessage) HasAuthor() bool`: false for notice and system.
     Document each in one line.
  3. Replace the callers one per commit:
     - `chatGroupIdentityOf` → `{kind:'a', value: m.AuthorKey()}`, with the message-ID fallback kept local;
     - `messageAuthorColor` → `HasAuthor() && AuthorKey()`;
     - `usernameColor` → `AuthorKey()`;
     - `authorMeta` and `roster.observeMessage` → `AuthorKey()`, but only if the roster is keyed by lowercased login today; check `roster.lookup` normalization first;
     - labels → `AuthorLabel()` with the local fallback ("unknown", "someone").
  4. Behavior change to approve in the PR: for login-less messages, color identity moves from display-first to ID-first. Twitch IRC and EventSub always carry a login for chat, so this only affects synthetic and system rows; the step-1 table shows the exact diff.
  5. `chatAuthorGroupKey` becomes deletable (UI-028).
- **Target:** `internal/twitch/messages.go`, callers in `internal/app` and `internal/render`
- **Depends on:** none
- **Skills:** code-perfection, refactoring-guru, domain-modeling
- **Initial-review ref:** PLAN.md §9 (dependency direction); new

### UI-032 — The chat-row presentation pipeline lives inside shell.go with unrelated view code (new; coordinate with app lane A10)

- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:**
  - `internal/app/shell.go:1043-1084` (`visibleChatRows`, `chatWindowStart`)
  - `internal/app/shell.go:1428-1672` (`styleChatRowWindow`, `chatRowCount`, `chatRows`, `visibleChatRowBlocks`, `chatRenderParams`, `assignChatAuthorGroups`, `chatGroupIdentity*`, `chatAuthorGroupKey`, `messageVisibleForState`, `chatRowBlockCount`, `chatRowBlockRowCount`)
  - `internal/app/shell.go:1786-2014` (`terminalRowString`, `backgroundStyledLine`, `messageRowString`, `messageGroupBackground`, `messageRailColor`, `messageAuthorColor`, `railGlyph`, `messageGroupAuthorLabel`, `messageGroupSeparatorString`, `messageGroupPlainRuleString`, `messageGroupHeaderString`)
  - `internal/app/shell.go:2545-2653` (`refreshActiveRevealRows`, `renderOptions`, `messageRenderOptions`, `continuesActiveGroup`, `authorMeta`)
  - `internal/app/shell.go:368-383` (`chatRowBlock`)
- **Evidence:** `shell.go` is 2,912 lines. About 520 of them form one cohesive "chat transcript view" (blocks → grouping → rows → styled strings) that every performance finding in this lane edits (UI-004, 005, 009, 010, 031).
- **Problem:** Divergent Change in the largest file of the repo. Performance and DDD fixes to the transcript view collide with unrelated shell edits.
- **Recommendation (Move Function only; one commit per file; `go test ./internal/app/...` after each):**
  1. `internal/app/chat_blocks.go`: `chatRowBlock`, `visibleChatRowBlocks`, `chatRowCount`, `chatRows`, `visibleChatRows`, `chatWindowStart`, `chatRowBlockCount`, `chatRowBlockRowCount`, `messageVisibleForState`, `renderOptions`, `messageRenderOptions`, `authorMeta`, `refreshActiveRevealRows`.
  2. `internal/app/chat_grouping.go`: `assignChatAuthorGroups`, `chatGroupIdentity`, `chatGroupIdentityOf`, `chatGroupIdentityEqual`, `chatAuthorGroupKey`, `continuesActiveGroup`.
  3. `internal/app/chat_row_paint.go`: `styleChatRowWindow`, `terminalRowString`, `backgroundStyledLine`, `messageRowString`, `messageGroupTint`, `messageRailTint`, `messageGroupBackground`, `messageRailColor`, `messageAuthorColor`, `railGlyph`, `messageGroupAuthorLabel`, `messageGroupSeparatorString`, `messageGroupPlainRuleString`, `messageGroupHeaderString`.
  4. Keep `chat_row_cache.go` as is.
  5. Move the matching tests out of `shell_test.go` into `chat_blocks_test.go`, `chat_grouping_test.go` and `chat_row_paint_test.go`.
  6. Coordinate with the app lane plan. If the app lane already assigns these ranges, follow its file names; the function lists above stay valid.
- **Target:** `internal/app/chat_blocks.go`, `chat_grouping.go`, `chat_row_paint.go`
- **Depends on:** none (do before UI-031/009/010 to keep diffs small)
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** PLAN.md §10 A10

### UI-008 — Design tokens and gradients are re-derived on every View: theme.For at 22 call sites, gradients per row and label

- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:**
  - `internal/app/components.go:33-36` (`tokens()` returns `theme.For(m.theme)`)
  - `internal/app/pane.go:22-24` (`canvasBackground()` derives the full token set to read `Canvas`)
  - `internal/theme/tokens.go:84-114`
  - `internal/theme/palette.go:116-118` (`canonicalHex` uses `fmt.Sprintf`)
  - `internal/app/pane.go:44` (`SeamlessGradient(…, 12)` per focused pane per View)
  - `internal/app/shell.go:1876-1886`
  - `internal/animation/text.go:240-282`
  - `internal/app/gradient.go:62-82`
  - theme assignment sites: `internal/app/shell.go:515`, `overlay.go:49`, `theme_settings.go:43,71,109`
- **Evidence:**
  - 22 non-definition references to `m.tokens()`/`canvasBackground()`/`theme.For(` in non-test app files, 13 of them `canvasBackground()`.
  - `For` does 1 `Darken`, 9 `Mix` and 5 `ContrastCorrectedForeground` calls, each ending in `fmt.Sprintf`.
  - Not singled out in the profile, so this is low severity. It does multiply with UI-007's idle repaint rate.
- **Problem:** These are pure functions of the palette, recomputed on every frame. `m.theme` is assigned in 5 places with no single point to hang derived state on.
- **Recommendation:**
  1. Replace `shellModel.theme theme.Palette` with an unexported value type `activeTheme struct{ palette theme.Palette; tokens theme.Tokens }` built only by `newActiveTheme(p theme.Palette) activeTheme`. The compiler then finds every assignment (5 production sites plus tests). Add accessors `m.theme.palette` and `m.theme.tokens`, or keep the field name `theme` and a method `palette()`. Pick whatever minimizes diff.
  2. `m.tokens()` returns the stored field, and `canvasBackground()` returns `m.tokens().Canvas`.
  3. Precompute the fixed-size rail gradients that depend only on the palette (`SeamlessGradient(Accent, gradientEndColor(), 8)` and `Gradient(…, 8)`) into `activeTheme`.
  4. Leave width-dependent label gradients alone until a benchmark shows them.
  5. Pin: a theme-switch test asserting that `tokens()` changes with the palette. Benchmark `BenchmarkView` before and after.
- **Target:** `internal/app/components.go`, `internal/app/theme_settings.go`, new `internal/app/active_theme.go`
- **Depends on:** none
- **Skills:** performance-engineering, code-perfection
- **Initial-review ref:** docs/tui-performance.md profile

### UI-016 — The emoji classifier runs twice per emoji, and the tokenizer allocates a len(text)-sized slice per call (downgraded)

- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:**
  - `internal/render/message.go:679-713` (`splitTextFragments`)
  - `internal/render/message.go:857-869` (`emojiAssetRef` calls `emoji.AssetID` again)
  - `internal/emoji/emoji.go:20-48`
  - `internal/render/text.go:72-79` (`graphemeStrings`: `make([]string, 0, len(value))` escapes)
- **Evidence:**
  - `go build -gcflags=-m ./internal/emoji`: `([]rune)(cluster) does not escape` and `make([]string, 0, len(runes)) does not escape`. So misses (ordinary text, CJK, Cyrillic) do not heap-allocate; the first review's "allocates per grapheme" is wrong.
  - Hits allocate one `strconv.FormatUint` result per rune plus `strings.Join`, and happen twice per emoji (`IsCluster` at 702, then `AssetID` at 862).
  - `graphemeStrings` allocates 16 B × `len(text)` per call.
  - All of this runs only on a row-cache miss.
- **Problem:** Wasted work on the tokenizer path, mainly visible on cache-miss bursts (UI-004, resize, theme switch).
- **Recommendation:**
  1. Add `func Classify(cluster string) (id string, ok bool)` in `emoji`. `IsCluster` and `AssetID` become wrappers.
  2. In `splitTextFragments` call `Classify` once and pass `id` into a new `emojiAssetRefWithID(cluster, id string, ref twitch.AssetRef)`.
  3. Replace `graphemeStrings(text)` in `splitTextFragments` with `uniseg.FirstGraphemeClusterInString` iteration, keeping `prev` and a one-cluster lookahead for the mention rule (684-690). Or use `termtext.Clusters` from UI-017.
  4. Benchmarks first: `BenchmarkRowsCJK` and `BenchmarkRowsEmoji` (UI-029). Merge only if allocs/op or ns/op drop.
- **Target:** `internal/emoji/emoji.go`, `internal/render/body.go`
- **Depends on:** UI-015, UI-029
- **Skills:** performance-engineering, code-perfection
- **Initial-review ref:** new

### UI-018 — The tab bar has its own control-character sanitizer that bypasses textsafe and keeps bidi controls

- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:**
  - `internal/app/tabs.go:194-202` (`sanitizeTabBarValue`)
  - `internal/app/tabs.go:161,165` (callers: configured username and active channel name)
  - `internal/textsafe/textsafe.go:32-81`
  - `internal/render/fragment.go:49-55`, `216-222`
- **Evidence:**
  - `sanitizeTabBarValue` maps `unicode.IsControl` runes to U+FFFD, so ESC is neutralized. It leaves bidi controls (U+202A-202E, U+2066-2069, U+200E/F), which `textsafe.Display` drops.
  - The inputs are local config and a normalized channel name, so practical risk is low; this is mainly Oddball Solution.
  - render measures widths on raw `Fragment.Text` (fragment.go:54) and strips only at output (fragment.go:217). That is consistent only if uniseg gives every stripped rune width 0 (needs-check: ESC and C1 are 0 in uniseg; the printable bytes after ESC stay and are counted on both sides).
- **Problem:** One threat, two classifiers. The tab-bar copy misses the bidi half that textsafe documents.
- **Recommendation:**
  1. Replace the body of `sanitizeTabBarValue` with `textsafe.Display(strings.TrimSpace(value))`. If the visible U+FFFD marker is wanted, add `textsafe.DisplayMarked(value string, marker rune) string` that shares `unsafeForDisplay`, and use that.
  2. Pin: a tabs test with `"‮evil"` and `"a\x1b[2Jb"`.
  3. Add a render test: a message containing ESC and RLO yields `Row.Width() == uniseg.StringWidth(stripANSI(Row.TerminalString()))`. This turns the needs-check into a test.
- **Target:** `internal/app/tabs.go`, `internal/textsafe`
- **Depends on:** none
- **Skills:** code-perfection, security-and-hardening
- **Initial-review ref:** PLAN.md §10 A18

### UI-020 — Near-duplicate helpers in render: emote ref builders, badge label suffix rule, *WithColor pairs

- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:**
  - `internal/render/message.go:605-617`, `846-855` (`emoteFragmentRef`, `emoteAssetRef`)
  - `internal/render/badges.go:183-189`, `239-251` (`badgeLabel`, `compactBadgeLabel`)
  - `internal/render/message.go:189-213`, `742-771` (`usernameFragment`/`usernameFragmentWithColor`, `avatarFallbackFragment`/`avatarFallbackFragmentWithColor`)
- **Evidence:**
  - Both emote ref builders default `Kind` to `emoteAssetKind` and fill `ID`.
  - Both badge label builders apply "append `/ID` unless ID is empty or `1`" and the `badge` fallback.
  - The non-`WithColor` wrappers exist only to compute the color.
- **Problem:** The same knowledge appears twice with small variations.
- **Recommendation:**
  1. `func withEmoteDefaults(ref twitch.AssetRef, id string) twitch.AssetRef`, used by both emote builders.
  2. `func badgeName(base string, badge twitch.Badge, versionFits func(string) bool) string`, used by `badgeLabel` (always fits) and `compactBadgeLabel` (`textWidth(name) <= 3`).
  3. After UI-009 step 2, every caller passes a color. Delete the non-`WithColor` variants and rename the `WithColor` ones to the plain names.
  4. The existing badges and message tests plus the UI-001 golden pin the behavior.
- **Target:** `internal/render/assets.go`, `badges.go`, `author.go`
- **Depends on:** UI-001, UI-009
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** new

### UI-021 — Dead or over-exposed API: gradientBackgroundLine is test-only; animation exports Units, RevealUnit, TextPlain, TextWidth with no production callers

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:**
  - `internal/app/gradient.go:36-60`
  - `internal/app/visual_polish_test.go:16`
  - `internal/animation/reveal.go:80-95`
  - `internal/animation/text.go:150-163`
- **Evidence:**
  - Grep over `internal/` shows `gradientBackgroundLine` only in `visual_polish_test.go:16`.
  - `Units` and `RevealUnit` are used only in `animation/reveal_test.go`.
  - `TextPlain` and `TextWidth` are used only in `animation/text_test.go`.
  - Correction: `(*Queue).OverflowCount` is used by `internal/app/shell_test.go:1312`, so it must stay exported (or that test must change).
- **Problem:** Dead Code and Indecent Exposure. The wide exported surface makes UI-003/UI-006 harder.
- **Recommendation:**
  1. Delete `gradientBackgroundLine` and its test case. If that test guards gradient text rendering, re-point it at `gradientForegroundText`.
  2. Unexport `Units` → `units` and `RevealUnit` → `revealUnit` (part of UI-006 step 2), and update `reveal_test.go`.
  3. Move `TextPlain` and `TextWidth` into `animation/text_helpers_test.go` as unexported test helpers.
  4. Keep `OverflowCount`.
  5. `go build ./... && go test ./internal/animation/... ./internal/app/...`.
- **Target:** `internal/app/gradient.go`, `internal/animation`
- **Depends on:** none
- **Skills:** code-perfection
- **Initial-review ref:** new

### UI-022 — Stale comments: lipgloss v1.1.0 verification, missing canvasDarkenAmount, image placeholders, two package docs

- **Severity:** low
- **Category:** docs
- **Effort:** S
- **Locations:**
  - `internal/render/fragment.go:138-151`
  - `internal/theme/presets.go:32-36`
  - `internal/theme/tokens.go:116-118`
  - `internal/animation/doc.go:1-5`
  - `internal/animation/reveal.go:1-11`, `307-309`
  - `internal/render/message.go:834-837`
- **Evidence:**
  - fragment.go:144: "verified empirically against lipgloss v1.1.0". go.mod pins `charm.land/lipgloss/v2 v2.0.6`.
  - presets.go:33-34: "internal/app derives the application canvas by darkening Background (canvasDarkenAmount)". No such identifier exists; the constant is `theme.canvasDarken`, applied in `theme.For`.
  - tokens.go:116-117: "shared with the app package's historical canvasBackground()". `canvasBackground` now returns `tokens().Canvas`.
  - animation/doc.go:4 says "image placeholders" and reveal.go:308 says "prepared image cells", while render/doc.go says there is no image path.
  - message.go:836-837 mentions an undefined "courtesy no-claims floor".
- **Problem:** Fallacious Comments that point readers at code that no longer exists. The v2 background claim is unverified (needs-check).
- **Recommendation:**
  1. Add a test in `internal/render` that renders `lipgloss.NewStyle().Background(c).Render(a + b)`, where `a` and `b` are two separately styled spans, and asserts whether the outer background reaches `b`. Reword fragment.go:138-151 to cite that test by name, whatever the v2 result is.
  2. presets.go:33-34: "theme.For darkens Background by canvasDarken to derive Tokens.Canvas".
  3. tokens.go:116-117: "canvasDarken is how far Canvas sits below Background."
  4. Remove the image wording from animation/doc.go and reveal.go:307-309 ("layout-stable re-renders, such as a theme or width change").
  5. message.go:834-837: "relativeMessageAge differs from humanizeDuration only in printing "now" under one minute."
  6. Delete the package comment at reveal.go:1-11 and merge its useful sentences into doc.go (or into the new `internal/reveal/doc.go` after UI-003).
- **Target:** comments only
- **Depends on:** none
- **Skills:** code-perfection, documentation-and-adrs
- **Initial-review ref:** PLAN.md §10 A16

### UI-023 — Rows wider than the content area lose all styling; render's minimum width (8) can exceed the app content width

- **Severity:** low
- **Category:** ux
- **Effort:** M
- **Locations:**
  - `internal/app/shell.go:1786-1792`
  - `internal/render/message.go:160-165`
  - `internal/app/layout.go:295-317`
- **Evidence:**
  - `terminalRowString` returns `backgroundStyledLine(fitLine(row.Plain(), width), background)` when `row.Width() > width`, which drops every color and chip.
  - `render.Rows` clamps `Width` up to `minimumRenderWidth = 8`.
  - `chatMessageContentWidth` clamps down to 1. The gutter is 0 below a row width of 12 and 2 for 12-23, so content widths 1-7 happen only for chat row widths under 10.
  - needs-check: whether other overflow paths exist at normal widths. `chooseDecorations` lets the prefix overflow, but the username fragment is not atomic and wraps.
- **Problem:** At very narrow pane widths whole rows silently turn into plain text, which reads like a rendering bug.
- **Recommendation:**
  1. Characterize first: a render test asserting `Row.Width() <= opts.Width` for widths 8..30 across layouts and the UI-001 fixtures, plus an app test for content widths 1..12. Record the failures.
  2. Pick one owner for the minimum. Export `render.MinimumWidth`, and have app hide the chat transcript (show a "too narrow" line) when `chatMessageContentWidth < render.MinimumWidth`.
  3. Only if step 1 finds overflow at width ≥ 8: replace the plain fallback with a fragment-aware cut (`Row.Truncate(width)` in render, built on `termtext.Take` from UI-017).
- **Target:** `internal/render/rows.go`, `internal/app/shell.go` (`terminalRowString`)
- **Depends on:** UI-001, UI-017
- **Skills:** frontend-ui-engineering
- **Initial-review ref:** new

### UI-024 — Reduced-motion mode still runs continuous decorative animation; it only slows it (product decision)

- **Severity:** low
- **Category:** accessibility
- **Effort:** S
- **Locations:**
  - `internal/animation/text.go:452-481` ("Reduced mode roughly halves the motion instead of disabling it")
  - `internal/animation/text.go:116-132`
  - `internal/app/gradient.go:12-21`
  - `internal/app/pane.go:41-47`
- **Evidence:** `effectCells` is static only for `ModeOff`. `gradientPhase` keeps rotating at 400 ms in reduced mode. The behavior is deliberate and documented.
- **Problem:** The common reduce-motion expectation (prefers-reduced-motion, WCAG 2.3.3, AAA) is that continuous decorative motion stops and one-shot feedback stays. WCAG 2.2.2 (Level A) is already met by the "off" setting, so this is a product choice, not a conformance bug. It also keeps the repaint loop alive (UI-007).
- **Recommendation:**
  1. Get a product decision in the PR description.
  2. If accepted: in `effectCells`, `if cfg.Mode == ModeReduced && cfg.Effect != EffectTypewriter { return staticTextCells(units, cfg) }`, and make `TextDone` return true for reduced continuous effects.
  3. `gradientPhase` returns 0 for reduced mode.
  4. Update docs/architecture.md (animation section) and the settings help text.
  5. Tests: in `text_test.go`, reduced wave, shimmer and bounce frames at elapsed 0 and 10 s are identical. In app, the reduced rail color is stable across frames.
- **Target:** `internal/animation/text.go`, `internal/app/gradient.go`
- **Depends on:** none (simplifies UI-007)
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** PLAN.md §14

### UI-025 — Reveal queue keeps completed items reachable from its backing array

- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:**
  - `internal/animation/reveal.go:253-259` (`q.items = q.items[1:]`)
  - `internal/animation/reveal.go:267-285` (in-place filter `active := q.items[:0]` without clearing the tail)
  - `internal/animation/reveal.go:344-354`
- **Evidence:** After `Advance`, slots `len(active)..len(old)-1` still hold the completed `queuedReveal` values (rows and units) until they are overwritten. The overflow path re-slices from the front, so item 0 stays in the old array. `fragmentUnits` copies a whole `render.Fragment` into each grapheme unit.
- **Problem:** A small amount of retained memory and allocation per animated message, bounded by `defaultMaxQueued` (32).
- **Recommendation:**
  1. In `Advance`, keep `old := q.items` before the loop, and after it run `clear(old[len(active):])` before `q.items = active`.
  2. In the `Enqueue` overflow path: `q.items = slices.Delete(q.items, 0, 1)`. Go 1.22+ zeroes the vacated tail.
  3. The per-grapheme Fragment copies go away with UI-006 step 2.
- **Target:** `internal/animation/reveal.go`
- **Depends on:** UI-006
- **Skills:** performance-engineering
- **Initial-review ref:** new

### UI-026 — render has a hidden wall-clock dependency: AuthorMeta.now() falls back to time.Now()

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:**
  - `internal/render/message.go:40-54`
  - `internal/render/message.go:236-240`
  - `internal/render/message.go:386`
  - `internal/render/layout.go:142`
- **Evidence:**
  - `func (a AuthorMeta) now() time.Time { if a.Now.IsZero() { return time.Now() } … }`.
  - Correction to the first review: `messagePrefix` (386) and `groupedHeaderFragments` (layout.go:142) pass `opts.Meta.now()` into `timestampText`. A zero `Now` therefore does not reach `timestampText`'s "absolute clock" branch from `Rows`. Instead the relative timestamp ("now", "2m") is computed from the wall clock. Only `timestampWidth` (line 296) passes a literal zero.
- **Problem:** Hidden Dependency. `Rows` output varies with wall-clock time when the caller leaves `Now` unset, which breaks the purity that the row cache and tests rely on. The field comment ("Zero means use wall clock") and the `timestampText` doc ("a zero now ... always falls back to the clock time") contradict each other.
- **Recommendation:**
  1. Pin: a render test with a message timestamped 1 minute before `time.Now()` and zero `Now`. It documents today's "1m" output and should change to the clock time.
  2. Make zero `Now` mean "no relative context" everywhere:
     - delete the `time.Now()` fallback;
     - `messagePrefix` and `groupedHeaderFragments` pass `opts.Meta.Now`;
     - `authorMetaFragments` prints "follows" with no age and leaves out "seen" when `Now` is zero.
  3. Update the field comment at message.go:40-41.
  4. app always sets `Now` (shell.go:2632), so production output does not change.
- **Target:** `internal/render/author.go`, `internal/render/prefix.go`
- **Depends on:** UI-001
- **Skills:** code-perfection, legacy-seams
- **Initial-review ref:** new

### UI-028 — The "continues group" rule is implemented twice in app

- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:**
  - `internal/app/shell.go:1584-1633` (`assignChatAuthorGroups`, `chatGroupIdentityOf`, `chatGroupIdentityEqual`)
  - `internal/app/shell.go:1635-1646` (`chatAuthorGroupKey`)
  - `internal/app/shell.go:2601-2621` (`continuesActiveGroup` uses `chatAuthorGroupKey`)
  - `internal/render/layout.go:59-79`
- **Evidence:**
  - `chatAuthorGroupKey` has exactly one production caller (shell.go:2620).
  - The comments at 1606-1609 and 1627-1630 say the two forms must "mirror" each other.
  - `ToLower` (key) and `EqualFold` (identity) differ for a few non-ASCII runes, such as the Kelvin sign. That is irrelevant for ASCII logins but a latent drift.
- **Problem:** Two implementations of one rule, kept in sync by hand. Drift would draw a duplicate author header, or drop one, for an animating message in grouped layout.
- **Recommendation:**
  1. Pin: a table test asserting that `continuesActiveGroup(previous, message)` equals the `continuesGroup` that `assignChatAuthorGroups` assigns for the same pair. Pairs: login, ID only, display only, case variants, anonymous, notice.
  2. Change shell.go:2620 to `return chatGroupIdentityEqual(chatGroupIdentityOf(previous), chatGroupIdentityOf(message))`.
  3. Delete `chatAuthorGroupKey` and reword the comments at 1580-1583, 1606-1609 and 1627-1630.
  4. Lands in `chat_grouping.go` with UI-032.
- **Target:** `internal/app/chat_grouping.go`
- **Depends on:** UI-032 (placement), UI-030 (optional)
- **Skills:** refactoring-guru, code-perfection
- **Initial-review ref:** PLAN.md §10 A10

### UI-029 — No micro-benchmarks or cross-preset contrast matrix in render/theme/animation

- **Severity:** low
- **Category:** test
- **Effort:** S
- **Locations:**
  - `internal/render/message_test.go`
  - `internal/theme/palette_test.go:60-98`
  - `internal/theme/tokens_test.go`
  - `internal/app/render_bench_test.go:47,62`
  - `internal/app/workload_bench_test.go:64,102`
- **Evidence:**
  - `grep -rn 'func Benchmark'` finds nothing in `internal/render`, `internal/theme`, `internal/animation` or `internal/emoji`. Only app has `BenchmarkView`, `BenchmarkMaxScrollOffset`, `BenchmarkTUIWorkload` and `BenchmarkTUIRetainedMemory`.
  - Theme tests check Foreground and Accent against backgrounds and the On* colors, but not Muted, Faint, SoftBadge, Selection or any render fragment pair.
- **Problem:** The hotspot fixes (UI-004/006/009/010/016/031) need package-level before/after numbers. The contrast regressions (UI-011..014) slipped through because the matrix covers only pairs that already pass.
- **Recommendation:**
  1. `internal/render/bench_test.go`: `BenchmarkRowsASCII`, `BenchmarkRowsCJK`, `BenchmarkRowsEmoji`, `BenchmarkRowsGrouped` (fixed `Now`, `b.ReportAllocs()`).
  2. `internal/theme/bench_test.go`: `BenchmarkFor`, `BenchmarkIdentityColor`.
  3. `internal/animation/bench_test.go`: `BenchmarkSequenceFrame`, `BenchmarkQueueFrames32`.
  4. `internal/theme/tokens_test.go`: `TestTokenPairsReadable`, a table of (fg token, bg token, floor) over every preset. It grows as UI-011..014 add tokens: Text/Canvas 4.5, MutedText/Surface 4.5, HintText/Surface 4.5, Faint/Surface 3.0, SoftBadge 4.5, SelectionText/Selection 4.5.
  5. Add the UI-001 golden test.
  6. Document `go test -run '^$' -bench . -benchmem ./internal/render/... ./internal/theme/... ./internal/animation/...` in docs/tui-performance.md.
- **Target:** `internal/{render,theme,animation}/*_test.go`
- **Depends on:** none
- **Skills:** performance-engineering, golang-benchmark, golang-testing
- **Initial-review ref:** PLAN.md §12 verification matrix

## Rejected

- UI-027 — Presets as a 720-line map literal: a single-responsibility data file with one reason to change (palette values). It is compile-checked, and contrast tests can derive light/dark from luminance. Splitting it into three files or adding `Preset` metadata structs is churn with no maintenance payoff. The only actionable crumb, a doc comment on the exported `Palette` type naming each role's text-vs-decoration use, is folded into UI-011 and UI-012 (token docs).
- First-review claim in UI-009 that `IdentityColor` allocates (fnv hasher, `[]byte`, slices): refuted by `go build -gcflags=-m`. The finding is kept as a CPU and duplication issue.
- First-review claim in UI-016 that emoji detection "allocates per grapheme": refuted by escape analysis. The finding is kept as low severity.
- First-review claim in UI-005 that embedding keeps "existing literals compiling": wrong, because Go forbids promoted fields in composite literals. Two literals need edits (listed in UI-005).
- First-review claim in UI-021 that `OverflowCount` can be unexported: `internal/app/shell_test.go:1312` uses it.
- First-review contrast counts in UI-011 (9 presets below 3:1) and UI-014 (53 presets): corrected to 6 and 54.
- First-review summary reference to "UI-030" as shell-split material: that id did not exist. It is now UI-030 (author identity), and the shell split is UI-032.
