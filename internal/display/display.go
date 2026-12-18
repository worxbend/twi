// Package display holds the display-preference vocabulary: the message
// layouts, badge modes and motion modes a config file may name.
//
// These are settings-language values, not rendering code. They live in a
// stdlib-only leaf so that whoever validates configuration -- config,
// `twi doctor`, `twi setup` -- asks this package rather than importing the
// terminal-rendering packages or repeating the strings. Those lists had
// drifted before: a mode added in one place and not another made doctor
// report a perfectly valid config as "unknown".
package display

import "strings"

// LayoutMode selects how a message's author and text are arranged.
type LayoutMode string

const (
	// LayoutInline puts the author and the message on one row:
	// "12:00 [AB] Name: message text". Densest layout; every row is
	// self-describing, which suits fast-moving chat.
	LayoutInline LayoutMode = "inline"
	// LayoutGrouped puts the author on their own header row with the
	// message text indented beneath it, and omits the header entirely for
	// consecutive messages from the same author (see render.Options.ContinuesGroup).
	// Trades vertical space for a much clearer read of who said what.
	LayoutGrouped LayoutMode = "grouped"
	// LayoutCompact drops avatars, timestamps, and badges, leaving
	// "Name: message". For narrow terminals and side-by-side panes.
	LayoutCompact LayoutMode = "compact"
)

// DefaultLayoutMode is used when a config value is missing or unrecognized.
const DefaultLayoutMode = LayoutInline

// LayoutModes lists every layout a config file may name.
func LayoutModes() []string {
	return []string{string(LayoutInline), string(LayoutGrouped), string(LayoutCompact)}
}

// NormalizeLayoutMode maps a config string onto a known layout, falling back
// to DefaultLayoutMode so an unrecognized value degrades instead of failing.
// A value that already names one is returned as it is: the renderer asks
// for every row it lays out.
func NormalizeLayoutMode(value string) LayoutMode {
	if mode := LayoutMode(value); mode == LayoutInline || mode == LayoutGrouped || mode == LayoutCompact {
		return mode
	}
	switch LayoutMode(strings.ToLower(strings.TrimSpace(value))) {
	case LayoutInline:
		return LayoutInline
	case LayoutGrouped:
		return LayoutGrouped
	case LayoutCompact:
		return LayoutCompact
	default:
		return DefaultLayoutMode
	}
}

// BadgeMode selects how Twitch badges are drawn beside a username.
type BadgeMode string

const (
	// BadgeModeText draws bracketed labels such as "[mod]". Widest, but
	// unambiguous on any terminal and any font.
	BadgeModeText BadgeMode = "text"
	// BadgeModeGlyph draws a single icon per badge. Compact enough to sit
	// inline with the username without pushing message text off the row.
	BadgeModeGlyph BadgeMode = "glyph"
	// BadgeModeOff hides badges entirely.
	BadgeModeOff BadgeMode = "off"
)

// DefaultBadgeMode is used when a config value is missing or unrecognized.
const DefaultBadgeMode = BadgeModeGlyph

// BadgeModes lists every badge mode a config file may name.
func BadgeModes() []string {
	return []string{string(BadgeModeGlyph), string(BadgeModeText), string(BadgeModeOff)}
}

// NormalizeBadgeMode maps a config string onto a known mode, falling back to
// DefaultBadgeMode so an unrecognized value degrades instead of failing. A
// value that already names one is returned as it is.
func NormalizeBadgeMode(value string) BadgeMode {
	if mode := BadgeMode(value); mode == BadgeModeText || mode == BadgeModeGlyph || mode == BadgeModeOff {
		return mode
	}
	switch BadgeMode(strings.ToLower(strings.TrimSpace(value))) {
	case BadgeModeText:
		return BadgeModeText
	case BadgeModeGlyph:
		return BadgeModeGlyph
	case BadgeModeOff:
		return BadgeModeOff
	default:
		return DefaultBadgeMode
	}
}

// MotionMode controls how much reveal and text-effect motion is applied.
type MotionMode string

const (
	// MotionOff renders rows fully without queuing or ticking.
	MotionOff MotionMode = "off"
	// MotionReduced reveals multiple units per slower tick for fewer frames.
	MotionReduced MotionMode = "reduced"
	// MotionFast reveals one unit per short tick.
	MotionFast MotionMode = "fast"
)

// DefaultMotionMode is the motion a fresh config starts with.
const DefaultMotionMode = MotionFast

// MotionModes lists every animation mode a config file may name.
func MotionModes() []string {
	return []string{string(MotionOff), string(MotionReduced), string(MotionFast)}
}
