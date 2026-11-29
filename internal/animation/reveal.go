// Package animation provides deterministic, grapheme-safe reveal state for
// rendered chat rows.
//
// Reveal operates on internal/render fragments instead of raw strings. Normal
// text, including foreground-colored text, is split by Unicode grapheme
// clusters while preserving style metadata on each unit. Semantic tokens such
// as mentions, emoji fallbacks, emote fallbacks, metadata, and fragments with
// style modifiers or asset references reveal as complete units. The queue is
// bounded; when it overflows, the oldest queued reveal is completed immediately
// and returned to the caller so it can be rendered statically instead of being
// dropped.
package animation

import (
	"time"

	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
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

// RevealUnit is the smallest visible step of a reveal animation.
type RevealUnit struct {
	Row      int
	Fragment render.Fragment
}

// Units converts rendered rows into reveal units.
func Units(rows []render.Row) []RevealUnit {
	units := make([]RevealUnit, 0)
	for rowIndex, row := range rows {
		for _, fragment := range row.Fragments {
			units = append(units, fragmentUnits(rowIndex, fragment)...)
		}
	}
	return units
}

// Sequence tracks deterministic reveal progress for a set of rendered rows.
type Sequence struct {
	rows         []render.Row
	units        []RevealUnit
	visibleUnits int
	lastAdvance  time.Time
	interval     time.Duration
	unitsPerTick int
}

// NewSequence creates reveal state for rows at now.
func NewSequence(rows []render.Row, cfg Config, now time.Time) Sequence {
	return newSequence(rows, cfg.resolve(), now)
}

// newSequence builds reveal state from an already-resolved config. Queue holds
// its config in that form, so enqueuing a message does not re-derive the same
// timings for every message that arrives.
func newSequence(rows []render.Row, cfg resolvedConfig, now time.Time) Sequence {
	sequence := Sequence{
		rows:         cloneRows(rows),
		units:        Units(rows),
		lastAdvance:  now,
		interval:     cfg.interval,
		unitsPerTick: cfg.unitsPerTick,
	}
	if cfg.mode == display.MotionOff || len(sequence.units) == 0 {
		sequence.visibleUnits = len(sequence.units)
	}
	return sequence
}

// Done reports whether every reveal unit is visible.
func (s Sequence) Done() bool {
	return s.visibleUnits >= len(s.units)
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
	if now.Before(s.lastAdvance.Add(s.interval)) {
		return false
	}

	ticks := int(now.Sub(s.lastAdvance) / s.interval)
	s.lastAdvance = s.lastAdvance.Add(time.Duration(ticks) * s.interval)
	s.visibleUnits += ticks * s.unitsPerTick
	if s.visibleUnits > len(s.units) {
		s.visibleUnits = len(s.units)
	}
	return true
}

// Complete makes every reveal unit visible immediately.
func (s *Sequence) Complete() {
	s.visibleUnits = len(s.units)
}

// Frame returns rows with only the currently visible reveal units populated.
func (s Sequence) Frame() []render.Row {
	if len(s.rows) == 0 {
		return nil
	}
	if s.Done() {
		return cloneRows(s.rows)
	}

	rows := make([]render.Row, len(s.rows))
	for i := 0; i < s.visibleUnits; i++ {
		unit := s.units[i]
		if unit.Row < 0 || unit.Row >= len(rows) {
			continue
		}
		rows[unit.Row].Append(unit.Fragment)
	}
	return rows
}

func fragmentUnits(row int, fragment render.Fragment) []RevealUnit {
	if fragment.Text == "" {
		return nil
	}
	if isAtomic(fragment) {
		return []RevealUnit{{Row: row, Fragment: fragment}}
	}

	graphemes := uniseg.NewGraphemes(fragment.Text)
	units := make([]RevealUnit, 0)
	for graphemes.Next() {
		next := fragment
		next.Text = graphemes.Str()
		// The reserved width belongs to the fragment as a whole; a single
		// cluster of it must not keep reserving the full width.
		next.WidthCells = 0
		units = append(units, RevealUnit{Row: row, Fragment: next})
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
		out[i].Fragments = cloneFragments(row.Fragments)
	}
	return out
}

func cloneFragments(fragments []render.Fragment) []render.Fragment {
	if len(fragments) == 0 {
		return nil
	}
	out := make([]render.Fragment, len(fragments))
	copy(out, fragments)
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
