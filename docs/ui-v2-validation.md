# Terminal v2 migration validation

On 2026-10-12, migrated to `charm.land/bubbletea/v2 v2.1.0` and
`charm.land/lipgloss/v2 v2.0.6`. Versions were checked against the Go module
proxy. API changes follow the upstream [Bubble Tea upgrade guide](https://github.com/charmbracelet/bubbletea/blob/main/UPGRADE_GUIDE_V2.md)
and [Lip Gloss upgrade guide](https://github.com/charmbracelet/lipgloss/blob/main/UPGRADE_GUIDE_V2.md).

The model now returns a native `tea.View`; its fields declare alternate screen,
mouse reporting, focus reporting, bracketed paste and the terminal background.
Bubble Tea owns terminal mode changes and restoration. Key presses/releases,
paste, mouse clicks/releases/motion/wheels use their native v2 messages. Pasted
text reaches active inputs directly, so pasted shortcut names cannot invoke
commands or send a message. Alt tab shortcuts use key codes, including events
without printable text. Border-inclusive v2 style dimensions preserve the
existing pane sizes and mouse hitboxes.

The keyboard and terminal-event controller lives in `internal/app/keyboard.go`;
view assembly lives in `internal/app/shell_view.go`. Existing render, animation,
Unicode width, picker, composer, resize, mouse and theme tests remain in place.
Text assertions inspect visible text where v2 adds ANSI style segmentation;
color/rail/background tests still inspect styled output. No v1 terminal imports,
compatibility wrappers or `termenv` dependency remain.

Executed checks:

```sh
go test ./internal/app ./internal/render ./internal/theme ./internal/animation
go test -race ./internal/app ./internal/render ./internal/theme ./internal/animation
go build -o /tmp/twi-ui-v2 ./cmd/twi
python3 scripts/test-tui-pty.py /tmp/twi-ui-v2
```

All passed. The Unix PTY smoke exercises keyboard navigation, bracketed Unicode
paste, focus/blur, mouse wheel/click/release, resizing and three exit paths:
`q` at 80x24, `ctrl+c` at 32x12 and SIGTERM at 120x30. It checks alternate-screen,
paste, focus and mouse modes are disabled after exit and the original termios
state is restored. SIGTERM returns 143, matching the process signal contract.
Model tests separately assert that paste cannot send or invoke shortcuts,
key releases and mouse drags do not trigger actions, native alt+2 switches tabs,
and focus/resize preserve Unicode drafts.

These tests use the deterministic mock source. They do not demonstrate live
Twitch credentials, a physical terminal emulator's rendering or controlled-channel
chat behavior. Those checks still need that environment.

A later controlled pass launched the production EventSub TUI against the
user-authorized `worxbend` channel using the private existing read grant. The
same PTY input/restoration matrix passed q at80x24, Ctrl+C at32x12, and SIGTERM
at120x30. No composer sends were performed. The test verifies launch/input and
terminal lifecycle; it does not independently assert subscription readiness.
The separate live recorder/producer suite did verify EventSub readiness and
message delivery. See [automation validation](automation-validation.md).

## NO_COLOR and pane glyphs (2026-11-30)

Checked `twi chat --mock --channel alpha` in a Unix PTY at 100×24 with
`TERM=xterm-256color` and `COLORTERM=truecolor`. Space skipped the splash,
then `q` quit. The same run with `NO_COLOR=1` is the monochrome case.

`NO_COLOR` does not suppress OSC 11. Both runs sent one background set,
`\x1b]11;#16121e\x07` (the theme background), and one reset, `\x1b]111\x07`,
after `q`. Bubble Tea writes that set from `View.BackgroundColor` and the
reset on exit; colour-profile detection is separate. Direct colour SGR
(`38;2`, `48;2`, `38;5`, `48;5`) was 6566 sequences in the colour run and 0
with `NO_COLOR=1`. The colour capture was 155696 bytes; the `NO_COLOR=1`
capture was 38396. Bold and cursor movement remain. The idle composer still
drew `│` before `Message #alpha…` and `✉ Chat · #alpha · ready`. Frame
titles still used emoji: `💬` on Chat and `⚡` on Activity. One channel at
100 columns does not open the sidebar, and this pass did not open overlays,
so the other pane emoji were not on screen. The focused composer glyph `▌`
is covered by `TestComposerFocusCueIsAGlyph`, not by this quit-from-idle PTY.

`termtext.Width` (x/ansi grapheme width), not the PTY, measures the glyphs.
A PTY does not report how a real terminal paints them. Two cells: 💬 📡 ⚡ 📺
🎨 😀 🎮 🔎 👥. One cell: ⏺ ⌘ ▌ │, and the narrow fallbacks
`# @ ! i o * : g ? >`.

## Charm stack update (2026-12-18)

Moved to `charm.land/bubbletea/v2 v2.4.1`, `charm.land/lipgloss/v2 v2.1.1` and
`github.com/charmbracelet/x/ansi v0.12.1`, each with `go get` by name. The
code builds against the new APIs unchanged. The view goldens, the render
goldens and the four docs screenshots regenerate byte for byte, and the PTY
smoke passes its three exit paths.

Since v2.1.3, `Program.Run` returns, after a normal quit, the first frame
write the terminal refused during the session. A tty a parent left
non-blocking refuses a write with EAGAIN when its reader stalls, and a hung-up
terminal answers EIO or EPIPE. The interactive shell treats those three write
errors as a normal exit (`runShell` in `internal/app/run.go`), so it still
exits 0 after `q`. Any other error, including a read error or ENOSPC, still
exits 1. So does a failed write of the one frame `twi chat` prints when
stdout is not a terminal, whatever the errno. When SIGINT or SIGTERM ends the
shell, `twi chat` prints nothing on stderr, and `cmd/twi` exits 130 or 143.

A probe that sets the PTY non-blocking and stalls the reader through 60
resizes exits 1 on the new libraries without that handling, with `mock chat:
bubbletea: error flushing update to the writer: write /dev/stdout: resource
temporarily unavailable`; with it, the probe exits 0 with empty stderr. With
stderr in a file, `kill -INT` and `kill -TERM` of `twi chat --mock` exit 130
and 143 with empty stderr and restore the terminal modes and termios.

`BenchmarkTUIWorkload` (Ryzen 7 5700X, Go 1.27.5, `GOMAXPROCS=16`, ten
interleaved one-second samples of the old and new test binaries) keeps the
same allocations and bytes per op. Time rose 1.1% (geomean): 1.0% to 2.5% in
the four cases where benchstat found a change (p <= 0.005), and no change in
quiet-one and busy-animated. The benchmark draws the model view without the
Bubble Tea renderer, so the change comes from Lip Gloss, x/ansi and the
modules under them, not from the renderer.
