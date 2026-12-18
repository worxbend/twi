package reveal

import (
	"slices"
	"time"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
)

const (
	defaultMaxQueued           = 32
	defaultFastInterval        = 20 * time.Millisecond
	defaultReducedInterval     = 80 * time.Millisecond
	defaultFastUnitsPerTick    = 1
	defaultReducedUnitsPerTick = 4
)

// Config controls reveal timing and queue bounds.
type Config struct {
	Mode                display.MotionMode
	MaxQueued           int
	FastInterval        time.Duration
	ReducedInterval     time.Duration
	FastUnitsPerTick    int
	ReducedUnitsPerTick int
}

// DefaultConfig returns the default fast reveal behavior.
func DefaultConfig() Config {
	return Config{
		Mode:                display.MotionFast,
		MaxQueued:           defaultMaxQueued,
		FastInterval:        defaultFastInterval,
		ReducedInterval:     defaultReducedInterval,
		FastUnitsPerTick:    defaultFastUnitsPerTick,
		ReducedUnitsPerTick: defaultReducedUnitsPerTick,
	}
}

// revealUnit is the smallest visible step of a reveal: the first end bytes of
// fragment frag on row row. A unit of splittable text ends one grapheme
// cluster after the previous unit; an atomic unit covers its whole fragment.
// Units are positions, not fragment copies, so a frame can reuse the rows'
// text instead of rebuilding it cluster by cluster (UI-006).
type revealUnit struct {
	row, frag, end int
}

// splitUnits lists the reveal units of rows in display order. An atomic
// fragment is one unit and a grapheme cluster holds at least one rune, so
// the slice is sized once, exactly for ASCII and plain CJK text.
func splitUnits(rows []render.Row) []revealUnit {
	n := 0
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if isAtomic(fragment) {
				n++
			} else {
				n += utf8.RuneCountInString(fragment.Text)
			}
		}
	}
	units := make([]revealUnit, 0, n)
	for rowIndex, row := range rows {
		for fragIndex, fragment := range row.Fragments {
			units = appendFragmentUnits(units, rowIndex, fragIndex, fragment)
		}
	}
	return units
}

// Sequence tracks deterministic reveal progress for a set of rendered rows.
type Sequence struct {
	rows         []render.Row
	units        []revealUnit
	visibleUnits int
	// complete marks a sequence that is finished without a unit list. Off
	// mode sets it so the grapheme split is skipped, and Done honours it.
	complete     bool
	lastAdvance  time.Time
	interval     time.Duration
	unitsPerTick int
	// frame caches the partial frame built for frameUnits visible units. The
	// view asks for the same frame several times between two reveal ticks,
	// and the rows never change within a sequence, so progress is the key.
	frame      []render.Row
	frameUnits int
}

// NewSequence creates reveal state for rows at now.
func NewSequence(rows []render.Row, cfg Config, now time.Time) Sequence {
	return newSequence(rows, cfg.resolve(), now)
}

// newSequence builds reveal state from an already-resolved config. Queue holds
// its config in that form, so enqueuing a message does not re-derive the same
// timings for every message that arrives.
func newSequence(rows []render.Row, cfg resolvedConfig, now time.Time) Sequence {
	if cfg.mode == display.MotionOff {
		return Sequence{
			rows:         cloneRows(rows),
			complete:     true,
			lastAdvance:  now,
			interval:     cfg.interval,
			unitsPerTick: cfg.unitsPerTick,
		}
	}
	return Sequence{
		rows:         cloneRows(rows),
		units:        splitUnits(rows),
		lastAdvance:  now,
		interval:     cfg.interval,
		unitsPerTick: cfg.unitsPerTick,
	}
}

// Done reports whether every reveal unit is visible.
func (s *Sequence) Done() bool {
	return s.complete || s.visibleUnits >= len(s.units)
}

// Advance moves the reveal forward according to now and returns true when the
// visible frame changed.
func (s *Sequence) Advance(now time.Time) bool {
	if s.Done() {
		return false
	}
	if s.interval <= 0 || s.unitsPerTick <= 0 {
		s.Complete()
		return true
	}
	elapsed := now.Sub(s.lastAdvance)
	if elapsed < s.interval {
		return false
	}

	ticks := int64(elapsed / s.interval)
	remaining := int64(len(s.units) - s.visibleUnits)
	ticksNeeded := (remaining-1)/int64(s.unitsPerTick) + 1
	if ticks >= ticksNeeded {
		s.Complete()
		s.lastAdvance = now
		return true
	}

	s.lastAdvance = s.lastAdvance.Add(time.Duration(ticks) * s.interval)
	s.visibleUnits += int(ticks * int64(s.unitsPerTick))
	return true
}

// Complete makes every reveal unit visible immediately.
func (s *Sequence) Complete() {
	s.complete = true
	s.visibleUnits = len(s.units)
}

// Frame returns rows with only the currently visible reveal units populated.
// While the reveal runs, the rows are cached until progress changes and are
// shared with every caller, so callers must treat them as read-only. A
// finished sequence returns a fresh copy that the caller owns.
func (s *Sequence) Frame() []render.Row {
	if len(s.rows) == 0 {
		return nil
	}
	if s.Done() {
		return cloneRows(s.rows)
	}
	if s.frame == nil || s.frameUnits != s.visibleUnits {
		s.frame = buildFrame(s.rows, s.units[:s.visibleUnits])
		s.frameUnits = s.visibleUnits
	}
	return s.frame
}

// buildFrame rebuilds the rows that the visible units show. Rows before the
// last visible unit show every fragment, its row shows the fragments before
// the unit plus the unit's prefix of its own fragment, and later rows stay
// empty. The cost is linear in fragments, not quadratic in text (UI-006).
func buildFrame(rows []render.Row, visible []revealUnit) []render.Row {
	frame := make([]render.Row, len(rows))
	if len(visible) == 0 {
		return frame
	}
	last := visible[len(visible)-1]
	for i := range last.row {
		frame[i] = revealedRow(rows[i].Fragments, render.Fragment{})
	}
	fragments := rows[last.row].Fragments
	partial := fragments[last.frag]
	partial.Text = partial.Text[:last.end]
	frame[last.row] = revealedRow(fragments[:last.frag], partial)
	return frame
}

// revealedRow appends whole fragments and then a partial one (empty text for
// none) the way their units would have been appended one at a time. The
// clusters of one fragment share its kind, style and asset, so Row.Append
// folds them back into one run: appending the fragment whole gives the same
// row.
func revealedRow(whole []render.Fragment, partial render.Fragment) render.Row {
	row := render.Row{Fragments: make([]render.Fragment, 0, len(whole)+1)}
	for _, fragment := range whole {
		row.Append(revealedFragment(fragment))
	}
	row.Append(revealedFragment(partial))
	if len(row.Fragments) == 0 {
		return render.Row{}
	}
	return row
}

// revealedFragment is fragment as its units show it. Splittable text drops
// its reserved width: the width belongs to the fragment as a whole, and a
// part of it must not keep reserving the full width.
func revealedFragment(fragment render.Fragment) render.Fragment {
	if !isAtomic(fragment) {
		fragment.WidthCells = 0
	}
	return fragment
}

// appendFragmentUnits appends the units of fragment, at fragIndex on row, to
// units. Splittable text is cut at termtext clusters, the segmentation the
// renderer measures and wraps by, so no frame ends inside a cluster that the
// finished row draws whole (an Indic conjunct, a ZWJ sequence, a flag).
func appendFragmentUnits(units []revealUnit, row, fragIndex int, fragment render.Fragment) []revealUnit {
	if fragment.Text == "" {
		return units
	}
	if isAtomic(fragment) {
		return append(units, revealUnit{row: row, frag: fragIndex, end: len(fragment.Text)})
	}
	end := 0
	for cluster := range termtext.Clusters(fragment.Text) {
		end += len(cluster)
		units = append(units, revealUnit{row: row, frag: fragIndex, end: end})
	}
	return units
}

// isAtomic reports whether a fragment is revealed as one unit rather than one
// grapheme cluster at a time.
//
// It is deliberately broader than render.Fragment.Atomic, which it builds on.
// The renderer only has to keep a fragment whole while wrapping a row, so its
// rule covers mentions, emotes, and emoji. A reveal has a second concern: chat
// chrome that reads as a single object -- the clock, a badge, an avatar chip,
// the author's name -- looks wrong typed out letter by letter, and so does any
// fragment carrying an asset reference or a style beyond a plain foreground
// color. Those all appear at once here.
func isAtomic(fragment render.Fragment) bool {
	if fragment.Atomic() {
		return true
	}
	switch fragment.Kind {
	case render.FragmentAvatar,
		render.FragmentTimestamp,
		render.FragmentBadge,
		render.FragmentUsername,
		render.FragmentReply,
		render.FragmentNotice,
		render.FragmentAction,
		render.FragmentDeleted:
		return true
	}
	return fragment.Ref != (render.Fragment{}.Ref) ||
		fragment.Style.Background != "" ||
		fragment.Style.Bold ||
		fragment.Style.Italic ||
		fragment.Style.Strikethrough
}

func cloneRows(rows []render.Row) []render.Row {
	if len(rows) == 0 {
		return nil
	}
	out := make([]render.Row, len(rows))
	for i, row := range rows {
		if len(row.Fragments) > 0 {
			out[i].Fragments = slices.Clone(row.Fragments)
		}
	}
	return out
}

func (c Config) withDefaults() Config {
	defaults := DefaultConfig()
	switch c.Mode {
	case display.MotionOff, display.MotionReduced, display.MotionFast:
	default:
		c.Mode = defaults.Mode
	}
	if c.MaxQueued <= 0 {
		c.MaxQueued = defaults.MaxQueued
	}
	if c.FastInterval <= 0 {
		c.FastInterval = defaults.FastInterval
	}
	if c.ReducedInterval <= 0 {
		c.ReducedInterval = defaults.ReducedInterval
	}
	if c.FastUnitsPerTick <= 0 {
		c.FastUnitsPerTick = defaults.FastUnitsPerTick
	}
	if c.ReducedUnitsPerTick <= 0 {
		c.ReducedUnitsPerTick = defaults.ReducedUnitsPerTick
	}
	return c
}

// resolvedConfig is a Config with every missing value filled in and the timing
// for the chosen mode already selected. It is produced once, when a Sequence or
// a Queue is built, so that reading the interval on every animation tick is a
// field access rather than a fresh round of normalization.
type resolvedConfig struct {
	mode      display.MotionMode
	maxQueued int
	// interval is how long one reveal step lasts, and unitsPerTick how many
	// units that step makes visible. Together they set the reveal speed.
	interval     time.Duration
	unitsPerTick int
}

// resolve normalizes a Config and picks the timings its mode calls for.
func (c Config) resolve() resolvedConfig {
	c = c.withDefaults()
	resolved := resolvedConfig{mode: c.Mode, maxQueued: c.MaxQueued}
	switch c.Mode {
	case display.MotionReduced:
		resolved.interval = c.ReducedInterval
		resolved.unitsPerTick = c.ReducedUnitsPerTick
	case display.MotionOff:
		// Off has no timing to speak of: a sequence built from it starts
		// fully revealed and never advances.
		resolved.interval = 0
		resolved.unitsPerTick = 1
	default:
		resolved.interval = c.FastInterval
		resolved.unitsPerTick = c.FastUnitsPerTick
	}
	return resolved
}
