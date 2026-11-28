# Lane: app-features

Scope: the feature files of `internal/app` other than the shell core: overlays and pickers, command palette, stream info and markers forms, composer send path and slash commands, status metrics, notifications, history attach source, roster, message filters, mention completion, inspect, debug helpers and the text/style helpers they share. `shell.go`, `live_chat.go`, `channel_state.go`, `keyboard.go`, `layout.go` and `misc.go` belong to other lanes. They are cited here only where a feature finding depends on them.

Verification pass: an adversarial verifier re-opened every cited location at HEAD `b7702a9`. `go vet ./internal/app/` and `go tool staticcheck ./internal/app/` both pass with no output. Nothing was run in a real terminal. Items that depend on terminal behavior are marked **needs-check**.

## Summary

The feature files are mostly small (48 to 564 lines) and well commented. The structural problem is that every feature is a set of methods on the single `shellModel` god type, not a self-contained component. The overlays show this most clearly. Six mutually exclusive overlays are modeled as five `open bool` fields inside their state structs plus a loose `inspectOpen bool` (`shell.go:139`). Exclusivity is restated in `anyOverlayOpen` (`overlay.go:9-12`), `closeOtherOverlays` (`overlay.go:38-62`), the paste switch (`paste.go:23-46`), the layout switch (`layout.go:120-150`, three fields per overlay) and every picker's open/toggle function. Adding an overlay touches about eight places (FEAT-001).

Main problems, verified:

1. **Copy-paste picker machinery.** Four `*PickerLines` functions repeat one skeleton. `handleFilterListKey` returns a value nobody reads, and the category picker re-implements the whole key switch to add a debounce. Selection behavior differs between overlays: the channel picker cancels on enter when the highlight drawn on row 0 is really an out-of-range index. A test pins that (FEAT-002..005).
2. **Duplicated rendering primitives.** `paneStyledText` and `splashStyledLine` are byte-identical. `backgroundSpaces`, `composerSurfaceSpaces` and `composerBackgroundLine` are the same function. `renderComposerSegments` re-implements `renderRuns`. `fitLine` and `revealDisplayCells` in app duplicate unexported `render.takeCells` (FEAT-007/008).
3. **Real bugs.** Form rows are colored by substring search, so a stream title containing "failed" turns red (FEAT-006). Late async results call `channelStateSet.ensure` and bring back channels the user closed: the stream-status poll and reconnect completion do this (FEAT-029, new). Backspace removes one rune, not one grapheme, in four editors (FEAT-012). Mention completion inserts localized display names (FEAT-023). `composerText` has eight direct writers, and only one of them enforces the 500-rune cap and control-char filter (FEAT-030, new).
4. **Non-UI code in the UI package.** This covers the SQLite history adapter (`history_chat.go`), the OS notification adapter (`system_notification.go`), roster and message-filter domain logic, the exported test double `FakeChatClient`, mock-only `shellModel` fields, and the slash-command grammar (FEAT-016..019, FEAT-025).
5. **Blocking and status-model issues.** Key handlers write the config file synchronously in `Update` (FEAT-013). The composer's `sendState`/`sendFeedback` are reused as a general status bus by clip, display toggles and "no channel open" (FEAT-014). The status bar shows OFFLINE when live status is unknown, and it shows the account's own follower/sub counts next to another channel's viewers (FEAT-015).
6. **Lower-priority items.** Per-frame recomputation (FEAT-020), decorative use of status colors and emoji icons (FEAT-021), wall-clock reads in splash and bitrate (FEAT-022), keyboard inconsistency (FEAT-024), send-path smells (FEAT-026), debug-file mixing (FEAT-027), and NO_COLOR/focus/goroutine-panic handling (FEAT-028).

Initial-review status (PLAN.md §10):

- **A9** (unbounded composer queue): **done**. `maxPendingComposerSends` caps the queue (`composer_send.go:13`, enforced at `:64-68`).
- **A10** (extract cohesive controllers from shell): **open**. Pickers and overlays share state through `shellModel`. The reconnect lifecycle lives in `command_palette.go`.
- **A18** (reuse textsafe/redaction): **partial**. There are at least four separate control-char sanitizers: `paste.go:14-22`, `shell.go:2670-2678`, `tabs.go:194-202` and `system_notification.go:205-211`. Error-message mapping is copied in three files.
- **A20** (measure before optimizing): **partial**. `chat_row_cache.go`, `render_bench_test.go` and `workload_bench_test.go` exist. Overlay and composer view costs are not measured.
- **A1** (headless `internal/chat`): **open**, and it is the prerequisite for moving `history_chat.go`, roster and filter logic out of app. `internal/chatservice` already exists as the UI-independent runtime, and `chatservice/boundary_test.go` forbids UI imports there. Coordinate with the architecture lane on whether the target is `internal/chat` (PLAN §9) or an extension of `internal/chatservice`.

Recommended order:

1. Bug fixes with tests first: FEAT-006, FEAT-029, FEAT-012, FEAT-023, FEAT-015.
2. Mechanical helper consolidation: FEAT-007, FEAT-008, FEAT-027.
3. Picker component: FEAT-003, then FEAT-002, FEAT-004, FEAT-005.
4. File splits inside app: FEAT-009, FEAT-011, FEAT-025, FEAT-010.
5. Status notice and async preferences: FEAT-013, then FEAT-014.
6. Overlay registry: FEAT-001 (coordinate with the shell lane for `keyboard.go`/`layout.go`).
7. Package moves after A1: FEAT-016, FEAT-017, FEAT-018, FEAT-019.

Not checked: behavior in a real terminal (NO_COLOR, OSC 11 reset, emoji icon widths), `-race`, and whether `ReadThrough` can return without progress (FEAT-017).

## Findings

### FEAT-001 — Overlay system is shotgun surgery: six exclusive overlays modeled as six independent open flags

- **Severity:** high
- **Category:** god-type
- **Effort:** L
- **Locations:** `internal/app/shell.go:129-142`, `internal/app/overlay.go:9-12`, `internal/app/overlay.go:38-62`, `internal/app/paste.go:23-46`, `internal/app/leader.go:52-58`, `internal/app/command_palette.go:80-88`, `internal/app/command_palette.go:190-192`, `internal/app/theme_settings.go:41-62`, `internal/app/emote_picker.go:20-27`, `internal/app/channel_picker.go:56-64`, `internal/app/category_picker.go:46-64`, `internal/app/layout.go:120-163`, `internal/app/keyboard.go:289-290`
- **Evidence:**
  - `shellModel` holds `palette`, `themeSettings`, `emotePicker`, `channelPicker` and `categoryPicker` (each with its own `open bool`), plus `inspectOpen bool` (`shell.go:139`).
  - `anyOverlayOpen` ORs six flags (`overlay.go:10-11`). `closeOtherOverlays` has one `if` block per overlay (`overlay.go:39-61`), and the theme-preview revert is embedded there.
  - `handlePaste` has one case per overlay (`paste.go:26-38`).
  - `layout.go:120-150` switches over the same overlays and fills three fields per overlay (`paletteHeight/ContentHeight/Framed`, `emotePickerHeight/...`). Line 163 then sums all of them.
  - Inspect has two toggle paths. `toggleInspect` (`leader.go:52-58`) calls `closeOtherOverlays`, while the palette flips `m.inspectOpen` directly (`command_palette.go:190-192`). That is harmless today only because `executeCommandPaletteSelection` resets the palette first (`command_palette.go:177`).
- **Problem:** Exclusivity is a rule repeated in about eight places, not a property of the data. Adding an overlay means editing the field, `anyOverlayOpen`, the `overlayKind` const, `closeOtherOverlays`, paste routing, the layout switch and sum, key dispatch and view selection. This is the main way `shellModel` keeps growing (PLAN A10).
- **Recommendation:**
  1. Pin behavior first. Add `TestOverlaysAreMutuallyExclusive` in `internal/app/overlay_test.go` (new). It is a table over the six openers (`toggleCommandPalette`, `toggleInspect`, `toggleThemeSettings`, `toggleEmotePicker`, `openChannelPicker`, `openCategoryPicker`). For each pair (A then B), assert that only B reports open and that the theme reverts to `originalPalette` when theme was A. Run `go test ./internal/app -run 'Overlay|Palette|Picker|Theme|Inspect'`.
  2. Add `activeOverlay overlayKind` to `shellModel`. Change `anyOverlayOpen` to `return m.activeOverlay != overlayNone`. For one commit, keep each struct's `open` field and set both, so tests keep passing.
  3. Create `internal/app/overlay_registry.go`. Move `overlayKind` and its consts there from `overlay.go`. Add a `switch`-based dispatcher (no interface yet): `func (m *shellModel) closeOverlay(kind overlayKind)`, which holds the per-kind reset including the theme revert, and `func (m *shellModel) openOverlay(kind overlayKind)`, which calls `closeOverlay(m.activeOverlay)` and then sets `activeOverlay`. Replace `closeOtherOverlays(x)` calls with `openOverlay(x)`.
  4. Delete the `open` fields from `commandPaletteState`, `themeSettingsState`, `emotePickerState`, `channelPickerState` and `categoryPickerState`, and delete `inspectOpen`. Replace every `m.X.open` read with `m.activeOverlay == overlayX` (grep `\.open\b` and `inspectOpen`). `command_palette.go:191` calls `m.toggleInspect()`.
  5. Only after steps 2-4 are green, introduce `type overlayController interface { key(*shellModel, tea.KeyPressMsg) tea.Cmd; paste(*shellModel, string) tea.Cmd; lines(shellModel, width, height int) []string }` with one adapter per picker file. The theme overlay is a full-page view (`themeSettingsPageView`, `theme_settings.go:138`), so keep it outside `lines` or give the interface a `fullPage() bool`. Route `paste.go` and the overlay part of `keyboard.go` through it.
  6. Collapse the 18 overlay layout fields into one `overlay overlayPaneLayout{height, contentHeight int; framed bool}` in `layout.go`. That is shell-lane work; coordinate with it.
- **Stop condition:** adding an overlay touches its own file plus one registry case.
- **Target:** `internal/app/overlay_registry.go` (new), `internal/app/overlay.go`, the picker files, `internal/app/layout.go`
- **Depends on:** none (step 6 coordinates with the shell lane)
- **Skills:** code-perfection, refactoring-guru, frontend-ui-engineering
- **Initial-review ref:** PLAN.md §10 A10

### FEAT-029 — Late async results resurrect channels the user closed (stream-status poll, reconnect completion)

*New finding from the verification pass.*

- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/app/status_metrics.go:69-101`, `internal/app/status_metrics.go:46-59`, `internal/app/command_palette.go:501-564`, `internal/app/channel_state.go:170-194`, `internal/app/channel_state.go:322-349`, `internal/app/channel_open.go:39-56`, `internal/app/clip.go:171-177`
- **Evidence:**
  - `resolveStreamStatusCommand` captures `logins := m.channels.channelNames()` and runs `GetStreams` asynchronously. `applyStreamStatusResults` then does `state := m.channels.ensure(result.UserLogin)` (`status_metrics.go:71`).
  - `ensure` creates the state and appends it to `s.order` when it is missing, and it makes it active if nothing is (`channel_state.go:184-192`).
  - `closeChannel` deletes the state and parts the transport (`channel_open.go:44-47`, `channel_state.go:151-152`). It keeps no tombstone.
  - `completeReconnect` calls `m.channels.ensure(channel)` (`command_palette.go:509`) and `m.channels.applyConnectionState(state)`, which also calls `ensure` (`channel_state.go:342`), for a channel captured when the reconnect was requested.
  - The clip path already avoids this exact bug: "look it up rather than ensure so a late completion does not resurrect a ghost channel the transport never joined" (`clip.go:171-177`, pinned by `TestClipCreatedAfterChannelCloseDoesNotResurrectChannel`). `applyBroadcasterIDResult` (`emote_lookup.go:58-65`) also uses a lookup.
- **Problem:** If the user closes `#foo` while a stream-status poll (every 60 s, `status_metrics.go:15`) or a manual reconnect is in flight, the result re-creates `#foo`. It shows up again in tabs, the sidebar and the palette channel list, but IRC has parted it, so it never receives messages. With all channels closed, the ghost becomes the active channel. The DDD issue: channel lifecycle (open/close) is owned by `channelStateSet`, but `ensure` lets any async result create channels.
- **Recommendation:**
  1. Write failing tests first in `internal/app/channel_open_test.go`:
     - `TestStreamStatusResultAfterCloseDoesNotResurrectChannel`: open two channels, close one, call `m.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: closed, Live: true}})`, then assert `channelNames()` excludes it.
     - `TestReconnectCompletionAfterCloseDoesNotResurrectChannel`: the same with `completeReconnect(reconnectCompletedMsg{channel: closed, err: ErrReconnectUnavailable})` and with `err: nil`.
  2. Add `func (s *channelStateSet) lookup(channel string) (*channelState, bool)` in `channel_state.go`, returning `s.states[channelKey(channel)]`.
  3. In `applyStreamStatusResults`, replace `ensure` with `lookup` and `continue` when it is missing.
  4. In `completeReconnect`, return early (after clearing `reconnectInFlight` and logging) when `lookup(channel)` misses. Use the found state instead of `ensure(channel).status`.
  5. Split `applyConnectionState` into the broadcast branch (empty channel) and a `applyConnectionStateTo(channel)` that uses `lookup`. Check the callers in `live_chat.go`/`shell.go` with the shell lane before changing transport-driven paths. Transport events for a parted channel should also not resurrect it, but verify the live client never reports a state for a channel that is still joining.
  6. Grep the remaining `\.ensure(` callers that run on async results (`composer_send.go:177,233`, `shell.go:2204,2243,2299,2426`) and document for each whether creation is intended. Only message/membership arrival from the transport should create.
- **Target:** `internal/app/channel_state.go`, `internal/app/status_metrics.go`, `internal/app/reconnect.go` (after FEAT-009)
- **Depends on:** none
- **Skills:** code-complete, doubt-driven-development, code-review
- **Initial-review ref:** PLAN.md §10 A15 (reconnect/close interleavings)

### FEAT-006 — styleFormLines colors rows by substring search, so user content containing "failed" or "saved" gets a false status color

- **Severity:** medium
- **Category:** correctness
- **Effort:** M
- **Locations:** `internal/app/components.go:252-292`, `internal/app/stream_info.go:397-451`, `internal/app/misc.go` (marker lines, shell lane)
- **Evidence:**
  - `components.go:269`: `case strings.Contains(line, "failed") || strings.Contains(line, "Unavailable"):` → `tokens.Error`.
  - `components.go:271`: `case strings.Contains(line, "saved") || strings.Contains(line, "created!"):` → `tokens.Success`, bold.
  - Field rows are `fmt.Sprintf("%s%s: %s", prefix, label, value)` (`stream_info.go:448`). An unselected row `  Title: speedrun failed again` matches the error case. `  Tags: saved, chill` matches the success case.
  - `isQuietFormLine` (`components.go:284-292`) dims rows by prefix ("Loading", "no markers", "no messages", "Run `", "Reopen").
  - A second symptom: when `wrapIndentedText` wraps the error (`stream_info.go:410`, `:429`), continuation lines that do not contain "failed" are drawn in normal text, so one error message is split across two colors.
- **Problem:** The row kind is guessed from display text (primitive obsession). User-controlled values (title, tags, marker descriptions) produce false error/success signals, and rewording a status message silently changes its styling.
- **Recommendation:**
  1. Write the failing test first in `components_test.go`: build a model with `streamInfo.loaded = true`, `title = "run failed"`, selection on another field. Render `m.styleFormLines(m.streamInfoLines(80, 10), 80)` and assert that the Title row equals `renderRuns(80, tokens.Surface, run{text: row, foreground: tokens.Text})`.
  2. Add to `components.go`: `type formLineKind int` with `formHeader, formField, formSelected, formError, formSuccess, formQuiet`, and `type formLine struct { text string; kind formLineKind }`.
  3. Change `streamInfoLines`/`streamInfoFieldLines` to return `[]formLine`. Set error kind for every wrapped line of the error, success for "saved", and quiet for loading/placeholders. Do the same for the misc marker lines (shell lane owns `misc.go`; same commit or a follow-up).
  4. Change `styleFormLines(lines []formLine, width int)` to switch on `kind` only. Delete `isQuietFormLine` and the substring cases. Keep the header split on `" ("` for `formHeader`.
  5. Run `go test ./internal/app -run 'StreamInfo|Misc|Form|Screenshot|Polish'`.
- **Target:** `internal/app/components.go`, `internal/app/stream_info.go`, `internal/app/misc.go`
- **Depends on:** none
- **Skills:** code-complete, code-perfection, frontend-ui-engineering
- **Initial-review ref:** new

### FEAT-012 — Four inline editors delete one rune per backspace, which splits grapheme clusters

- **Severity:** medium
- **Category:** correctness
- **Effort:** M
- **Locations:** `internal/app/stream_info.go:287-291`, `internal/app/misc.go:180-184`, `internal/app/filter_list.go:63-76`, `internal/app/shell.go:2712-2719`, `internal/app/shell.go:2663-2710`
- **Evidence:**
  - `stream_info.go:289` and `misc.go:182` use `utf8.DecodeLastRuneInString`.
  - `filter_list.go:73-74` uses `runes := []rune(l.query); l.query = string(runes[:len(runes)-1])`. Its comment (`:65-68`) claims "a multi-byte character such as an emoji disappears on a single backspace", which is false for multi-rune emoji.
  - `deleteComposerRune` (`shell.go:2712-2719`) does the same rune slice.
  - The composer's own insert path is grapheme-aware (`truncateRunesAtClusterBoundary`, `shell.go:2697-2710`), so insert and delete disagree.
  - Only `filterList` handles `ctrl+h`/`ctrl+u`. The stream info and misc editors handle neither.
- **Problem:** For `👍🏽` (2 runes), `🇺🇦` (2 runes), `👨‍👩‍👧` (5 runes) or `é` written as e + U+0301, one backspace leaves a dangling modifier, regional indicator or ZWJ in the title, query or chat draft, and that can be sent to Twitch. This breaks `docs/code-style.md` ("Do not slice user-visible strings by byte or rune when grapheme clusters ... can be involved"). Four copies means four places to fix.
- **Recommendation:**
  1. Write the failing table test first, `TestDeleteLastGrapheme`, in `internal/app/text_input_test.go`. Cases: `"a👍🏽"→"a"`, `"x🇺🇦"→"x"`, `"👨‍👩‍👧"→""`, `"é"→""`, `""→""`, `"ab"→"a"`.
  2. Create `internal/app/text_input.go` with `func deleteLastGrapheme(s string) string`. Iterate `uniseg.NewGraphemes(s)`, remember the `from` of the last cluster, and return `s[:from]`. Also add `type textInput struct{ value string }` with `insert(string)`, `deleteLastGrapheme()`, `clear()`, and `handleEditKey(msg tea.KeyPressMsg) (changed bool)` covering backspace, ctrl+h, ctrl+u, space and text.
  3. Merge the control filters into one `sanitizeTypedText(string) string` in the same file, with newline/tab mapped to space and other controls dropped. Today the filters are `paste.go:14-22` and `shell.go:2670-2678`. Use it from `insert`.
  4. Replace `streamInfo.editBuffer`, `misc.editBuffer` and `filterList.query` with `textInput` (or call `deleteLastGrapheme` from their backspace cases as the minimal first step). Make `deleteComposerRune` call `deleteLastGrapheme` and rename it `deleteComposerGrapheme`.
  5. Fix the `filter_list.go` comment.
  6. Run `go test ./internal/app -run 'FilterList|StreamInfo|Misc|Composer'`.
- **Target:** `internal/app/text_input.go` (new)
- **Depends on:** none
- **Skills:** code-complete, rust-linux-apps (UTF-8 contract), code-perfection
- **Initial-review ref:** PLAN.md §10 A18

### FEAT-030 — composerText has eight direct writers; only insertComposerText enforces the 500-rune cap and control filter

*New finding from the verification pass.*

- **Severity:** low
- **Category:** ddd
- **Effort:** S
- **Locations:** `internal/app/shell.go:2663-2688`, `internal/app/emote_picker.go:70`, `internal/app/mention_autocomplete.go:152`, `internal/app/keyboard.go:313`, `internal/app/channel_state.go:488-501`, `internal/twitch/irc/sanitize.go:45-57`
- **Evidence:**
  - `insertComposerText` drops control chars and caps the draft at `twitch.MaxChatMessageRunes` on a grapheme boundary. Its comment says "silently sending only part of what the composer shows is its own surprise, so both are resolved here".
  - Other writers append directly: the emote picker `composerText += entries[...].Name + " "` (`emote_picker.go:70`), mention completion (`mention_autocomplete.go:152`), space (`keyboard.go:313`) and `restoreComposerText`, which joins several failed queued sends into one draft (`channel_state.go:497-500`).
  - The IRC transport then truncates by rune: `string(runes[:twitch.MaxChatMessageRunes])` (`irc/sanitize.go:53`). This can split a grapheme. needs-check: whether the Helix sender path behaves the same.
- **Problem:** The draft has an invariant (≤500 runes, no controls, ends on a cluster boundary) but no owner, so any writer can break it. The outcome is the silent truncation the comment says must not happen. A rate-limit failure with several queued messages restores one joined draft that can exceed the limit.
- **Recommendation:**
  1. Write the failing test first: a draft of 498 runes, then select an emote of 5 runes. Assert the draft is ≤500 runes and that `sendFeedback` reports the cap.
  2. Make `channelState` own the draft: `func (s *channelState) appendDraft(text string) (capped bool)` and `func (s *channelState) setDraft(text string)`, both routed through the sanitize+cap logic now in `insertComposerText`. Move `truncateRunesAtClusterBoundary` to `text_input.go` (FEAT-012).
  3. Replace the four direct writers above with `appendDraft`/`setDraft`. Leave the plain clears (`composerText = ""`) alone.
  4. Later, rename the field to unexported `draft` behind accessors so new writers cannot bypass the invariant.
- **Target:** `internal/app/channel_state.go`, `internal/app/text_input.go`
- **Depends on:** FEAT-012
- **Skills:** code-complete, code-perfection
- **Initial-review ref:** new

### FEAT-013 — Theme picker and display toggles write the config file synchronously inside Update

- **Severity:** medium (the reviewer said high; the write is a small local file, but it is real blocking I/O on the UI loop)
- **Category:** performance
- **Effort:** M
- **Locations:** `internal/app/theme_settings.go:115-131`, `internal/app/display_toggles.go:73-87`, `internal/app/display_toggles.go:95-110`, `internal/config/config.go:187-217`, `internal/app/shell.go:1734-1739`
- **Evidence:**
  - `persistSelectedTheme` calls `config.WriteNonSecretFile(cfg.Path, cfg)` on enter (`theme_settings.go:124`).
  - `persistDisplayPreference` calls it on every ctrl+g/ctrl+b/ctrl+y/ctrl+n press (`display_toggles.go:82`).
  - `WriteNonSecretFile` reads the whole file, merges it and rewrites it (`config.go:207-217`).
  - Both run inside `Update`. `docs/code-style.md` requires terminal UI code that never blocks rendering.
  - `persistDisplayPreference` has a dead branch: `if state == nil { return }` (`:78-81`). `activeChannelState()` never returns nil because it lazily creates the set (`shell.go:1734-1738`), so the branch only looks like a silent skip of the save.
- **Problem:** A slow or hung filesystem (NFS home, full disk) freezes input and rendering. Rapid toggling costs one full read-modify-write per keypress. A naive async fix would race, because two in-flight writes could finish out of order and persist the older config.
- **Recommendation:**
  1. Pin current behavior: existing `display_toggles_test.go` and theme tests that assert persistence must keep passing (they use a temp-dir config path).
  2. Create `internal/app/preferences.go` with:
     - `type preferencesSavedMsg struct { seq uint64; label string; err error }`
     - a field `prefsSeq uint64` on `shellModel`
     - `func (m *shellModel) savePreferencesCmd(label string, cfg config.Config) tea.Cmd`, which increments `prefsSeq` and returns a cmd that runs `config.WriteNonSecretFile(cfg.Path, cfg)` and yields the msg.
  3. Serialize the writes. Use a package-level `sync.Mutex` held inside the cmd, so writes run in order. On `preferencesSavedMsg`, apply feedback only if `msg.seq == m.prefsSeq`, so older results are ignored.
  4. Change `handleDisplayToggleKey` to return `(bool, tea.Cmd)` and make `persistDisplayPreference` return the cmd. Delete the dead nil branch.
  5. `persistSelectedTheme`: update `effectiveConfig`, close the picker optimistically, return the cmd, and on error report via the status notice (FEAT-014) without reverting the live theme. Alternatively keep the picker open with `saveError` if the UX lane prefers.
  6. Add `TestDisplayToggleSaveErrorIsReportedAsync`: config path inside a non-existent read-only dir. Assert `Update` returns a non-nil cmd, and that running it and feeding back the msg sets the error text.
- **Target:** `internal/app/preferences.go` (new), `internal/app/display_toggles.go`, `internal/app/theme_settings.go`
- **Depends on:** none (FEAT-014 consumes it)
- **Skills:** rust-linux-apps (no blocking I/O on the UI thread), code-complete, frontend-ui-engineering
- **Initial-review ref:** new

### FEAT-015 — Status bar shows OFFLINE when live status is unknown, and the account's own follower/sub counts next to another channel's viewers

- **Severity:** medium
- **Category:** ux
- **Effort:** S
- **Locations:** `internal/app/status_metrics.go:205-237`, `internal/app/status_metrics.go:69-80`, `internal/app/status_metrics.go:32-44`, `internal/app/channel_metrics.go:42-71`
- **Evidence:**
  - `statusMetricParts`: `if active.live {...} else { parts = append(parts, statusMetric{text: "OFFLINE", kind: metricLive}) }` (`:210-221`).
  - `channelState.liveStatusKnown` is set in `applyStreamStatusResults` (`:77`) but is not read here.
  - Without a `streamStatusResolver` (no credentials or `stream_status_mode=off`, `:32-38`), every channel always reads OFFLINE.
  - `followers=`/`subs=` come from `m.metrics`, which `resolveChannelMetricsCommand` resolves for `m.effectiveConfig.Twitch.Username` (`channel_metrics.go:49`). They are printed right after the active channel's LIVE/viewers segments (`:222-227`).
- **Problem:** Both are false signals. Watching `#otherchannel`, "viewers=5000 followers=12" reads as that channel's followers. Channel-scoped metrics (live, viewers) and account-scoped metrics (my followers, my subs) share one undifferentiated strip.
- **Recommendation:**
  1. Write failing tests first in `status_metrics_test.go`:
     - `liveStatusKnown=false` → no "OFFLINE" in `formatStatusMetrics`.
     - Active channel ≠ `Twitch.Username` with `followerCountKnown` → no bare `followers=`.
  2. In `statusMetricParts`: `switch { case !active.liveStatusKnown: /* omit */; case active.live: ...; default: OFFLINE }`.
  3. Render follower/sub counts only when `channelKey(m.activeChannelName()) == channelKey(m.effectiveConfig.Twitch.Username)`. Pick this or a `my ` prefix, and document the choice in `docs/architecture.md`.
  4. Move `statusMetricParts`, `formatElapsed`, `statusPulse`, `liveElapsed` and `pulseLabel` to `internal/app/status_bar_metrics.go`. Keep the samplers (`recordChatBytes`, `sampleResourceUsage`, `trimChatByteSamples`, `chatBitrateBps`, `fps`) and the stream-status poll in `status_metrics.go`.
- **Target:** `internal/app/status_metrics.go`, `internal/app/status_bar_metrics.go` (new)
- **Depends on:** none
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** new

### FEAT-002 — Four picker line builders repeat one skeleton; windowing helpers live in the palette file

- **Severity:** medium
- **Category:** duplication
- **Effort:** M
- **Locations:** `internal/app/command_palette.go:370-419`, `internal/app/emote_picker.go:91-122`, `internal/app/channel_picker.go:233-264`, `internal/app/category_picker.go:206-239`, `internal/app/theme_settings.go:163-216`, `internal/app/theme_settings.go:229-232`, `internal/app/overlay.go:90-95`, `internal/app/components.go:201-233`
- **Evidence:**
  - `commandPaletteLines`, `emotePickerLines`, `channelPickerLines` and `categoryPickerLines` all do the same steps: `height<=0` guard, header row, `if height == 1 return`, `start, selected := pickerWindow(...)`, a loop with `prefix := "  "; if i == selected { prefix = "> " }`, pad with `fitLine("")`, then `return lines[:height]`.
  - Only the palette and emote picker render `"  no matches"`. The category list is never empty because of the pinned `(no category)` row. The channel list can be empty.
  - `paletteWindowStart` is defined in `command_palette.go:407` but used by `overlay.go:94` (`pickerWindow`) and `theme_settings.go:200`.
  - The theme picker draws `"❯ "` (`theme_settings.go:231`). The others use `pickerSelectedPrefix = "> "` (`components.go:203`).
  - `stylePickerLines` recognises the empty row by `strings.TrimSpace(line) == "no matches"` (`components.go:224`), another text match.
- **Problem:** The same windowing and selection logic exists in four copies plus the theme variant. Scrolling or empty-state fixes have to be repeated in each, and they have already drifted.
- **Recommendation:**
  1. Pin each picker's current output: one table test per picker in its `*_test.go`, covering an empty list, height 1 and a scrolled selection. Some may already exist; grep `Lines(` in the tests.
  2. Create `internal/app/filter_list_view.go`. Move `paletteWindowStart` (renamed `listWindowStart`) and `pickerWindow` there from `command_palette.go`/`overlay.go`. Add `func filterListLines(header string, labels []string, selected, width, height int, empty string) []string`, where `empty == ""` means no empty row.
  3. Rewrite each `*PickerLines` as "compute header and labels, call `filterListLines`".
  4. Return a typed empty marker instead of matching `"no matches"`. For example, `filterListLines` can also return `emptyRow int` (−1 if none), and `stylePickerLines` takes that index.
  5. Theme picker: use `pickerSelectedPrefix` (or a documented `themePickerSelectedPrefix` const if the design lane wants the chevron) and `listWindowStart`.
- **Target:** `internal/app/filter_list_view.go` (new)
- **Depends on:** none
- **Skills:** code-perfection, clean-code-guard, frontend-ui-engineering
- **Initial-review ref:** PLAN.md §10 A10

### FEAT-003 — handleFilterListKey's return value is never read; the category picker re-implements the key switch to add a debounce

- **Severity:** medium
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/app/filter_list.go:84-114`, `internal/app/category_picker.go:66-96`, `internal/app/command_palette.go:160`, `internal/app/channel_picker.go:133`, `internal/app/emote_picker.go:37`
- **Evidence:**
  - `func handleFilterListKey(msg tea.KeyPressMsg, list *filterList, count int) (handled bool)` has three callers (`command_palette.go:160`, `channel_picker.go:133`, `emote_picker.go:37`). None reads the result.
  - `handleCategoryPickerKey` copies the up/down/tab/backspace/ctrl+h/ctrl+u/space/default switch (`category_picker.go:73-94`) only so it can return `m.debounceCategorySearch()` when the query changes.
- **Problem:** The return value is dead and the switch is duplicated. A key added to the shared switch (home/end, shift+tab) silently skips the category picker. The useful signal ("did the query change?") is not returned.
- **Recommendation:**
  1. Change the API to `type filterListEffect struct{ handled, queryChanged bool }` and `func handleFilterListKey(msg tea.KeyPressMsg, list *filterList, count int) filterListEffect`. Set `queryChanged` in the insert, deleteRune and clearQuery branches. `deleteRune` on an empty query must report `false`.
  2. Rewrite `handleCategoryPickerKey` as the esc/enter cases, then `if eff := handleFilterListKey(msg, &m.categoryPicker.filterList, len(m.categoryPickerEntries())); eff.queryChanged { return m, m.debounceCategorySearch() }`.
  3. In the palette and emote picker, re-filter only when `eff.queryChanged` (and remove the second filter call at `command_palette.go:164`).
  4. Run `go test ./internal/app -run 'CategoryPicker|CommandPalette|EmotePicker|ChannelPicker|FilterList'` before and after.
- **Target:** `internal/app/filter_list.go`, `internal/app/category_picker.go`
- **Depends on:** none
- **Skills:** code-perfection, clean-code-guard
- **Initial-review ref:** new

### FEAT-004 — Picker selection clamping and commit differ between overlays; the channel picker cancels on enter while row 0 looks highlighted

- **Severity:** low
- **Category:** ux
- **Effort:** S
- **Locations:** `internal/app/command_palette.go:160-165`, `internal/app/emote_picker.go:37-38`, `internal/app/channel_picker.go:125-135`, `internal/app/channel_picker.go:147-157`, `internal/app/category_picker.go:102-108`, `internal/app/category_picker.go:174-188`, `internal/app/paste.go:26-37`, `internal/app/overlay.go:90-95`, `internal/app/channel_picker_test.go:107-131`
- **Evidence:**
  - The palette and emote picker clamp after every key. The channel picker deliberately does not (`channel_picker.go:129-132`).
  - The test comment states the consequence: "a highlight left past the end of the list (a click in the pane, then a shorter list) stays there and enter cancels instead of opening a channel. Changing that is a behaviour change and belongs in its own commit" (`channel_picker_test.go:107-112`).
  - `pickerWindow` folds the out-of-range selection to row 0 for drawing (`overlay.go:91-93`). `commitChannelPickerSelection` treats it as cancel (`:150-153`). `commitCategoryPickerSelection` instead falls back to index 0 (`category_picker.go:105-107`).
  - In `paste.go`, the palette and emote cases clamp (`:28`, `:32`). The channel and category cases do not (`:34`, `:36`).
- **Problem:** The highlight drawn on screen and the row enter acts on can disagree. The same widget behaves differently by overlay and by typed vs pasted input.
- **Recommendation:**
  1. Use one rule: after any query edit, `selected = 0` (insert already does this); after any row-count change, clamp. Put it in a `filterList.apply(eff filterListEffect, count int)` method (FEAT-003).
  2. Make every `commit*Selection` use the same index the view draws: call `pickerWindow`'s fold (or clamp first) before indexing.
  3. Rewrite `TestChannelPickerLeavesAnOutOfRangeSelectionAlone` to the new rule in its own commit with a behavior-change note, as its comment asks.
  4. In `paste.go`, call the same `insert` + `apply` path for all four pickers (or `overlayController.paste` after FEAT-001).
- **Target:** `internal/app/filter_list.go`, the picker files
- **Depends on:** FEAT-003
- **Skills:** frontend-ui-engineering, code-complete
- **Initial-review ref:** new

### FEAT-005 — Channel and category picker headers replace the typed query with status text; category errors are shown raw

- **Severity:** medium
- **Category:** ux
- **Effort:** S
- **Locations:** `internal/app/channel_picker.go:233-245`, `internal/app/channel_picker.go:94-115`, `internal/app/category_picker.go:206-220`, `internal/app/category_picker.go:146-153`, `internal/app/category_picker.go:174-182`
- **Evidence:**
  - `channelPickerLines` (`:237-245`): `switch { case loading: header = " Open channel: loading follows..."; case err != "": header = " Open channel: " + err; case query != "": ... }`.
  - While loading, or after a follow-list error, the typed query is not shown. The error lasts until the picker is closed. The state resets on reopen (`:61`), but the fetch is never retried because `followedChannelsRequested` stays true (`:72-75`), so later opens show a short list with no explanation.
  - `categoryPickerLines` does the same for searching/err (`:214-219`).
  - Category errors are `m.categoryPicker.err = msg.err.Error()` (`:180`). That is raw, with no `credentialSafeDetail` and no missing-scope mapping, unlike `channel_picker.go:99-103`.
  - An empty category query gives `results=nil` and only the `(no category)` row, with no "type to search" hint.
- **Problem:** Users type blind while a request is in flight. Raw Helix error text reaches the screen. Loading, empty, error and success states overwrite the input instead of sitting beside it.
- **Recommendation:**
  1. Tests first: the channel picker header contains the typed query while `loading=true` and while `err!=""`. The category picker shows a hint row when the query is empty.
  2. The header always shows ` <Prompt>: <query>`. Status goes into the first list row in muted style (`  loading follows…`, `  follow list unavailable (twi login)`), using the typed row kind from FEAT-002 step 4.
  3. Category errors go through `helixUserMessage` (FEAT-011 step 4) with the `user:read:follows`-style missing-scope wording, falling back to `credentialSafeDetail`.
  4. Channel picker: when entries are empty and the query is empty, render `  no open or followed channels — type a name`. Consider resetting `followedChannelsRequested` on error so the next open retries.
- **Target:** `internal/app/channel_picker.go`, `internal/app/category_picker.go`
- **Depends on:** FEAT-002, FEAT-011 (step 4)
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** new

### FEAT-007 — Styled-text primitives duplicated (paneStyledText = splashStyledLine; backgroundSpaces = composerSurfaceSpaces; renderComposerSegments ≈ renderRuns)

- **Severity:** medium
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/app/pane.go:131-137`, `internal/app/splash.go:249-255`, `internal/app/animated_text.go:78-85`, `internal/app/composer.go:272-308`, `internal/app/components.go:22-79`, `internal/app/composer.go:13-18`, `internal/app/mention_autocomplete.go:180-209`
- **Evidence:**
  - `paneStyledText` and `splashStyledLine` have the same body (lipgloss Foreground/Background/Bold/Render).
  - `backgroundSpaces` and `composerSurfaceSpaces` have the same body. `composerBackgroundLine` only returns `composerSurfaceSpaces`.
  - `composerSegment{text,foreground,bold,italic}` is a subset of `run{text,foreground,background,bold,italic}`. `renderComposerSegments` re-implements `renderRuns` without trailing padding.
  - Two subtle differences an implementer must keep: `renderComposerSegments` measures with `lipgloss.Width` while `renderRuns` uses `uniseg.StringWidth`; and `renderRuns` substitutes the background when `foreground == ""`, while composer segments always set a foreground.
- **Problem:** `components.go:3-13` declares itself the single design-system kit, yet parallel kits exist in the composer, splash and pane files. Invariants such as "explicit background on every cell" have to be kept in step by hand.
- **Recommendation:**
  1. Behavior-preserving: run `go test ./internal/app` (screenshot, terminal_background and visual_polish goldens are the net) before and after each step, one smell per commit.
  2. Rename `paneStyledText` to `styledText`, move it to `components.go`, delete `splashStyledLine`, and update callers (grep `splashStyledLine(`).
  3. Keep `backgroundSpaces` (move it to `components.go`). Delete `composerSurfaceSpaces` and `composerBackgroundLine` and point callers at `backgroundSpaces`.
  4. Replace `composerSegment` with `run`. Add `func renderRunsUnpadded(width int, background string, runs ...run) string` in `components.go`, with `renderRuns` calling it and then padding. Change `composerPanelLines`, `composerInputSegments`, `composerReplySegments`, `composerMetadataSegments` and `composerMentionSegments` to `[]run`.
  5. needs-check: confirm `lipgloss.Width` and `uniseg.StringWidth` agree for the composer's content (emoji, CJK) before switching, or keep the composer on `lipgloss.Width` through a width-func parameter.
- **Target:** `internal/app/components.go`
- **Depends on:** none
- **Skills:** code-perfection, clean-code-guard, refactoring-guru
- **Initial-review ref:** new

### FEAT-008 — Cell-width text utilities are scattered across feature files and duplicate render's unexported helpers

- **Severity:** medium
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/app/shell.go:1755-1776`, `internal/app/splash.go:222-283`, `internal/app/composer.go:163-185`, `internal/app/tabs.go:190-192`, `internal/app/splash_chat.go:160-174`, `internal/app/components.go:311-322`, `internal/app/stream_info.go:226-250`, `internal/render/text.go:18-80`
- **Evidence:**
  - `revealDisplayCells` (`splash.go:222`) is used by `components.go`, `composer.go`, `pane.go` and `shell.go`. `clampFraction` (`splash.go:257`) is used by `components.go` and `splash_chat.go`.
  - `widestLine`, `centeredPlainLine` and `centeredFittedLine` are used only in `splash.go`. The reviewer's claim that these three are shared was wrong; they stay.
  - Other helpers: `tailDisplayCells` (`composer.go:163`), `truncateDisplayWidth` (`tabs.go:190`), `truncateToFraction` (`splash_chat.go:160`), `splitCells` (`components.go:311`), `wrapIndentedText` (`stream_info.go:226`, also used by `misc.go`). `fitLine` (`shell.go:1755`) is used by 13 app files.
  - `fitLine`'s loop is `revealDisplayCells` plus padding. `render/text.go:52-67` `takeCells` is the same algorithm as `revealDisplayCells`, unexported.
- **Problem:** General text-layout helpers sit in feature files, so `splash.go` looks like a dependency of the composer. The same algorithm exists in app and render. `docs/code-style.md` assigns width-aware wrapping and Unicode rendering to `render`.
- **Recommendation:**
  1. Create `internal/app/textcells.go` (same package, zero risk). Move `fitLine`, `fitBlock`, `revealDisplayCells`, `tailDisplayCells`, `truncateDisplayWidth`, `truncateToFraction`, `splitCells`, `wrapIndentedText` and `clampFraction` there. Rewrite `fitLine` as `s := revealDisplayCells(v, w); return s + strings.Repeat(" ", w-uniseg.StringWidth(s))`.
  2. Add `internal/app/textcells_test.go` with a table covering ASCII, CJK (2-cell), ZWJ family, flags, combining marks, width 0 and width 1 with a 2-cell glyph.
  3. Then promote the pure ones to `internal/render/cells.go` as exported `render.TakeCells` (current `takeCells`), `render.FitCells` (pad-only variant), `render.TailCells` and `render.WrapIndented`. Make app call them and delete the app copies. Keep render's ellipsis `fitCells`/`truncateCells` as they are.
  4. Keep `widestLine`, `centeredPlainLine` and `centeredFittedLine` in `splash.go`.
- **Target:** `internal/app/textcells.go`, then `internal/render/cells.go`
- **Depends on:** none
- **Skills:** code-perfection, rust-linux-apps (UTF-8 contract)
- **Initial-review ref:** new

### FEAT-009 — command_palette.go hosts the reconnect lifecycle and channel switching; completeReconnect repeats one ConnectionState block five times

- **Severity:** medium
- **Category:** god-file
- **Effort:** S
- **Locations:** `internal/app/command_palette.go:72-78`, `internal/app/command_palette.go:421-452`, `internal/app/command_palette.go:454-499`, `internal/app/command_palette.go:501-564`
- **Evidence:**
  - The file mixes palette UI (lines 16-419) with `reconnectingChatClient` and `debugEventReconnectCompleted` (72-78), `switchChannelBy`/`switchChannel`/`asyncAssetCommand` (421-440), `clearLocalChat` (442-452), `requestReconnect` (454-499) and `completeReconnect` (501-564).
  - `completeReconnect` builds `ConnectionState{Status, Channel, Detail, Err, At: time.Now()}` and then calls `applyConnectionState` and `debugConnectionState` in five near-identical branches.
- **Problem:** The file changes for three reasons: palette UI, connection lifecycle and channel navigation (Divergent Change). The reconnect outcome table is buried in a copied if-chain.
- **Recommendation:**
  1. Pin: add `TestCompleteReconnectOutcomes`, a table over `nil`, `ErrReconnectUnavailable`, `ErrReconnectInProgress`, `context.Canceled` and a generic error, asserting the active channel's `status.Status` and `status.Detail`. Run the existing reconnect tests (`grep -n Reconnect internal/app/*_test.go`).
  2. Create `internal/app/reconnect.go` and move `reconnectingChatClient`, `debugEventReconnectCompleted`, `requestReconnect` and `completeReconnect` there.
  3. Extract the pure function `func reconnectOutcome(err error) (status ConnectionStatus, detail string, keepPrevious bool)` (keepPrevious is for the Unavailable case, which reuses the previous status) and one `func (m *shellModel) applyReconnectState(channel string, status ConnectionStatus, detail string, err error)`. `completeReconnect` should end up around 15 lines. Apply the FEAT-029 lookup guard here.
  4. Move `switchChannelBy`, `switchChannel` and `asyncAssetCommand` to `channel_open.go`. Move `clearLocalChat`'s body to `func (s *channelState) clearLocal(cfg animation.Config, clock animation.Clock)` in `channel_state.go`, keeping a one-line shell method.
- **Target:** `internal/app/reconnect.go` (new), `internal/app/channel_open.go`, `internal/app/channel_state.go`
- **Depends on:** none
- **Skills:** code-perfection, refactoring-guru, code-complete
- **Initial-review ref:** PLAN.md §10 A10, A15

### FEAT-010 — The command palette is a hard-coded parallel keymap (27 static shortcut strings, a 30-case switch)

- **Severity:** medium
- **Category:** duplication
- **Effort:** M
- **Locations:** `internal/app/command_palette.go:23-70`, `internal/app/command_palette.go:149-167`, `internal/app/command_palette.go:181-249`, `internal/app/command_palette.go:287-351`, `internal/app/command_palette.go:353-368`, `internal/app/keymap.go:5-13`, `internal/app/keymap.go:33-69`
- **Evidence:**
  - The `keymap.go:7-12` comment says the palette was one of three drifting lists and that "This table is the single source the generated surfaces read from". The palette does not read `keyBindings`: grep shows it is used only by `keyBindingsInGroup`, `documentedKeys` and the help.
  - `commandPaletteCommands` hard-codes 27 static rows with their own `shortcut` strings (`:289-315`). `executeCommandPaletteCommand` has one case per action (`:182-248`).
  - Drift example: `keymap.go:66` documents `ctrl+l: clear (asks first)`, while the palette's `commandPaletteClearLocal` calls `m.clearLocalChat()` directly (`:243-244`). Choosing it explicitly in the palette may count as confirmation, but this is not documented.
  - One keystroke builds the full command slice and filters it twice (`:159-164`). `commandPaletteView` rebuilds it again through `visibleCommandPaletteCommands` inside `commandPaletteLines` and for `pickerSelectedLine` (`:362`).
- **Problem:** Each new command needs an action const, a switch case, a table row and a separately typed shortcut that can drift from `keymap.go`. The 30-case switch is the Switch Statements smell.
- **Recommendation:**
  1. Pin first: `TestPaletteShortcutsAreDocumented` asserts that every static palette shortcut (split on `" / "`) is in `documentedKeys()`, or is listed in an explicit exemption with a reason ("tab", "esc", "pgup"). Expect it to expose mismatches; fix the keymap or the exemption.
  2. Create `internal/app/command_registry.go`. Change `commandPaletteCommand` to `{ action commandPaletteAction; title string; keywords []string; shortcut string; run func(*shellModel) tea.Cmd; channel string; filter messageFilter }`. Build the 27 static rows in a package-level `var staticPaletteCommands = []commandPaletteCommand{...}` with `run` closures. `closeChannel`, which returns `(shellModel, tea.Cmd)`, needs an adapter: `run: func(m *shellModel) tea.Cmd { next, cmd := m.closeChannel(m.activeChannelName()); *m = next; return cmd }`.
  3. Optionally add `Action commandPaletteAction` to `keyBinding` and fill `shortcut` from `keyBindings` at init, so `keymap.go` becomes the real single source.
  4. Replace the switch with `return m, command.run(&m)`.
  5. Decide on clear-local: route it through `pendingClearChat` or document the exception in `keymap.go`.
  6. Compute the visible list once per key and once per view, and pass it to both `commandPaletteLines` and `pickerSelectedLine` (shared with FEAT-020).
- **Target:** `internal/app/command_registry.go` (new), `internal/app/keymap.go`
- **Depends on:** FEAT-009
- **Skills:** code-perfection, refactoring-guru, frontend-ui-engineering
- **Initial-review ref:** new

### FEAT-011 — streamInfoState is boolean soup; stream_info.go mixes Helix I/O, the edit state machine and the view; error mapping copied per feature

- **Severity:** medium
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/app/stream_info.go:44-64`, `internal/app/stream_info.go:136-210`, `internal/app/stream_info.go:257-262`, `internal/app/stream_info.go:347-373`, `internal/app/stream_info.go:423-451`, `internal/app/clip.go:211-224`, `internal/app/misc.go:158-167`, `internal/app/channel_picker.go:94-104`, `internal/app/live_chat.go:1125-1133`
- **Evidence:**
  - The fields `loading`, `loaded`, `loadErr`, `saving`, `saveErr`, `saveOK` and `saveNoChanges` encode two closed state machines as independent bools. The view (`:425-436`) works out the state from switch order.
  - `streamInfoFieldValue` and `setStreamInfoFieldValue` are mirrored 4-case switches over the same fields.
  - `scheduleStreamInfoSave` builds the `ChannelInfoUpdate` diff inline in the cmd closure (`:167-188`), so the diff cannot be unit-tested without a fake manager.
  - `streamInfoErrorMessage`, `clipErrorMessage` and `miscErrorMessage` repeat one pattern. The clip comment says it "mirrors miscErrorMessage/streamInfoErrorMessage". All three default to raw `err.Error()`, while the channel picker uses `credentialSafeDetail` (`live_chat.go:1125`, which maps auth errors and redacts).
- **Problem:** Primitive obsession and Temporary Field. Accessors grow per field. The error-to-user-message policy is duplicated and inconsistent about redaction.
- **Recommendation:**
  1. Pin with the existing `stream_info_test.go` cases (load ok/err, save ok/no-changes/err, edit commit).
  2. Introduce `type asyncStatus int` (`asyncIdle, asyncInFlight, asyncSucceeded, asyncNoChange, asyncFailed`) and `type asyncResult struct{ status asyncStatus; err string }`. Replace the seven bools with `load asyncResult; save asyncResult` (`loaded` becomes "load.status == succeeded or a prior snapshot exists"; keep a `hasSnapshot bool` if needed).
  3. Replace `title/category/language/tags` with `values [streamInfoFieldCount]string` indexed by `streamInfoField`. Delete the two switch accessors.
  4. Create `internal/app/helix_messages.go` with `func helixUserMessage(err error, scope, retryHint string, extra ...func(error) (string, bool)) string`. It checks `twitch.IsMissingScope`, then the extra matchers (`IsClipCreationUnavailable`, `IsNoVideoFound`), then falls back to `credentialSafeDetail(err)`. Use it from stream_info, clip, misc, the channel picker and the category picker.
  5. Split the file into:
     - `stream_info_state.go`: state, field enum, `handleStreamInfoKey`, `parseStreamInfoTags`, and the pure `func diffChannelInfo(original twitch.ChannelInfo, values [streamInfoFieldCount]string, gameID string) (twitch.ChannelInfoUpdate, twitch.ChannelInfo)` with its own table test.
     - `stream_info_commands.go`: `scheduleStreamInfoLoad/Save`, `apply*`.
     - `stream_info_view.go`: `streamInfoView/Lines/FieldLines`.
- **Target:** `internal/app/stream_info_{state,commands,view}.go`, `internal/app/helix_messages.go`
- **Depends on:** none
- **Skills:** code-complete, code-perfection, refactoring-guru
- **Initial-review ref:** PLAN.md §10 A10, A18

### FEAT-014 — The composer send-state fields are reused as a general status bus

- **Severity:** medium
- **Category:** ddd
- **Effort:** M
- **Locations:** `internal/app/clip.go:128-148`, `internal/app/clip.go:186-197`, `internal/app/display_toggles.go:82-86`, `internal/app/composer_send.go:37-41`, `internal/app/shell.go:2684-2686`, `internal/app/composer.go:237-252`
- **Evidence:**
  - `scheduleClipCreate` sets `state.sendState = composerSendFailed`/`composerSendSending` and `sendFeedback = "clip: creating..."` (`clip.go:134-135`, `147-148`). Its comment says "the same composer-feedback fields the chat send flow uses ... since a clip isn't itself a chat message".
  - `persistDisplayPreference` writes `state.sendFeedback` (`display_toggles.go:82-86`). `queueComposerSend` uses `composerSendFailed` for "no channel open" (`composer_send.go:37-40`). `insertComposerText` writes "message capped" (`shell.go:2685`).
  - `composerStateLabel` then shows "sending"/"failed" in the composer footer for non-send events.
  - The in-flight guard uses `state.activeSend`, not `sendState` (`composer_send.go:96`), so queue correctness is not affected. Only labels and feedback are wrong.
- **Problem:** The ubiquitous language is blurred: "send state" means chat delivery in `composer_send.go` and "any status" elsewhere. A clip in flight shows the composer as "sending". A display toggle overwrites real send feedback such as "rate limited". Global actions (theme, layout) report through the active channel.
- **Recommendation:**
  1. Create `internal/app/status_notice.go` with `type noticeKind int` (`noticeInfo, noticeProgress, noticeSuccess, noticeError`) and `type statusNotice struct{ kind noticeKind; text string; at time.Time }`. Add `m.notice statusNotice` for global actions and `channelState.notice` for channel-scoped ones (clip).
  2. Move clip, display-toggle, preference-save (FEAT-013), "no channel open" and "message capped" feedback to the notices. Keep `sendState`/`sendFeedback` strictly for `queuedComposerSend` delivery.
  3. Render the notice in the status line (shell lane), expiring it by frame clock (`m.frames.lastFrameAt`, not `time.Now`). `composerStateLabel` keeps reading only `sendState`.
  4. Update the tests asserting `sendFeedback` for clip and toggles (`clip_test.go`, `display_toggles_test.go`) to assert the notice.
- **Target:** `internal/app/status_notice.go` (new)
- **Depends on:** FEAT-013
- **Skills:** code-perfection, frontend-ui-engineering
- **Initial-review ref:** new

### FEAT-016 — Test doubles and mock-mode code ship in the production app package

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/fake_chat.go:11-177`, `internal/app/mock_source.go:31-58`, `internal/app/mock_source.go:60-62`, `internal/app/mock_source.go:109-116`, `internal/app/emote_lookup.go:161`, `internal/app/shell.go:108-111`, `internal/app/shell.go:450-478`, `internal/app/status_metrics.go:239-249`, `internal/app/keymap.go:120-141`
- **Evidence:**
  - `FakeChatClient`, `NewFakeChatClient`, `ErrFakeChatClientClosed` and `ErrFakeChatClientBufferFull` are exported. Non-test references: none outside `fake_chat.go`.
  - Test users: `internal/cli/cli_test.go` (6 sites: 1155, 1321, 1369, 1448, 1494, 1649) and 7 app test files (shell_test 23, chat_test 14, channel_open_test 6, live_chat_test 5, clip_test 3, composer_send_test 2, request_context_test 1). App tests are internal (`package app`).
  - `builtInEmojiEntries` is a production dependency (`emote_lookup.go:161`) but lives in `mock_source.go:109`.
  - `shellModel` has `incoming, nextIncoming, nextReveal`, described as "drive the mock chat source only" (`shell.go:108-111`). Note that `nextReveal` is also used by the live path in `nextRevealID` (`shell.go:2388-2395`), so the comment is partly wrong.
  - `newMockModel` has 0 production callers and 155 test call sites. `formatStatusMetrics` and `documentedKeys` have 0 production callers.
  - `RunMockWithOptions` (`mock_source.go:31-58`) copies `Run`'s bootstrap (`shell.go:450-478`) and has already drifted. Mock mode never creates the cancelable `lifetime` context or sets `model.lifetime`, and it only uses `opts.Context` when non-nil.
- **Problem:** Test fakes are part of the binary and of the package API (Hyrum's Law: cli tests depend on app test infrastructure). Mock-only state widens the god type. Production emoji data hides in a mock file. The two program bootstraps drift, which the `newShellModel` comment (`shell.go:495-503`) says already happened once.
- **Recommendation:**
  1. `internal/app/apptest` importing `app` cannot be used by app's internal tests (import cycle). So:
     - (a) Rename `fake_chat.go` to `fake_chat_test.go` (`package app`). Keep it exported or unexport it to `fakeChatClient`; tests stay unchanged except for the rename.
     - (b) In `internal/cli`, add `stub_chat_source_test.go` with a minimal `type stubChatSource struct{ msgs chan twitch.ChatMessage; states chan app.ConnectionState }` implementing `app.ChatSource`. Check whether any of the 6 cli sites call `FeedMessage`/`SentRequests`; site 1155 only compares identity. Replace `app.NewFakeChatClient(1)` with it.
     - (c) Once ports move to the headless package (A1), a shared fake can live in that package's `...test` subpackage.
     - Verify with `go test ./internal/app ./internal/cli` and `go build ./...`.
  2. Move `builtInEmojiEntries` to `internal/app/emoji_builtin.go`.
  3. Move `newMockModel`, `formatStatusMetrics` and `documentedKeys` into `internal/app/helpers_test.go`. `keymap_coverage_test.go` and `keymap_test.go` call `documentedKeys`, so check that `compactFooter` validation still compiles.
  4. Extract `func runProgram(ctx context.Context, w io.Writer, cfg config.Config, model shellModel) error` in `internal/app/program.go`, holding the interactive check, `splashUntil`, `terminalOutput`, lifetime context and `tea.NewProgram`. Make `Run` and `RunMockWithOptions` call it. Keep only seeding in `mock_source.go`.
  5. Wrap the mock feed in `type mockFeed struct{ messages []twitch.ChatMessage; next int }` with a `mock *mockFeed` field (nil in live mode). Keep `nextReveal` on the model because the live path uses it.
- **Target:** `internal/app/fake_chat_test.go`, `internal/cli/stub_chat_source_test.go`, `internal/app/emoji_builtin.go`, `internal/app/program.go`
- **Depends on:** none (step 1c depends on A1)
- **Skills:** code-perfection, clean-code-guard, code-complete
- **Initial-review ref:** PLAN.md §10 A10, A11

### FEAT-017 — history_chat.go is a SQLite adapter in the UI package with a 100-line run() of nested closures and magic numbers

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/history_chat.go:15-25`, `internal/app/history_chat.go:30-62`, `internal/app/history_chat.go:63-66`, `internal/app/history_chat.go:67-168`, `internal/app/history_chat.go:169-229`
- **Evidence:**
  - `HistoryChatSource` imports `internal/history` and `internal/automation`, opens a store and runs its own goroutine (`:60`).
  - `run` spans lines 67-168, with three closures (`state`, `fail`, `emit`), a replay loop and a follow loop with two tickers.
  - Magic values: tail default 200 and cap 10000 (`:42-45`), channel buffers 128 (`:59`), batch 128 (`:104`), `100*time.Millisecond` and `2*time.Second` (tickers after replay), and `TimeField: "received"` (`:50`).
  - String-typed record kinds: `record.Type == "message"`.
  - Line lengths: 212 chars (`:59`), 192 (`:91`), 504 (`:184`), 215 (`:199`), 404 (`:208`). `Close()` always returns nil.
  - Replay loop `for after < boundary { ...; after = next }` (`:103-115`): if `ReadThrough` returns `next == after` without reaching `boundary`, this spins. **needs-check** `history.Store.ReadThrough`'s progress guarantee.
- **Problem:** This breaks the `docs/code-style.md`/PLAN §9 boundary (`internal/app` must not own concrete adapters). The long method and closures cannot be tested separately (replay vs follow vs health).
- **Recommendation:**
  1. Pin with the existing `history_chat_test.go` before moving anything.
  2. In place (same package), first:
     - name the constants (`historyDefaultTail=200`, `historyMaxTail=10000`, `historyChannelBuffer=128`, `historyReadBatch=128`, `historyFollowPoll=100*time.Millisecond`, `historyHealthInterval=2*time.Second`);
     - split `run` into `replay(ctx, store, query, boundary) bool`, `follow(ctx, store, query, after)` and `reportCaptureHealth(ctx, store)`;
     - turn `emit` into a method `(c *HistoryChatSource) deliver(ctx, store, record) bool`;
     - reflow the long struct literals to one field per line;
     - add a guard that fails if `next <= after` in the replay loop.
  3. Move `historyChatMessage`/`historyModerationEvent` mapping to `history_chat_mapping.go` with table tests. Replace the `"message"` literal with a const (export one from `internal/automation` if it owns the record type).
  4. After A1 moves `ChatSource`, `ModerationSource`, `ConnectionState` and `emitConnectionState` (`service_chat.go:78`) into the headless package, move the source to `internal/history/chatsource` (or under the headless package) and keep `NewHistoryChatSource` as the constructor `cli` calls.
- **Target:** `internal/app/history_chat*.go` now, then `internal/history/chatsource/`
- **Depends on:** none (step 4 depends on A1)
- **Skills:** code-complete, code-perfection, rust-linux-apps (goroutine ownership)
- **Initial-review ref:** PLAN.md §9 Dependency direction; §10 A1, A3

### FEAT-018 — system_notification.go mixes event classification with an OS process adapter; notifications are not rate-limited

- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/system_notification.go:40-122`, `internal/app/system_notification.go:124-201`, `internal/app/system_notification.go:203-223`, `internal/app/system_notification.go:225-322`, `internal/app/shell.go:2336-2375`, `internal/app/live_chat.go:1021-1052`
- **Evidence:**
  - One file holds the notifier composition (`defaultSystemNotifier`), the `desktopNotifier` (`os/exec`, `notify-send`/osascript/powershell) and `terminalBellNotifier` adapters, the escaping helpers, and the domain mapping (`systemNotificationFromMessage`, `normalizedSystemEventID`, `systemEventLabel`, `humanizeSystemEventID`, `systemNotificationSummary`).
  - `maybeNotifyForSystemEvent` (`shell.go:2336-2363`) returns one `tea.Cmd` per event that runs `notifier.Notify`, spawning one process per event with no throttle.
  - Which events notify: every USERNOTICE becomes a `ChatMessage` with `SystemEventID = msg-id` (`live_chat.go:1026-1042`), whenever the message is not for the focused active chat view (`shell.go:2365-2375`). A Twitch gift bomb of N subs emits 1 `submysterygift` + N `subgift` USERNOTICEs, so N+1 processes.
  - `terminalBellNotifier` writes `"\a"` to the program's output writer from a command goroutine (`:59-72`), while Bubble Tea's renderer writes to the same writer. **needs-check**: whether this interleaves mid-frame.
  - `sanitizeSystemNotificationText` truncates by rune (`:215-222`).
  - Correction to the reviewer: moderation events are not notified. The `"chat_cleared"/"user_banned"/...` label case (`:280-281`) is unreachable from the live source, because moderation arrives as `ModerationEvent`, not as a `ChatMessage` with `SystemEventID`. That label case is dead code.
- **Problem:** A gift bomb or busy raid floods the desktop and spawns dozens of processes. The adapter and the policy cannot be tested or reused separately (headless reuse, A1).
- **Recommendation:**
  1. Move the domain mapping (`SystemNotification`, `systemNotificationFromMessage`, `normalizedSystemEventID`, `systemEventLabel`, `humanizeSystemEventID`, `systemNotificationSummary`) to `internal/app/notification_policy.go` now. Delete the unreachable moderation label case, or keep it with a comment if history replay can produce those IDs (check `history_chat.go` mapping).
  2. Move `desktopNotifier`, `terminalBellNotifier`, `defaultSystemNotifier`, `desktopNotificationCommand`, the escaping helpers and `runDesktopNotificationCommand` to a new package `internal/notify` (exports `Desktop`, `Bell`, `Default(w io.Writer)`). App keeps the consumer-owned `SystemNotifier` interface.
  3. Add `type notificationThrottle struct{ window time.Duration; last map[string]time.Time; pending map[string]int }` in app, keyed by channel+label, with an injected `now`. Allow at most one notification per key per window (default 5 s). Extra events increment `pending`, and the next notification reads e.g. `Gift subscription ×12 in #chan`. Unit-test it with a fake clock.
  4. Bell: needs-check the Bubble Tea v2 API for emitting raw output through the program (e.g. a print/raw-output command). Use it, or drop the bell fallback while the TUI owns the terminal.
  5. Truncate by grapheme using `revealDisplayCells`/`render.TakeCells` (FEAT-008).
- **Target:** `internal/notify` (new), `internal/app/notification_policy.go`
- **Depends on:** FEAT-008 (step 5)
- **Skills:** rust-linux-apps, code-perfection, code-complete
- **Initial-review ref:** PLAN.md §10 A1

### FEAT-019 — Chat-audience and message-classification domain logic lives in the UI package; the badge-to-role vocabulary has no owner

- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/app/roster.go:28-313`, `internal/app/roster.go:176-197`, `internal/app/message_filter.go:9-235`, `internal/app/message_filter.go:175-187`, `internal/app/mention_autocomplete.go:15-29`, `internal/app/mention_autocomplete.go:81-83`, `internal/app/activity.go:121-229`
- **Evidence:**
  - `roster.go` imports only `sort`, `strconv`, `strings`, `time` and `twitch`; it has no UI dependency. The same holds for the predicates in `message_filter.go`.
  - Role vocabulary appears in four places:
    - `applyBadgeRoles` maps setID → flags (`broadcaster`/`moderator`/`vip`/`subscriber|founder`/`staff|admin|global_mod`).
    - `messageHasRoleBadge` re-checks `broadcaster`/`moderator`/`vip` (`message_filter.go:179-187`).
    - `roleGlyph` maps labels back to set IDs (`"mod"→"moderator"`, `"sub"→"subscriber"`, `mention_autocomplete.go:15-29`).
    - `render.BadgeGlyph` keys by set ID.
  - `isMentionRune` (`mention_autocomplete.go:81-83`) and `isMessageFilterMentionRune` (`message_filter.go:175-177`) are one-line aliases of `twitch.IsLoginRune`.
- **Problem:** The bounded contexts "who is in chat", "which messages match a filter" and "what counts as an activity" are written as shellModel features, so headless consumers cannot reuse them (PLAN §9). The role vocabulary drifts ("mod" vs "moderator", "sub" vs "subscriber"/"founder").
- **Recommendation:**
  1. Add `internal/twitch/role.go`: `type Role uint8` bit flags (`RoleSubscriber, RoleVIP, RoleModerator, RoleStaff, RoleBroadcaster`), `func RoleFromBadgeSet(setID string) Role`, `func (r Role) Highest() Role` and `func (r Role) BadgeSetID() string`, with a table test. Use it in `applyBadgeRoles`, `messageHasRoleBadge` and `roleGlyph`. Replace `chatterEntry`'s five bools with `Roles twitch.Role` and derive `roleLabel` from it.
  2. Delete `isMentionRune` and `isMessageFilterMentionRune`; call `twitch.IsLoginRune` directly.
  3. In `activity.go`, extract `type activityLog struct{...}` with methods for membership bursts, follower diffs and append, independent of `shellModel`, so `activity_test.go` drives it without a model.
  4. After A1: move `roster.go` to the headless package (`Roster`, `Chatter`, `Observe`, `ObserveMembership`, `ApplyFollowers`, `ActiveCount`, `Completions`). Move the message-filter predicates there too, and keep the label/shortcut/keywords definitions in `app/message_filter_ui.go`.
  5. Order: 1 → 2 → 3 (in package) → 4 (after A1).
- **Target:** `internal/twitch/role.go`, then the headless package (`internal/chat/roster`, `internal/chat/filter`, or under `internal/chatservice`; coordinate)
- **Depends on:** none (step 4 depends on A1)
- **Skills:** code-perfection, refactoring-guru, code-complete
- **Initial-review ref:** PLAN.md §9; §10 A1

### FEAT-025 — Composer slash commands are parsed in three files and chained by hand inside queueComposerSend

- **Severity:** medium
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/app/composer_send.go:25-89`, `internal/app/channel_open.go:90-102`, `internal/app/clip.go:39-116`, `internal/app/clip.go:132-209`, `internal/app/clip.go:186-197`, `internal/app/composer_send.go:293-303`
- **Evidence:**
  - `queueComposerSend` (65 lines) tries `composerChannelCommand` (`channel_open.go:90`), then the empty-channels guard, then `parseClipCommand` (`clip.go:39`), then `composerSendText` for `/me` (`composer_send.go:293`). Each step has its own feedback handling.
  - `clip.go` holds the pure grammar (`parseClipCommand`, `parseClipOffset`, `formatClipOffsets`, `clipOffsets`), the Tea command (`scheduleClipCreate`), the result application (`applyClipCreated`) and error mapping.
  - `applyClipCreated` calls `formatClipOffsets(msg.offsets)` twice (`:187`, `:193`).
- **Problem:** Adding `/marker` or `/title` means editing `queueComposerSend`'s if-chain (Open/Closed, Long Method). The grammar is application logic but cannot be tested without a `shellModel`.
- **Recommendation:**
  1. Pin with `clip_test.go` and `composer_send_test.go` (`/channels`, `/me`, `/clip` variants).
  2. Create `internal/app/composer_commands.go` with `type composerCommand struct{ match func(draft string) (args any, ok bool, err error); run func(m *shellModel, state *channelState, args any) (shellModel, tea.Cmd) }` and an ordered `var composerCommands = []composerCommand{channelsCommand, clipCommand}`. `queueComposerSend` loops over them before `/me` and chat send. Keep the empty-channels guard between `/channels` and the rest, preserving order.
  3. Split `clip.go` into `clip_command.go` (pure `parseClipCommand`/`parseClipOffset`/`formatClipOffsets` + unit tests) and `clip.go` (`scheduleClipCreate`, `applyClipCreated`, error mapping via `helixUserMessage`, FEAT-011).
  4. In `applyClipCreated`, compute `rangeLabel` once.
  5. After A1, move the grammar to the headless package.
- **Target:** `internal/app/composer_commands.go`, `internal/app/clip_command.go`
- **Depends on:** FEAT-014
- **Skills:** code-perfection, refactoring-guru, code-complete
- **Initial-review ref:** PLAN.md §10 A10

### FEAT-023 — Mention completion inserts the display name, which can be a localized name that is not the login

- **Severity:** low
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/app/mention_autocomplete.go:141-155`, `internal/app/roster.go:284-292`, `internal/app/roster.go:256-279`
- **Evidence:**
  - `acceptMentionSuggestion`: `state.composerText = state.composerText[:index] + "@" + entry.name() + " "` (`:152`).
  - `chatterEntry.name()` returns `DisplayName` when set (`roster.go:288-290`).
  - Twitch display names can be localized (e.g. CJK) and then differ from the login. Matching elsewhere is login-based: `completions` matches by `Login` prefix or lowercased `DisplayName`, and mention detection uses `twitch.IsLoginRune` tokens.
- **Problem:** Completing `{Login: "tanaka", DisplayName: "田中"}` inserts `@田中`. That is not a login, so Twitch mention highlighting and twi's own mention filter do not match it.
- **Recommendation:**
  1. Failing test in `mention_autocomplete_test.go`: roster entry `{Login: "tanaka", DisplayName: "田中"}`, draft `"hi @ta"`, accept → `"hi @tanaka "`.
  2. Add `func (e *chatterEntry) mentionName() string`: return `DisplayName` if `strings.EqualFold(DisplayName, Login)`, else `Login`. Use it in `acceptMentionSuggestion`. Optionally show `田中 (tanaka)` in `composerMentionSegments`.
- **Target:** `internal/app/mention_autocomplete.go`, `internal/app/roster.go`
- **Depends on:** none
- **Skills:** code-complete
- **Initial-review ref:** new

### FEAT-020 — Per-frame recomputation in View: roster sort, palette table rebuilds, picker entry rebuilds, double redaction

- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:** `internal/app/composer.go:112`, `internal/app/roster.go:256-279`, `internal/app/mention_autocomplete.go:88-155`, `internal/app/command_palette.go:353-368`, `internal/app/channel_picker.go:162-231`, `internal/app/inspect.go:70-84`, `internal/app/inspect.go:260-262`
- **Evidence:**
  - `composerPanelLines` calls `m.mentionSuggestions()` every render while an `@prefix` is being typed. That calls `roster.completions`, which collects matches and runs `sort.Slice` on them. The roster holds up to 4096+64 entries (`roster.go:16,21`).
  - `commandPaletteView` rebuilds the full command table twice per render (inside `commandPaletteLines` and for `pickerSelectedLine`).
  - `channelPickerEntries` rebuilds a `seen` map and a `displayNames` map per call, twice per render (`:227` and inside the lines builder).
  - Inspect redacts each value (`:71`) and then redacts the whole line again in `fitInspectLines` (`:81`).
  - Correction: `auth.NewRedactor()` without secrets is a trivial struct (`auth/secret.go:115`). The cost is the second `Redact` pass, not the constructor.
- **Problem:** View runs at animation frame rate. PLAN A20 requires measuring first, so this is a measured-need item, not proven slow.
- **Recommendation:**
  1. Add benchmarks in `internal/app/view_bench_test.go`: `BenchmarkComposerViewWithMentions` (roster of 4096, draft `"@a"`), `BenchmarkCommandPaletteView`, `BenchmarkChannelPickerView` (500 follows), `BenchmarkInspectView`. Record with `go test -bench . -benchmem -count 10 ./internal/app | benchstat`.
  2. Only if significant: in `completions`, replace the full sort with bounded top-k (keep the `limit` best by `LastSeen`, then sort those); or cache by `(prefix, roster.version)`.
  3. Compute visible palette commands and channel entries once per View and pass them to both the lines builder and `pickerSelectedLine` (shared with FEAT-010 step 6).
  4. Inspect: redact once per value and drop the second pass in `fitInspectLines`, after checking that every line is built only from redacted pieces.
- **Target:** `internal/app/roster.go`, `internal/app/inspect.go`, `internal/app/command_palette.go`, `internal/app/channel_picker.go`
- **Depends on:** FEAT-010
- **Skills:** performance-optimization, code-complete
- **Initial-review ref:** PLAN.md §10 A20

### FEAT-021 — Overlay chrome uses status colors as decoration; emoji pane icons contradict the repo's emoji-width rule

- **Severity:** low
- **Category:** accessibility
- **Effort:** S
- **Locations:** `internal/app/emote_picker.go:77-79`, `internal/app/category_picker.go:192-194`, `internal/app/inspect.go:26-28`, `internal/app/channel_picker.go:219-221`, `internal/app/stream_info.go:386-392`, `internal/app/misc.go:241-247`, `internal/app/theme_settings.go:148`, `internal/app/shell.go:1105,1235,1273`, `internal/app/splash_chat.go:26-28`, `internal/app/pane.go:84-96`
- **Evidence:**
  - Accents: emote picker `m.theme.Error`; category, inspect and misc `Warning`; channel picker and stream info `Success`.
  - Icons: `😀 🎮 🔎 📡 📺 🎨 💬 ⚡ ⏺ ⌘`.
  - `splash_chat.go:26-28`: mascots are "deliberately kaomoji rather than emoji: they render at a predictable width in every terminal twi supports, including the ones that draw emoji at one cell and break alignment everywhere else".
  - `paneTitleLine` measures the icon with uniseg (`pane.go:93-94`), which assumes two cells.
- **Problem:** A red frame around the emote picker reads as an error state, and semantic tokens lose meaning when used as decoration. Emoji titles can misalign borders in terminals the splash code itself calls out. **needs-check** in one such terminal.
- **Recommendation:**
  1. Use `m.theme.Accent` (or a new decorative token in `theme.Tokens`, e.g. `AccentAlt`) for all overlay and pane frames. Keep Error/Warning/Success for state.
  2. Add `func paneIcon(kind paneKind) string` that returns emoji only when a feature flag allows it (e.g. `Features.EmojiIcons`, default as today), else narrow glyphs or none.
  3. Record a manual check in `docs/ui-v2-validation.md`.
- **Target:** the pane/overlay spec sites, `internal/theme` tokens
- **Depends on:** none
- **Skills:** frontend-design, frontend-ui-engineering
- **Initial-review ref:** new

### FEAT-022 — Splash and chat-bitrate paths read the wall clock, against the repo's frame-clock rule

- **Severity:** low
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/app/splash.go:32-41`, `internal/app/status_metrics.go:104-111`, `internal/app/status_metrics.go:251-258`, `internal/app/animated_text.go:25-30`, `internal/app/paste.go:24`
- **Evidence:**
  - `splashActive`: `return time.Now().Before(m.frames.splashUntil)` (`splash.go:36`). `splashView`: `return m.splashViewAt(time.Now())` (`:39-41`).
  - The `metricsNow` and `frameElapsed` comments say View must stay a pure function of ticked state.
  - `recordChatBytes` uses `time.Now()` (`status_metrics.go:105`).
  - `handlePaste` branches on `splashActive` (`paste.go:24`).
- **Problem:** Splash visibility depends on when View runs, not on model state. Tests must use `splashViewAt`. The bitrate window cannot be driven by the injected `animation.Clock`.
- **Recommendation:**
  1. Add `func (m shellModel) now() time.Time`: `m.frames.lastFrameAt` if non-zero, else `m.channels.clock.Now()` when a clock is injected, else `time.Now()`. Document it as the single wall-clock adapter.
  2. Make `splashActive` compare against `m.now()` and replace `splashView` with `splashViewAt(m.now())`.
  3. Change `recordChatBytes(message, at time.Time)` and pass the time from the Update call site.
  4. Test splash expiry with an injected clock, no sleeps.
- **Target:** `internal/app/splash.go`, `internal/app/status_metrics.go`
- **Depends on:** none
- **Skills:** code-complete, rust-linux-apps
- **Initial-review ref:** new

### FEAT-024 — Keyboard behavior is inconsistent across lists and editors (no shift+tab, home/end only in theme picker, ctrl+h missing in form editors)

- **Severity:** low
- **Category:** ux
- **Effort:** M
- **Locations:** `internal/app/filter_list.go:95-114`, `internal/app/theme_settings.go:68-86`, `internal/app/stream_info.go:279-326`, `internal/app/sidebar.go:96-145`, `internal/app/keymap.go:33-69`, `internal/app/keymap_coverage_test.go:35-45`
- **Evidence:**
  - There is no `"shift+tab"` handler in `internal/app`. `"tab"` moves down in the filter lists, the theme picker and stream info, with no reverse.
  - `"home"`/`"end"` exist only at `theme_settings.go:80-83`.
  - The stream-info editor handles backspace but not ctrl+h/ctrl+u (`:281-299`).
  - `keyBindings` documents none of the sidebar's j/k/l/h/x/d/delete, or ctrl+s/enter on the Stream Info tab. The coverage test only scans `"ctrl+X"` patterns and exempts ctrl+h/ctrl+u.
- **Problem:** Each surface has its own key set, backward navigation is missing everywhere, and contextual keys are discoverable only through inline hints (which FEAT-005 shows get replaced).
- **Recommendation:**
  1. Extend `handleFilterListKey` (FEAT-003) with shift+tab (−1), home/end and pgup/pgdn (needs a `pageSize` argument).
  2. Reuse the same navigation helper for the theme picker and stream-info field selection.
  3. Give the stream-info and misc editors the shared `textInput` keys (FEAT-012).
  4. Add `Context string` to `keyBinding` ("sidebar", "stream-info", "picker"), render a contextual footer when that surface has focus, and extend the coverage test to scan those handlers.
- **Target:** `internal/app/filter_list.go`, `internal/app/keymap.go`
- **Depends on:** FEAT-003, FEAT-012
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** new

### FEAT-026 — Composer send path: duplicated message lookup, a hard-coded brand color, mixed receivers, and selection modeled as the reply target

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/app/composer_send.go:176-201`, `internal/app/inspect.go:86-107`, `internal/app/composer_send.go:231`, `internal/app/composer_send.go:25`, `internal/app/composer_send.go:165-171`, `internal/app/shell.go:2721-2752`, `internal/app/keyboard.go:116-120`
- **Evidence:**
  - `appendLocalEcho` scans `state.messages` and then `state.activeMessages` for an ID (`:185-194`). `messageByID` does the same two loops (`inspect.go:94-107`).
  - `localEchoMessage` defaults `color := "#9146ff"` (`:231`), the same literal as the mock seed (`mock_source.go:126`).
  - `queueComposerSend` has a pointer receiver but returns `*m` by value.
  - Confirmed (the reviewer marked it needs-check): j/k call `selectReplyMessage` (`keyboard.go:116,119`), which sets `state.replyTo` (`shell.go:2751`). `selectedInspectMessage` reads `replyTo` (`inspect.go:87`). So selecting a message to inspect also arms reply mode, and the next draft is sent as a threaded reply (`composer_send.go:76-77`). The reply bar is visible (`composer.go:105`), so this looks like intended design, but "selection" and "reply target" are one concept in code.
- **Problem:** Duplicated lookup knowledge (Feature Envy on `channelState`), a magic color outside the theme, and unclear mutation semantics.
- **Recommendation:**
  1. Add `func (s *channelState) findMessage(id string) (twitch.ChatMessage, bool)` in `channel_state.go` and use it from `appendLocalEcho` and `messageByID`.
  2. Replace `"#9146ff"` with a named `const defaultSelfColor` shared with the mock seed.
  3. Make `queueComposerSend` a value receiver `func (m shellModel) queueComposerSend() (shellModel, tea.Cmd)` and update the callers in `keyboard.go`.
  4. Product decision (separate issue, not a mechanical refactor): if selection should not imply reply, add `channelState.selectedMessageID`, have inspect read it, and have `r` copy it into `replyTo`.
  5. Move `failWith`, `drainUnsentComposerSends` and `restoreComposerText` together into `internal/app/composer_queue.go`.
- **Target:** `internal/app/channel_state.go`, `internal/app/composer_send.go`, `internal/app/composer_queue.go`
- **Depends on:** none
- **Skills:** code-perfection, code-complete
- **Initial-review ref:** new

### FEAT-027 — debug.go mixes shell debug helpers with LiveChatClient transport logging

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/app/debug.go:24-81`, `internal/app/debug.go:83-102`, `internal/app/debug.go:104-271`, `internal/app/debug.go:72`, `internal/app/debug.go:79`, `internal/app/debug.go:268`, `internal/app/shell.go:733`, `internal/app/shell.go:2359`, `internal/app/channel_metrics.go:105`
- **Evidence:**
  - `debug.go` holds `shellModel` debug methods (24-81), `LiveChatClient` methods (83-102), and transport attribute mappers (`twitchEventDebugAttrs` 143-216, `twitchConnectionEventDebugAttrs` 218, `sendRequestDebugAttrs` 233).
  - Errors are logged as `slog.String(debugKeyError, err.Error())` at `debug.go:72,79,268`, `shell.go:733`, and `slog.String("error", err.Error())` at `shell.go:2359`. `channel_metrics.go:105` uses `debuglog.Err("error", err)`.
  - `debuglog.Err` is only a nil-safe `slog.String` (`debuglog/debuglog.go:96-101`), and sink sanitization applies to both forms. This is consistency, not a leak.
  - Event names are inline literals.
- **Problem:** The transport adapter's logging belongs with `live_chat.go` and should move with it when the session is extracted (A1/A15). Two idioms for one thing.
- **Recommendation:**
  1. Move `debugLiveEvent`, `debugTransportEvent`, `debugLiveSendRequest`, `debugLiveSendComplete`, `twitchEventDebugAttrs`, `twitchConnectionEventDebugAttrs` and `sendRequestDebugAttrs` to `internal/app/live_chat_debug.go`.
  2. Replace the five `slog.String(..., err.Error())` sites with `debuglog.Err(debugKeyError, err)`. That also fixes the nil-error panic risk if one is ever passed nil.
  3. Collect the event names into a const block next to the `debugKey*` consts.
- **Target:** `internal/app/live_chat_debug.go` (new), `internal/app/debug.go`
- **Depends on:** none
- **Skills:** code-perfection, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A1, A18

### FEAT-028 — NO_COLOR, non-color focus cues and goroutine panics are not handled explicitly; programOptions ignores cfg

- **Severity:** low
- **Category:** accessibility
- **Effort:** S
- **Locations:** `internal/app/shell.go:491-493`, `internal/app/composer.go:47-66`, `internal/app/history_chat.go:60`, `internal/app/theme_settings.go:64-67`
- **Evidence:**
  - `func programOptions(w io.Writer, cfg config.Config) []tea.ProgramOption { return []tea.ProgramOption{tea.WithOutput(w)} }`: `cfg` is unused.
  - There is no NO_COLOR or color-profile handling in `internal/` or `cmd/`, so behavior relies on Bubble Tea/Lip Gloss v2 detection (**needs-check**).
  - The composer focus rail differs between focused and unfocused only by color and bold (`composer.go:50-66`).
  - View re-emits an OSC 11 background from `m.theme` every render (`theme_settings.go:64-67`). Whether it is skipped under NO_COLOR and reset on exit is unverified.
  - `HistoryChatSource.run` is a raw goroutine (`history_chat.go:60`). A panic there kills the process without Bubble Tea's terminal restore.
- **Problem:** Under a monochrome profile, focus and selection cues may disappear. A panic in a non-Tea goroutine leaves the terminal in raw/alt-screen mode.
- **Recommendation:**
  1. needs-check first: run `NO_COLOR=1 twi chat --mock` in a PTY. Record whether OSC 11 is emitted and reset on quit, and what the composer looks like. Write the result to `docs/ui-v2-validation.md`.
  2. Add a non-color focus cue: rail glyph `▌` focused vs `│` unfocused.
  3. Either use `cfg` in `programOptions` (e.g. to disable OSC 11 when NO_COLOR is set) or drop the parameter.
  4. Wrap `HistoryChatSource.run` (and any other app-owned goroutine) in `defer func(){ if r := recover(); r != nil { emit ConnectionFailed with detail "internal error"; log } }()`.
- **Target:** `internal/app/shell.go`, `internal/app/composer.go`, `internal/app/history_chat.go`
- **Depends on:** none
- **Skills:** rust-linux-apps (terminal restore), frontend-ui-engineering
- **Initial-review ref:** PLAN.md §10 A7

## Rejected

No finding was rejected outright. These sub-claims were removed or corrected:

- **FEAT-002, theme O(n²) label width:** dropped. `themeSettingsNames` is a `sync.OnceValue` over a small fixed preset list, so the cost is negligible and has no maintenance impact.
- **FEAT-002, "theme picker has its own windowing":** corrected. It reuses `paletteWindowStart` directly (`theme_settings.go:200`); only the selection marker differs.
- **FEAT-005, "the query is hidden for the rest of the session":** corrected. The picker state resets on reopen (`channel_picker.go:61`). What persists is the never-retried follow fetch.
- **FEAT-008, "widestLine/centeredPlainLine/centeredFittedLine are used by composer/components/pane/theme":** wrong. They are used only in `splash.go`. Only `revealDisplayCells` and `clampFraction` cross files.
- **FEAT-013, severity high:** lowered to medium (small local file write; real but rarely slow).
- **FEAT-016, "move to internal/app/apptest":** replaced. That package cannot be imported by app's internal tests (import cycle). The recommendation now moves the fake into `_test.go` plus a cli-local stub.
- **FEAT-016, "nextReveal is mock-only":** wrong. `nextRevealID` (`shell.go:2388`) uses it on the live path.
- **FEAT-018, "moderation events notify":** wrong. Moderation arrives as `ModerationEvent`, not as a `ChatMessage` with `SystemEventID`, so the "Moderation" label case is unreachable from the live source.
- **FEAT-020, "a redactor built per line is expensive":** corrected. `auth.NewRedactor()` with no secrets is a trivial struct. The real cost is the second redact pass.
- **FEAT-027, cited lines 112/149/225:** wrong. The `err.Error()` sites are `debug.go:72,79,268`, `shell.go:733,2359`.
