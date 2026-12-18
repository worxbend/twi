package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// --- ANSI to SVG ---------------------------------------------------------
//
// A minimal SGR interpreter: enough to reproduce what lipgloss emits (24-bit
// foreground/background, bold, italic, strikethrough, reset). Cells are laid
// out on a fixed grid using display width, so double-width emoji stay aligned
// exactly as they do in a terminal.

const (
	svgCellWidth  = 8.4
	svgLineHeight = 18.0
	svgFontSize   = 14.0
	svgPadding    = 18.0
	svgTitleBar   = 34.0
)

type svgCell struct {
	text          string
	width         int
	fg            string
	bg            string
	bold          bool
	italic        bool
	strikethrough bool
}

func ansiToSVG(rendered, title string) string {
	grid, columns := buildSVGGrid(rendered)
	bodyWidth := float64(columns)*svgCellWidth + svgPadding*2
	bodyHeight := float64(len(grid))*svgLineHeight + svgPadding*2 + svgTitleBar

	var b strings.Builder
	writeSVGChrome(&b, bodyWidth, bodyHeight, backgroundOf(grid), title)
	fmt.Fprintf(&b, `<g font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,'DejaVu Sans Mono',monospace" font-size="%.0f">`+"\n", svgFontSize)
	for row, cells := range grid {
		y := svgTitleBar + svgPadding + float64(row)*svgLineHeight
		writeSVGRow(&b, cells, y)
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

func buildSVGGrid(rendered string) ([][]svgCell, int) {
	lines := strings.Split(strings.TrimRight(stripOSC(rendered), "\n"), "\n")
	grid := make([][]svgCell, 0, len(lines))
	columns := 0
	for _, line := range lines {
		cells := parseANSILine(line)
		width := 0
		for _, cell := range cells {
			width += cell.width
		}
		if width > columns {
			columns = width
		}
		grid = append(grid, cells)
	}
	if columns == 0 {
		columns = 80
	}
	return grid, columns
}

func writeSVGChrome(b *strings.Builder, width, height float64, frame, title string) {
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`+"\n",
		width, height, width, height, escapeXML(title))
	b.WriteString(`<defs><filter id="s" x="-4%" y="-4%" width="108%" height="112%"><feDropShadow dx="0" dy="10" stdDeviation="14" flood-color="#000" flood-opacity="0.45"/></filter></defs>` + "\n")

	// Window chrome: rounded frame plus the three traffic-light dots, so the
	// screenshot reads as a terminal window rather than a wall of text.
	fmt.Fprintf(b, `<rect x="0" y="0" width="%.0f" height="%.0f" rx="12" fill="%s" filter="url(#s)"/>`+"\n", width, height, frame)
	fmt.Fprintf(b, `<rect x="0" y="0" width="%.0f" height="%.0f" rx="12" fill="#000" fill-opacity="0.22"/>`+"\n", width, svgTitleBar)
	for i, color := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="6" fill="%s"/>`+"\n", 20+float64(i)*20, svgTitleBar/2, color)
	}
	fmt.Fprintf(b, `<text x="%.1f" y="%.1f" font-family="ui-monospace,SFMono-Regular,Menlo,Consolas,monospace" font-size="12" fill="#ffffff" fill-opacity="0.55" text-anchor="middle">%s</text>`+"\n",
		width/2, svgTitleBar/2+4, escapeXML(title))
}

func writeSVGRow(b *strings.Builder, cells []svgCell, y float64) {
	column := 0
	// Backgrounds first so text always paints on top of its own chip.
	for _, cell := range cells {
		if cell.bg != "" && cell.width > 0 {
			fmt.Fprintf(b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`,
				svgPadding+float64(column)*svgCellWidth, y, float64(cell.width)*svgCellWidth, svgLineHeight, cell.bg)
		}
		column += cell.width
	}
	column = 0
	for _, cell := range cells {
		// Whitespace-only runs contribute nothing beyond the background
		// rect already drawn above.
		if strings.TrimSpace(cell.text) == "" {
			column += cell.width
			continue
		}
		attrs := ""
		if cell.bold {
			attrs += ` font-weight="600"`
		}
		if cell.italic {
			attrs += ` font-style="italic"`
		}
		if cell.strikethrough {
			attrs += ` text-decoration="line-through"`
		}
		fill := cell.fg
		if fill == "" {
			fill = "#e6e6e6"
		}
		// textLength pins each run to an exact cell count. Without it the
		// font's natural advance drifts from the grid over a long line and
		// the right-hand columns walk off the edge.
		fmt.Fprintf(b, `<text x="%.2f" y="%.2f" fill="%s"%s textLength="%.2f" lengthAdjust="spacingAndGlyphs" xml:space="preserve">%s</text>`,
			svgPadding+float64(column)*svgCellWidth, y+svgFontSize, fill, attrs,
			float64(cell.width)*svgCellWidth, escapeXML(cell.text))
		column += cell.width
	}
	b.WriteString("\n")
}

// backgroundOf picks the most common background color as the window fill, so
// the frame matches whatever theme the scene was rendered in.
func backgroundOf(grid [][]svgCell) string {
	counts := map[string]int{}
	for _, row := range grid {
		for _, cell := range row {
			if cell.bg != "" {
				counts[cell.bg] += cell.width
			}
		}
	}
	best, bestCount := "#12131a", 0
	for color, count := range counts {
		if count > bestCount {
			best, bestCount = color, count
		}
	}
	return best
}

// stripOSC removes OSC sequences (twi emits OSC 11 to set the terminal
// background), which carry no glyphs and would otherwise leak into the text.
func stripOSC(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); {
		if value[i] == 0x1b && i+1 < len(value) && value[i+1] == ']' {
			j := i + 2
			for j < len(value) {
				if value[j] == 0x07 {
					j++
					break
				}
				if value[j] == 0x1b && j+1 < len(value) && value[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
			continue
		}
		b.WriteByte(value[i])
		i++
	}
	return b.String()
}

func parseANSILine(line string) []svgCell {
	var cells []svgCell
	var current svgCell
	flush := func() {
		if current.text != "" {
			cells = append(cells, current)
		}
		current.text = ""
		current.width = 0
	}

	state := svgCell{}
	runes := []rune(line)
	for i := 0; i < len(runes); {
		if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '[' {
			j := i + 2
			for j < len(runes) && runes[j] != 'm' && !isANSIFinal(runes[j]) {
				j++
			}
			if j < len(runes) && runes[j] == 'm' {
				flush()
				applySGR(&state, string(runes[i+2:j]))
				current.fg, current.bg = state.fg, state.bg
				current.bold, current.italic, current.strikethrough = state.bold, state.italic, state.strikethrough
			}
			i = j + 1
			continue
		}
		// Consume one grapheme cluster so emoji and combining marks stay whole,
		// measured as termtext and lipgloss measure it.
		cluster, width := ansi.FirstGraphemeCluster(string(runes[i:]), ansi.GraphemeWidth)
		if cluster == "" {
			cluster = string(runes[i])
		}
		current.fg, current.bg = state.fg, state.bg
		current.bold, current.italic, current.strikethrough = state.bold, state.italic, state.strikethrough
		current.text += cluster
		current.width += width
		i += len([]rune(cluster))
	}
	flush()
	return cells
}

func isANSIFinal(r rune) bool {
	return r >= 0x40 && r <= 0x7e && r != '[' && r != ';'
}

func applySGR(state *svgCell, params string) {
	if params == "" {
		params = "0"
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		switch parts[i] {
		case "", "0":
			state.fg, state.bg = "", ""
			state.bold, state.italic, state.strikethrough = false, false, false
		case "1":
			state.bold = true
		case "3":
			state.italic = true
		case "9":
			state.strikethrough = true
		case "22":
			state.bold = false
		case "23":
			state.italic = false
		case "29":
			state.strikethrough = false
		case "39":
			state.fg = ""
		case "49":
			state.bg = ""
		case "38", "48":
			if i+4 < len(parts) && parts[i+1] == "2" {
				color := rgbHex(parts[i+2], parts[i+3], parts[i+4])
				if parts[i] == "38" {
					state.fg = color
				} else {
					state.bg = color
				}
				i += 4
			}
		}
	}
}

func rgbHex(r, g, b string) string {
	value := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return n
	}
	return fmt.Sprintf("#%02x%02x%02x", value(r), value(g), value(b))
}

func escapeXML(value string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	)
	return replacer.Replace(value)
}
