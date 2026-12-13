package animation

import (
	"time"

	"github.com/worxbend/twi/internal/theme"
)

const bounceTrail = 3

// bounceCells draws the label at its current position on the track, preceded
// by progressively fainter ghosts of the positions it just left. Ghosts are
// drawn before the label so the label always wins any overlap.
func bounceCells(units []textCluster, cfg TextConfig, elapsed time.Duration) []TextCell {
	width := clustersWidth(units)
	track := max(cfg.Width, width)
	travel := track - width
	if travel <= 0 {
		return staticTextCells(units, cfg)
	}

	position, direction := pingPong(phaseColumns(elapsed, cfg), travel)
	row := newColumnTrack(track, cfg.Base)
	for ghost := bounceTrail; ghost >= 1; ghost-- {
		at := position - direction*ghost
		if at < 0 || at > travel {
			continue
		}
		intensity := float64(bounceTrail-ghost+1) / float64(bounceTrail+1)
		row.draw(at, units, theme.Mix(cfg.Trail, cfg.Base, intensity), false)
	}
	row.draw(position, units, cfg.Base, cfg.Bold)
	return row.cells()
}

// pingPong maps a monotonic step count onto a position in [0,travel] that
// reverses at each end, plus the direction it is currently moving.
func pingPong(steps, travel int) (int, int) {
	if travel <= 0 {
		return 0, 1
	}
	position := wrapIndex(steps, travel*2)
	if position <= travel {
		return position, 1
	}
	return travel*2 - position, -1
}

// columnTrack is a fixed-width row of terminal cells. Wide clusters occupy
// their first column and mark the rest as continuations, so overlapping draws
// can never widen or narrow the rendered track.
type columnTrack struct {
	columns []TextCell
	filled  []bool
	base    string
}

func newColumnTrack(width int, base string) *columnTrack {
	track := &columnTrack{
		columns: make([]TextCell, width),
		filled:  make([]bool, width),
		base:    base,
	}
	for i := range track.columns {
		track.columns[i] = TextCell{Text: " ", Foreground: base}
	}
	return track
}

func (t *columnTrack) draw(column int, units []textCluster, foreground string, bold bool) {
	for _, unit := range units {
		if unit.width <= 0 {
			continue
		}
		if column >= len(t.columns) {
			return
		}
		if column >= 0 && column+unit.width <= len(t.columns) {
			for offset := range unit.width {
				t.clearCell(column + offset)
			}
			t.columns[column] = TextCell{Text: unit.text, Foreground: foreground, Bold: bold}
			t.filled[column] = false
			for offset := 1; offset < unit.width; offset++ {
				t.columns[column+offset] = TextCell{}
				t.filled[column+offset] = true
			}
		}
		column += unit.width
	}
}

// clearCell resets col to a blank cell, along with any wide cluster that owns
// col or continues past it, so overwriting part of a multi-cell glyph never
// leaves a dangling continuation or widens or narrows the track.
func (t *columnTrack) clearCell(col int) {
	if col < 0 || col >= len(t.columns) {
		return
	}
	if t.filled[col] {
		for owner := col - 1; owner >= 0; owner-- {
			if !t.filled[owner] {
				t.clearCell(owner)
				return
			}
		}
		t.columns[col] = TextCell{Text: " ", Foreground: t.base}
		t.filled[col] = false
		return
	}
	t.columns[col] = TextCell{Text: " ", Foreground: t.base}
	t.filled[col] = false
	for k := col + 1; k < len(t.filled) && t.filled[k]; k++ {
		t.columns[k] = TextCell{Text: " ", Foreground: t.base}
		t.filled[k] = false
	}
}

func (t *columnTrack) cells() []TextCell {
	cells := make([]TextCell, 0, len(t.columns))
	for index, cell := range t.columns {
		if t.filled[index] {
			continue
		}
		cells = append(cells, cell)
	}
	return cells
}
