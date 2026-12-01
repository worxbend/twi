package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/termtext"
)

type commandPaletteState struct {
	// filterList holds the typed query and the highlighted row, shared with
	// the other searchable overlays so they cannot drift apart.
	filterList
}

func toggleCommandPalette(m *shellModel) {
	if m.overlays.active == overlayPalette {
		closeOverlay(m, overlayPalette)
		return
	}
	openOverlay(m, overlayPalette)
	m.overlays.palette = commandPaletteState{}
	refreshPaletteReveal(m, visibleCommandPaletteCommands(*m), time.Now())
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
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := paletteRows(visible, m.overlays.palette.filterList, contentWidth, layout.overlay.contentHeight).Lines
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

func handleCommandPaletteKey(m shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		closeOverlay(&m, overlayPalette)
		return m, nil
	case "enter":
		return executeCommandPaletteSelection(m)
	}
	// Everything else is either a key every searchable overlay shares or one
	// the palette ignores. The command table is built once per key. The
	// shared handler counts the rows for the query it leaves behind last, so
	// visible ends as the list the reveal draws.
	commands := commandPaletteCommands(m)
	list := &m.overlays.palette.filterList
	var visible []commandPaletteCommand
	countVisible := func() int {
		visible = filterCommandPaletteCommands(commands, list.Query)
		return len(visible)
	}
	page := filterListPage(m.layout().overlay.contentHeight, filterListHeaderRows(""))
	handleFilterListKey(msg, list, countVisible, page)
	refreshPaletteReveal(&m, visible, time.Now())
	return m, nil
}

// pasteIntoCommandPalette adds pasted text to the palette's query.
func pasteIntoCommandPalette(m shellModel, text string) (shellModel, tea.Cmd) {
	var visible []commandPaletteCommand
	m.overlays.palette.Paste(text, func() int {
		visible = visibleCommandPaletteCommands(m)
		return len(visible)
	})
	refreshPaletteReveal(&m, visible, time.Now())
	return m, nil
}

func executeCommandPaletteSelection(m shellModel) (shellModel, tea.Cmd) {
	commands := visibleCommandPaletteCommands(m)
	if len(commands) == 0 {
		closeOverlay(&m, overlayPalette)
		return m, nil
	}
	command := commands[drawnSelection(m.overlays.palette.Selected, len(commands))]
	closeOverlay(&m, overlayPalette)
	// run mutates m, so it has to finish before m is returned: Go leaves the
	// order of a plain operand and a call in one return list unspecified.
	cmd := command.run(&m)
	return m, cmd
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
	return renderOverlayPane(m, overlayPaneSpec{
		icon:   m.paneIcon(panePalette),
		title:  "Command Palette",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			rows := commandPaletteRows(m, width, height)
			rows.Lines = paletteRevealedLines(m, rows.Lines, width)
			return stylePickerLines(tokens(m), rows, width)
		},
	})
}

func commandPaletteRows(m shellModel, width, height int) filterListRows {
	return paletteRows(visibleCommandPaletteCommands(m), m.overlays.palette.filterList, width, height)
}

// paletteRows lays out commands, the palette's visible rows, under a header
// that shows list's query, with list's selection marked.
func paletteRows(commands []commandPaletteCommand, list filterList, width, height int) filterListRows {
	header := " Command"
	if list.Query != "" {
		header += ": " + list.Query
	}
	labels := make([]string, len(commands))
	for i, command := range commands {
		labels[i] = command.title
		if command.shortcut != "" {
			labels[i] += "  " + command.shortcut
		}
	}
	view := filterListView{Header: header, Labels: labels, Selected: list.Selected, Empty: filterListEmptyRow}
	return view.Rows(width, height)
}
