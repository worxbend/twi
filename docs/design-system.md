# TUI design system

`twi`'s terminal UI is styled from a small, semantic design system rather
than ad-hoc color choices. This document is the map: what the tokens are,
what components exist, and the rules every surface follows.

## Token layer (`internal/theme`)

A `Palette` is the user's nine raw colors (built-in preset or `custom` in
`config.toml`). `theme.For(palette)` derives the larger `Tokens` vocabulary
every component styles from:

| Token | Role |
| --- | --- |
| `Canvas` | Deepest app background, behind every pane and in the gutter between panes. |
| `Surface` | Standard panel fill: pane bodies, the status bar, the help bar, the composer's draft rows. |
| `SurfaceHi` | Raised fill: keycaps, prompt rows, the focused sidebar row, quiet badges and pills. |
| `Track` | Resting chrome: the tab strip behind its pills, meter troughs. |
| `Text` / `Muted` / `Faint` | Body text, the raw muted hue, and decoration only (separators such as `·`, track glyphs). |
| `MutedText` / `HintText` | Secondary text that clears 4.5:1 on the page: clocks, author meta, placeholders, quiet rows (`MutedText`); status labels and help labels (`HintText`). |
| `AccentText` / `SuccessText` / `WarningText` / `ErrorText` | The semantic hues corrected to clear 4.5:1 as text on `Background` and `Surface`. The solid fills keep the raw hues. |
| `Accent` / `AccentSoft` / `OnAccent` | Accent hue, its washed-into-surface selection fill, and guaranteed-readable text on the accent itself. |
| `Border` / `BorderSoft` | Frames and quiet dividers. `Border` is the palette border walked toward the foreground until it clears 1.2:1 on `Canvas`, so a frame never vanishes where a light scheme's border sits on the darkened canvas; a border that already clears keeps its exact color (`TestBorderClearsFrameContrastOnCanvas`). |
| `Success` / `Warning` / `Error` / `Info` | Semantic state hues for solid pills, each with an `On*` readable partner. `Info` intentionally rides the accent hue. |
| `Selection` / `SelectionText` | Background of the highlighted row in any list (the accent wash) and the text on it. |
| `EmoteChip` / `EmoteOnChip` | The wash behind an emote when `highlight_emotes` is on, and the emote text on it. Emoji never get a chip. |

Two helpers make colors that are not tokens, always from tokens or palette
fields: `theme.Mix` blends two (the chat card tint, the neutral card fills),
and `theme.IdentityColor` picks a chatter's or channel's stable readable hue
(names, card bars, activity channel tags). `theme.ContrastCorrectedForeground`
swaps a foreground that misses 4.5:1 on its fill for a fallback, which the
active tab pill, the unread pill and the selected mention chip use for their
text (the `pillFG` color).

Rules:

- Components ask for a token (or a `theme.Kind`), never a raw palette field
  or literal color. A new preset restyles every component at once.
- Every derivation passes broken custom-theme hex through unchanged instead
  of inventing colors, so a malformed theme degrades quietly, never fatally.
- On-colors meet the same 4.5:1 contrast floor the rest of the UI enforces
  (`TestForOnColorsAreReadable` checks every built-in preset). Text roles
  are held to it by `TestTokenPairsReadable`, `TestHintTextClearsTextContrast`,
  `TestSelectionTextClearsTextContrast` and, for chat rows,
  `render.TestEveryRenderedPairIsReadable`; sidebar inks by
  `chrome.TestSidebarInksAreReadableOnEveryPreset`. A glyph whose color
  misses 3:1 on its row (a sidebar connection mark, the active edge) takes
  the row's text color, and its shape alone carries the meaning.

## Glyph set

Chrome draws only single-width glyphs from the Basic Multilingual Plane:
box drawing, block elements, arrows, geometric shapes and a few symbols.
No emoji appear in chrome, because a terminal may draw an emoji two cells
wide (or not at all) and shift the frame around it. Emoji inside chat
messages are user content and stay as typed. `termtext.Width` measures every
glyph below as one cell; `TestPaneIconsAreSingleCellGlyphs` pins the pane
icons to the Arrows, Mathematical Operators and Geometric Shapes blocks.

| Where | Glyphs |
| --- | --- |
| Pane title icons (`app/chrome/pane.go`) | `▤` Chat, `≡` Channels and Open Channel, `↯` Activity, `◎` Stream Info, `◇` Stream Markers, `◐` Themes, `◡` Emote Search, `▦` Category Search, `⊙` Inspect, `▸` Command Palette |
| Frames (panes, composer card, preview card) | `╭ ╮ ╰ ╯ ─ │`; the focused composer's left edge is `┃` |
| Separators and cuts | `·` between parts of one label (`Channels · 3`, `#alpha · ready`), `…` ends every shortened label, `−` (minus sign) in `−3 left` |
| Status bar | `●` in the LIVE pill and before the connection state |
| Channel sidebar | `▌` active edge; `●` connected, `◌` connecting or not yet reported, `✕` disconnected or failed; ` ✕` close affordance on the focused row |
| Chat cards | `▎` card bar; badge glyphs (`badge_mode = "glyph"`): `◉` broadcaster, `⚔` moderator, `◆` VIP, `★` subscriber, `♦` founder, and the rest in `render/badges.go`; `✦` first message |
| Activity column | `★` Twitch event, `◈` cheer, `♥` follow, `✂` clip, `●` stream live/offline, `→` join, `←` leave, `⇄` stored join/leave burst, `·` channel opened or closed |
| Composer | `↩` reply chip, `█` block cursor, `@` before the mention chips |
| Overlays | ` ❯ ` search prompt, `> ` selected row, `❯ ` highlighted theme, `██` swatch (`··` for an unset custom color), `↑/↓` in the theme page's key hints |
| Splash and empty state | block logo, `✦`, `◌ ◐ ◓ ●` boot phases, `◆` scanner, `▏…█` eighth-cell meter |

A new chrome glyph has to measure one cell with `termtext.Width`, must not
default to emoji presentation, and gets a row here.

## Component kit (`internal/app/widget`, `internal/app/chrome`)

The reusable renderers the chrome is built from. They build styled `Run`s or
exact-width, grapheme-safe lines with an explicit background on every cell
(an inner ANSI reset must never expose the terminal's default background).
`widget` holds the kit the shell and `chrome` share; `chrome` draws the
fixed shell chrome from plain values, holds no state and reads no clock.
Each entry lives in `internal/app/widget/components.go` unless it names
another file:

- `RenderRuns` — draw styled runs on a background, padded/truncated to width.
- `chrome.RenderStatusBar` (`internal/app/chrome/status.go`) — the two-zone
  status bar: solid semantic pills (LIVE, REC, HISTORY, dropped) with dimmed
  pulse-beat variants, then label/value telemetry; `chrome.FitStrip` drops
  whole segments, lowest priority first, and cuts only elastic text with `…`.
- `chrome.RenderTabBar` / `chrome.LayoutTabBar` (`internal/app/chrome/tabbar.go`)
  — segmented tab pills and the `@user · #channel` chip; mouse hit-testing
  reads the same `TabStrip`, so drawn and clicked pills cannot drift.
- `chrome.PaneTitleLine` (`internal/app/chrome/frame.go`) — the rounded
  `╭─ ▤ Chat · #alpha ─╮` frame title row with single-cell glyph icons.
- `chrome.SidebarInks` (`internal/app/chrome/sidebar.go`) — the channel
  sidebar's rows (`Line`) and footer hint (`Hint`), from styles formatted once
  per theme. Text clears 4.5:1 on its row; a connection mark or the active
  edge whose color misses 3:1 takes the row's text color, and its glyph
  alone tells the state. `chrome.SidebarClose` is the close affordance the
  mouse hit test measures.
- `ActivityRows` / `ActivityLook.Line` (`internal/app/widget/activity_rows.go`)
  — the activity column's rows: membership runs collapsed on screen only,
  one glyph per kind, channel tags and the `…` cut. `NewActivityInks`
  formats their styles once per theme as `Ink`s, which
  `StyledLine.WriteInk` (`styled_line.go`) draws byte for byte as
  `StyledText` would.
- `widget.Keycap` (`components.go`) — one key as a raised, bold accent
  ` keys ` button on `SurfaceHi`; the help bar, the reply chip's `esc` and
  the mention chips' `tab` all draw keys with it.
- `chrome.RenderHelpBar` (`internal/app/chrome/helpbar.go`) — help rows of
  keycap + quiet `HintText` label hints from the `widget.KeyBindings` table
  (`widget.HelpEntry`, each with a priority), and an optional badge pill flush
  right (the chat source, `Text` on `SurfaceHi`) ranked among them. A row
  too narrow for every hint leaves out whole hints and the badge, lowest
  priority first; a hint is never cut.
- `chrome.ComposerCard` / `chrome.ReplyChip` (`internal/app/chrome/composer.go`)
  — the composer's rounded input card and its reply chip; `widget.MentionChips`
  (`mention_strip.go`) gives the @mention suggestions as chips for the card's
  bottom border.
- `MessageCardRow` / `CardTint` (`row_paint.go`) — one chat row as a card
  row: the `▎ ` bar in the author's identity color (two cells from 12-cell
  rows up, none below) over `CardTint`, the card fill mixed from `Surface`
  toward the author's color (0.10 on even cards, 0.07 on odd ones).
- `JoinColumnsWith` (`pane_lines.go`) — side-by-side panes with the canvas
  gutter between them; the mouse hit test reads the same layout columns.
- `KeyBindingFor` / `HelpEntry` (`keymap.go`) — the one keymap table every
  hint reads (the help bar, the sidebar's footer hint), so a hint cannot
  name a key the handler does not bind.
- `progressBar` (`internal/app/components_shell.go`) — gradient meter
  advancing in eighth-cell steps over a track.
- `FilterListView` / `StylePickerLines` (`filter_list_view.go`,
  `filter_list_style.go`) — every searchable overlay: a ` ❯ query` prompt
  row on `SurfaceHi` (the placeholder muted and italic while the query is
  empty) with the match count (`widget.Count`, `27 commands`) flush right,
  then the entries, the selected one on the selection token behind a `> `
  marker. Each entry's quiet tag (`active`, `global`, `#channel`, `emoji`)
  and keycap sit flush right in one column; a narrow row cuts the label
  with `…` down to 12 cells, then drops the tag, then the keycap, whole.
- `FieldRows` / `StyleFormLines` (`form.go`) — the key/value tables of
  Inspect and Stream Info: keys muted and padded to the longest one plus
  two cells, values in body text, a long value wrapped under a hanging
  indent; the selected field is the selection token behind a `> ` marker,
  and status rows keep their semantic failure/success/quiet colors.
- `widget.Cut` (`components.go`) — the one way a label is shortened: whole,
  or cut with `…` and any trailing ` ·` trimmed.
- `chrome.ThemePageLines` (`internal/app/chrome/themes.go`,
  `theme_preview.go`) — the full-screen theme page: the list with tones and
  swatches, and the preview card drawn from the highlighted palette's own
  tokens with the tab strip, status bar, card and composer renderers above.

## Surfaces

- **Tab bar** — segmented pills (` 1 Chat `, ` 2 Stream Info `, ` 3 Misc `)
  on the track token, one cell apart, starting at the left edge; the active
  tab is a solid bold accent pill, the others recede on the surface token.
  There is no `*` marker: the fill and the weight say which tab is active.
  The `@user · #channel` identity chip sits flush right; `@user` shows only
  when a Twitch login is configured.
- **Status line** — two zones on the surface token. The left zone is what
  the stream and connection are doing (` ● LIVE ` pill, uptime,
  `1,284 viewers`, `● connected`, alert pills and counts such as
  ` 2 dropped ` and `3 malformed`, the clear prompt, notices); the right
  zone is twi's own telemetry as label/value pairs (`mem 0MB`,
  `chat 0.0KB/s`, `channels 3`, `focus chat`) with `HintText` labels, `Text`
  values and `Faint` `·` separators. There is no `key=value` text.
- **Panes** — rounded frames with a single-cell glyph icon and the title in
  the top border (`≡ Channels · 3`, `▤ Chat · #alpha · 6 chatters`, or
  `~6 chatters` while the count is approximate), an accent left rail, the
  full frame lighting up on focus (`renderPane`), and a one-column canvas
  gutter between panes from 100 columns.
- **Chat messages** — one card per run of messages from one author: a
  `▎` accent bar in the author's identity color (the accent gradient for
  authorless notices, shimmering while a message arrives) over a surface
  tinted toward it, a blank gap row between authors (never the pane's
  first row, where the row above it shows instead), and the author named
  once (the grouped header, or the first inline row; continuations show
  only the clock). A grouped header too wide for its row breaks between its
  author meta parts and leaves out the ` · ` at the break. Emoji draw as plain glyphs; emotes get a chip at their
  own width.
- **Channel sidebar** — one row per open channel, `▌ ● #channel   3 `. The
  active channel is a full-width selection-token row with an accent `▌`
  edge and a bold name. A mark gives each channel's connection state by
  glyph and color: `●` connected (success), `◌` connecting or reconnecting
  (warning), `✕` disconnected, failed or closed (error), and a muted `◌`
  before any report. Unread messages show as a right-aligned accent pill
  (` 3 `, ` 99+ ` past 99); a local filter adds a muted `f`. While the
  sidebar has focus the highlighted row is raised (`SurfaceHi`) and ends
  in the `✕` close affordance, so focus reads without color. The last row
  is a muted hint, `space c  open channel`, read from the keymap entry of
  the key that opens a channel; it shows only while every channel fits
  above it with a blank row to spare. A narrow row drops the `f` before it
  cuts the name and the pill before the name keeps fewer than five cells;
  a cut name ends with `…`.
- **Activity column** — one row per event, ` HH:MM ◆ text`, newest at the
  bottom. Loud events draw a bold glyph and a bold actor: `★` Twitch events
  (raids, subs, gifts, announcements) in accent and `◈` cheers in warning.
  `♥` follows, `✂` clips and `●` stream live/offline keep their color at
  normal weight. Joins `→`, leaves `←`, a join/leave burst summary `⇄` and
  channel open/close `·` are muted throughout. Adjacent joins, or leaves, in
  one channel draw as one `+5 joined` / `−3 left` row; a run of one keeps the
  name, and the log keeps every event. Rows from the channel chat shows
  carry no channel; a background channel's row has a `#tag` in that
  channel's identity color, at most 8 cells and a quarter of the row, cut
  with `…`. Text that does not fit ends with `…`. As the column narrows the
  clock goes first (under 18 cells), then the glyph (under 12). The title
  counts the entries the log holds, not the rows on screen.
- **Composer** — a rounded input card across the full width, its draft row
  on the surface token. Idle, the frame is `Border` with a light `│` left
  edge and the placeholder `Message #channel…` in muted text; focused, the
  frame takes the shared focus gradient (accent with motion off), the left
  edge turns heavy (`┃`) and a block cursor blinks on the shared clock, so
  focus reads without color. While replying, a chip row above the draft
  reads ` ↩ Replying to @user · excerpt… ` on the selection token, cut with
  `…`, then an `esc` keycap. The bottom border carries `#channel · state`
  (the state in success, warning or error text: `ready`/`sent`,
  `queued`/`sending`, `failed`/`rate limited`), or while a name is being
  completed `@` and one chip per candidate (the selected one solid accent
  and bold, the others `Text` on `SurfaceHi`) then a `tab` keycap; the
  keycap goes before a chip does, and chips that do not fit are left out
  whole, never the selected one. On a
  terminal 16 rows tall or less the card is compact: the draft row over the
  bottom border, which then also carries the reply chip.
- **Help bar** — the bottom row(s), on the surface token: keycap hints
  (`ctrl+p palette`, `? help`, `q quit`, …) and the chat source as a pill
  on the right. `q` is the one quit key named there; `ctrl+c` stays in
  the expanded help (`?`), which shows one row per key group. While an
  overlay, the sidebar or Stream Info has the keys, the bar lists that
  surface's keys in the same keycap style.
- **Overlays** (command palette, pickers, inspector) and **form tabs**
  (Stream Info, Markers) — the shared row language above. The pane title
  names the overlay, so no row inside repeats it: the searchable ones open
  on the prompt row, Inspect and Stream Info on their first field.
- **Theme page** (`chrome.ThemePageLines`) — the list on the left: a muted
  header with the position (`23/58`) flush right in bold, then one row per
  theme with its `dark`/`light` tone (from the palette's own luminance,
  `theme.Palette.Light`) and seven swatches in the preset's colors. From 86
  body cells (a 90-column terminal) the highlighted theme's preview card
  sits beside the list, as long as the card keeps 40 cells (the list gives
  up its swatches first): a rounded `Preview · name · tone` frame around a
  sample of the shell in that palette — tab strip and status bar, two chat
  cards with identity colors and a mention, a raid row, a focused composer,
  and the nine palette colors as chips with their hex values (`unset` and
  dotted for an empty custom color). A short card keeps whole sections: the
  chat first, then the swatches, the composer, the strips and the raid row.
  The card reads no clock; its timestamps are fixed. The bottom row is the
  page's key hints as keycaps, dropped whole by priority like the help bar's.
- **Splash** — gradient logo, typewriter tagline, sub-cell boot meter; it
  lasts 2.5 seconds and any key skips it.

## Token usage by surface

Every surface draws from the tokens above. `pillFG` is
`theme.ContrastCorrectedForeground(Background, Accent, OnAccent)`, formatted
once per theme.

| Surface | Fill | Text and marks |
| --- | --- | --- |
| Tab bar | `Track`; inactive pills and the chip on `Surface`; active pill `Accent` | active label `pillFG` bold; inactive labels `HintText`; chip `@user` `HintText`, `·` `Faint`, `#channel` `Text` bold |
| Status bar | `Surface`; LIVE, REC, HISTORY ERROR and dropped pills `Error`, HISTORY REC `Success`, OFFLINE `SurfaceHi` | pills in their `On*` color (LIVE and REC dim to `SoftBadge(KindError)` on the off beat); uptime `ErrorText`; unread, malformed and the clear prompt `WarningText` bold; labels `HintText`, values `Text`, `·` `Faint` |
| Pane frames | `Canvas` around, `Surface` inside | frame `Border`, left rail and title `Accent` (the title bold); focused, the whole frame and the title take the shared focus gradient (plain `Accent` with motion off) |
| Chat cards | `theme.Mix(Surface, author, 0.10/0.07)`; authorless cards `SurfaceHi` and `Mix(Surface, SurfaceHi, 0.5)`; gap row `Surface` | bar `IdentityColor` of the author (the accent gradient for authorless cards, shimmering while a message arrives); clock and meta `MutedText`; emotes `EmoteOnChip` on `EmoteChip` when highlighted |
| Channel sidebar | rows `Surface`; active row `Selection`; focused row `SurfaceHi`; unread pill `Accent` | names `Text` (active `SelectionText` bold); `▌` `Accent`; marks `SuccessText`, `WarningText`, `ErrorText`, `MutedText`; pill `pillFG` bold; hint `MutedText` with bold keys |
| Activity column | `Surface` | clock and quiet rows `MutedText`; `★` `AccentText` and `◈` `WarningText`, bold, with a bold actor; `♥` and `●` `SuccessText`, `✂` `WarningText`; channel tags `IdentityColor` of the channel |
| Composer card | draft rows `Surface`, border on `Canvas`; reply chip `Selection`; mention chips `SurfaceHi`, the selected one `Accent` | frame `Border` idle, focus gradient focused; placeholder `MutedText`; footer `#channel` `Text` bold, `·` `Faint`, state `SuccessText`/`WarningText`/`ErrorText`; reply chip `SelectionText`; chips `Text`, selected `pillFG` bold; `@` `AccentText` bold |
| Help bar | `Surface`; keycaps and the source badge `SurfaceHi` | keys `AccentText` bold; labels `HintText`; badge `Text` |
| Overlays and forms | prompt row `SurfaceHi`; selected row `Selection` | ` ❯ ` `AccentText` bold; query `Text`; placeholder `MutedText` italic; count and tags `MutedText`; field keys `MutedText`, values `Text`; selected row `SelectionText` behind an `Accent` `> ` |
| Theme page preview | the highlighted palette's own tokens | the same rules as the surfaces it samples |

## States and degradation

- Visual states map to `theme.Kind`: neutral, accent, success, warning,
  error, info — plus focused (the shared focus gradient), selected (the
  `Selection` fill), and disabled/quiet (`MutedText`/`Faint`).
- Focus and selection never rest on color alone. The active tab pill is
  bold; the active sidebar row has the `▌` edge and a bold name; the
  focused sidebar row ends in ` ✕`; the focused composer has the heavy `┃`
  edge and a block cursor; a list's selected row has the `> ` marker (`❯ `
  on the theme page); the selected mention chip is bold; and the status
  bar's `focus` segment names the focused pane in words.
- Animation is frame-counter driven and honors `animation_mode = off|reduced`;
  every animated element has a static deterministic frame, and `View` reads
  no clock (`TestViewIsPureWithoutFrameTicks`).
- Every frame line is exactly the terminal's width at every size
  (`TestViewShapeSweep`, `TestDashboardSweepDrawsExactWidthLines`). Small
  terminals degrade by dropping decoration, never function: a strip drops
  whole segments, and a label it has to shorten ends in `…`. Nothing is cut
  mid-word without one. Text content is identical in every mode, which is
  what keeps the rendering tests green across restyles.

| Surface | As room runs out |
| --- | --- |
| Panes | From 100 columns a one-column gutter separates the panes; below that they touch. The side panes give way so chat keeps 32 columns. A pane title too long for its frame leaves out its trailing ` · ` parts whole, the last first (`Chat · #alpha · 6 chatters`, then `Chat · #alpha`, then `Chat`); only a first part that still does not fit ends in `…`. |
| Tab bar | Full labels and the chip, then number-only pills and the chip, then the chip without `@user`, then the active pill and `#channel`, then `#channel` cut with `…` (down to 3 cells), then the active pill alone. A label is never clipped. |
| Status bar | Segments drop whole, lowest priority first, and a lower one never outlives a higher one: telemetry goes first (anim, fps, chat rate, cpu, mem), the connection state, a history error and the clear prompt last. Only free-text segments (notices, send status, connection detail, the filter and notification summaries, a history error, the clear prompt) are cut, with `…`, down to 12 cells; the last segment left is cut down to 2. |
| Help bar | Whole hints by priority (`?` first, then `q`, `ctrl+p`, `i/o`, `r`, …); a wide hint gives way to narrower lower ones. The footer's source badge ranks after `space e` and before the in-view hints (`j/k`, `[/]`, `ctrl+e`, `1-4`), so it shows from 100 columns and never takes a higher hint's place (`widget.SourceBadgePriority`); the expanded help's badge goes before any hint. A hint is never cut. |
| Chat cards | The bar and its gap take two cells from 12-cell rows up and none below. The inline clock is a fixed 6-cell field, so names and text keep their columns. |
| Channel sidebar | The `f` filter mark goes before the name is cut, the unread pill before the name keeps fewer than 5 cells; a cut name ends with `…`. The footer hint needs a blank row under the channels and goes whole below 5 cells. |
| Activity column | The clock goes under 18 cells, the glyph under 12. A channel tag takes at most 8 cells and a quarter of the row and goes under 3. Text ends with `…`, and goes whole when fewer than 2 cells are left. |
| Composer | 3 rows (4 while replying); 2 rows (the draft over the bottom border) on terminals 16 rows tall or less, or when chat would keep fewer than 3 rows; plain text below 8 columns. The reply chip gives up its `esc` keycap below 12 cells; mention chips that do not fit are left out whole. |
| Overlays | A row cuts its label with `…` down to 12 cells, then drops its tag, then its keycap. |
| Theme page | The preview card sits beside the list from 86 body cells (a 90-column terminal) while it keeps 40 cells, the list giving up its swatches first; a short card keeps whole sections in the order chat, swatches, composer, strips, raid row. |
| Expanded help | 4 rows from 18 terminal rows, 3 from 14, 2 from 10; the help goes before chat would lose its last row. |
