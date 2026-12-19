package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/termtext"
)

type commandPaletteState struct {
	// widget.FilterList holds the typed query and the highlighted row,
	// shared with the other searchable overlays so they cannot drift apart.
	widget.FilterList
}

func toggleCommandPalette(m *shellModel) {
	if m.overlays.active == overlayPalette {
		closeOverlay(m, overlayPalette)
		return
	}
	openOverlay(m, overlayPalette)
	m.overlays.palette = commandPaletteState{}
	refreshPaletteReveal(m, visibleCommandPaletteCommands(*m), m.now())
}

// refreshPaletteReveal (re)builds the command-palette typewriter reveal
// whenever the visible result lines change (query edits, selection moves,
// resize) and advances it when the content is unchanged. visible is the
// palette's filtered command list for the current query, which the key and
// paste handlers have already computed. Reuses the same internal/animation
// Sequence machinery that reveals chat rows.
func refreshPaletteReveal(m *shellModel, visible []commandPaletteCommand, now time.Time) {
	if m.overlays.active != overlayPalette || m.motion.off() {
		m.frames.paletteRevealSeq = reveal.Sequence{}
		m.frames.paletteRevealKey = ""
		return
	}
	layout := m.layout()
	if layout.overlayKind != overlayPalette || layout.overlay.contentHeight <= 0 {
		return
	}
	contentWidth := layout.width
	if layout.overlay.framed {
		contentWidth = max(layout.width-4, 1)
	}
	lines := paletteRows(visible, m.overlays.palette.FilterList, contentWidth, layout.overlay.contentHeight).Lines
	key := strings.Join(lines, "\x00")
	if key == m.frames.paletteRevealKey {
		m.frames.paletteRevealSeq.Advance(now)
		return
	}
	m.frames.paletteRevealKey = key
	m.frames.paletteRevealSeq = reveal.NewSequence(paletteLinesToRows(lines), m.motion.config, now)
}

func paletteLinesToRows(lines []string) []render.Row {
	rows := make([]render.Row, len(lines))
	for i, line := range lines {
		if line == "" {
			continue
		}
		rows[i] = render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: line}}}
	}
	return rows
}

// paletteRevealedLines substitutes the typewriter-revealed partial text for
// each line when animation is enabled and the reveal state matches the
// current content; otherwise it falls back to the fully rendered lines
// (animation off, or a resize/content change the reveal hasn't caught up to
// yet, which self-heals on the next tick).
func paletteRevealedLines(m shellModel, lines []string, width int) []string {
	if m.motion.off() {
		return lines
	}
	frame := m.frames.paletteRevealSeq.Frame()
	if len(frame) != len(lines) {
		return lines
	}
	out := make([]string, len(lines))
	for i, row := range frame {
		out[i] = termtext.Fit(row.Plain(), width)
	}
	return out
}

func handleCommandPaletteKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		closeOverlay(m, overlayPalette)
		return nil
	case "enter":
		return executeCommandPaletteSelection(m)
	}
	// Everything else is either a key every searchable overlay shares or one
	// the palette ignores. The command table is built once per key. The
	// shared handler counts the rows for the query it leaves behind last, so
	// visible ends as the list the reveal draws.
	commands := commandPaletteCommands(*m)
	list := &m.overlays.palette.FilterList
	var visible []commandPaletteCommand
	countVisible := func() int {
		visible = filterCommandPaletteCommands(commands, list.Query)
		return len(visible)
	}
	page := widget.FilterListPage(m.layout().overlay.contentHeight, widget.FilterListHeaderRows(""))
	widget.HandleFilterListKey(msg, list, countVisible, page)
	refreshPaletteReveal(m, visible, m.now())
	return nil
}

// pasteIntoCommandPalette adds pasted text to the palette's query.
func pasteIntoCommandPalette(m *shellModel, text string) tea.Cmd {
	var visible []commandPaletteCommand
	m.overlays.palette.Paste(text, func() int {
		visible = visibleCommandPaletteCommands(*m)
		return len(visible)
	})
	refreshPaletteReveal(m, visible, m.now())
	return nil
}

func executeCommandPaletteSelection(m *shellModel) tea.Cmd {
	commands := visibleCommandPaletteCommands(*m)
	if len(commands) == 0 {
		closeOverlay(m, overlayPalette)
		return nil
	}
	command := commands[widget.DrawnSelection(m.overlays.palette.Selected, len(commands))]
	closeOverlay(m, overlayPalette)
	return command.run(m)
}

func visibleCommandPaletteCommands(m shellModel) []commandPaletteCommand {
	return filterCommandPaletteCommands(commandPaletteCommands(m), m.overlays.palette.Query)
}

func filterCommandPaletteCommands(commands []commandPaletteCommand, query string) []commandPaletteCommand {
	query = strings.TrimSpace(strings.ToLower(query))
	if query == "" {
		return commands
	}
	tokens := strings.Fields(query)
	filtered := make([]commandPaletteCommand, 0, len(commands))
	for _, command := range commands {
		if commandPaletteCommandMatches(command, tokens) {
			filtered = append(filtered, command)
		}
	}
	return filtered
}

func commandPaletteCommandMatches(command commandPaletteCommand, tokens []string) bool {
	fields := []string{
		string(command.action),
		command.title,
		command.shortcut,
		command.note,
		command.channel,
		strings.Join(command.keywords, " "),
	}
	haystack := strings.ToLower(strings.Join(fields, " "))
	for _, token := range tokens {
		if !strings.Contains(haystack, token) {
			return false
		}
	}
	return true
}

func commandPaletteView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   chrome.PaneIcon(chrome.PanePalette),
		title:  "Command Palette",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			rows := commandPaletteRows(m, width, height)
			rows.Lines = paletteRevealedLines(m, rows.Lines, width)
			return widget.StylePickerLines(tokens(m), rows, width)
		},
	})
}

func commandPaletteRows(m shellModel, width, height int) widget.FilterListRows {
	return paletteRows(visibleCommandPaletteCommands(m), m.overlays.palette.FilterList, width, height)
}

// paletteRows lays out commands, the palette's visible rows, under a prompt
// that shows list's query and the match count, with list's selection marked
// and each command's note and key flush right.
func paletteRows(commands []commandPaletteCommand, list widget.FilterList, width, height int) widget.FilterListRows {
	n := len(commands)
	view := widget.FilterListView{Query: list.Query, Placeholder: "search commands", Count: widget.Count(n, "command", "commands"),
		Labels: make([]string, n), Keys: make([]string, n), Tags: make([]string, n), Selected: list.Selected, Empty: widget.FilterListEmptyRow}
	for i, command := range commands {
		view.Labels[i], view.Keys[i], view.Tags[i] = command.title, command.shortcut, command.note
	}
	return view.Rows(width, height)
}
