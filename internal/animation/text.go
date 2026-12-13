package animation

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// TextEffect names an animated treatment for a short chrome label such as the
// splash tagline or an empty-state headline. Effects are deliberately not
// available for chat content: chat rows animate through reveal.Sequence,
// which keeps message text readable and scroll-stable.
type TextEffect string

const (
	// EffectNone renders the label statically in its base color.
	EffectNone TextEffect = "none"
	// EffectTypewriter reveals one grapheme cluster per step behind a caret.
	EffectTypewriter TextEffect = "typewriter"
	// EffectGradientWave rotates a seamless base-to-accent gradient through
	// the label.
	EffectGradientWave TextEffect = "gradient-wave"
	// EffectShimmer sweeps a narrow accent highlight across the label and
	// then rests before repeating.
	EffectShimmer TextEffect = "shimmer"
	// EffectBounce moves the label back and forth across a fixed track,
	// leaving a fading trail behind it.
	EffectBounce TextEffect = "bounce"
)

// DefaultCursor is the typewriter caret. It must be a single-cell glyph so
// the caret can stand in for an unrevealed cluster without changing width.
const DefaultCursor = "▌"

const (
	shimmerBand = 3
	shimmerRest = 6
)

// TextCell is one styled run of an animated label. Cells carry resolved
// colors rather than terminal escapes so this package stays free of terminal
// I/O; internal/app owns lipgloss styling and background composition.
type TextCell struct {
	Text       string
	Foreground string
	Bold       bool
}

// TextConfig controls one animated label.
//
// Every effect preserves the source label's display width on every frame,
// including before a typewriter has revealed anything, so an animated label
// never reflows the surface around it.
type TextConfig struct {
	Effect TextEffect
	// Mode follows the app-wide animation setting. display.MotionOff renders
	// the static frame, display.MotionReduced slows the default step down.
	Mode display.MotionMode
	// Base is the resting foreground and the near end of gradients.
	Base string
	// Accent is the far gradient end, the shimmer highlight, and the caret
	// color.
	Accent string
	// Trail is the faded color bounce ghosts blend toward. It defaults to
	// Base, which renders the trail as a plain motion blur.
	Trail string
	// Cursor overrides DefaultCursor. It should be one cell wide.
	Cursor string
	// Step is the per-frame advance: one revealed cluster, one gradient
	// column, or one bounce column. Zero picks the effect and mode default.
	Step time.Duration
	// Width is the bounce track. Widths at or below the label's own width
	// leave the label stationary.
	Width int
	// Offset shifts the starting phase of the continuous effects by whole
	// columns, so callers can stagger several labels or art rows without
	// giving each one its own clock.
	Offset int
	Bold   bool
}

// FrameElapsed converts a shared frame-clock timestamp into the elapsed value
// the continuous effects expect. Wave, shimmer, and bounce are periodic, so
// any fixed epoch yields a stable phase; deriving it from the tick keeps View
// a pure function of already-ticked model state instead of the wall clock.
// The zero time (animation off, or before the first tick) yields the static
// first frame.
func FrameElapsed(now time.Time) time.Duration {
	if now.IsZero() {
		return 0
	}
	return time.Duration(now.UnixNano())
}

// TextFrame renders text under cfg at elapsed since the effect started.
// Negative elapsed is a not-yet-started typewriter, which renders as blank
// cells of the right width; the continuous effects treat it as zero.
func TextFrame(text string, cfg TextConfig, elapsed time.Duration) []TextCell {
	cfg = cfg.withTextDefaults()
	units := textClusters(text)
	if len(units) == 0 {
		return nil
	}
	return mergeTextCells(effectCells(units, cfg, elapsed))
}

// effectCells draws one frame of the configured effect as one cell per
// grapheme cluster, before neighboring cells of the same style are merged.
//
// Every path returns the resting frame unless the effect is both known and
// actually moving: animation turned off, or a step of zero (no advance per
// frame), leaves the label static.
func effectCells(units []textCluster, cfg TextConfig, elapsed time.Duration) []TextCell {
	if cfg.Mode == display.MotionOff || cfg.Step <= 0 {
		return staticTextCells(units, cfg)
	}
	switch cfg.Effect {
	case EffectTypewriter:
		return typewriterCells(units, cfg, elapsed)
	case EffectGradientWave:
		return gradientWaveCells(units, cfg, elapsed)
	case EffectShimmer:
		return shimmerCells(units, cfg, elapsed)
	case EffectBounce:
		return bounceCells(units, cfg, elapsed)
	default:
		return staticTextCells(units, cfg)
	}
}

// TextDone reports whether the effect has settled into its final frame. Only
// the typewriter settles; the continuous effects run for as long as animation
// is enabled, so callers that stop work when an effect finishes should only
// do so for one-shot effects.
func TextDone(text string, cfg TextConfig, elapsed time.Duration) bool {
	cfg = cfg.withTextDefaults()
	if cfg.Mode == display.MotionOff || cfg.Step <= 0 || cfg.Effect == EffectNone {
		return true
	}
	if cfg.Effect != EffectTypewriter {
		return false
	}
	total := len(textClusters(text))
	return revealedClusters(total, cfg, elapsed) >= total
}

type textCluster struct {
	text  string
	width int
}

func textClusters(text string) []textCluster {
	if text == "" {
		return nil
	}
	units := make([]textCluster, 0, len(text))
	for cluster, width := range termtext.Clusters(text) {
		units = append(units, textCluster{text: cluster, width: width})
	}
	return units
}

func clustersWidth(units []textCluster) int {
	width := 0
	for _, unit := range units {
		width += unit.width
	}
	return width
}

func staticTextCells(units []textCluster, cfg TextConfig) []TextCell {
	cells := make([]TextCell, 0, len(units))
	for _, unit := range units {
		cells = append(cells, TextCell{Text: unit.text, Foreground: cfg.Base, Bold: cfg.Bold})
	}
	return cells
}

func revealedClusters(total int, cfg TextConfig, elapsed time.Duration) int {
	if elapsed <= 0 || cfg.Step <= 0 {
		return 0
	}
	return min(int(elapsed/cfg.Step), total)
}

// typewriterCells reveals the label from the left and pads the rest with
// blanks. Padding rather than truncating is what keeps a centered tagline
// from sliding sideways as it types.
func typewriterCells(units []textCluster, cfg TextConfig, elapsed time.Duration) []TextCell {
	revealed := revealedClusters(len(units), cfg, elapsed)
	caret := elapsed >= 0 && revealed < len(units) && cursorVisible(cfg, elapsed)
	cells := make([]TextCell, 0, len(units))
	for index, unit := range units {
		switch {
		case index < revealed:
			cells = append(cells, TextCell{Text: unit.text, Foreground: cfg.Base, Bold: cfg.Bold})
		case index == revealed && caret:
			cells = append(cells, cursorCell(unit.width, cfg))
		default:
			cells = append(cells, TextCell{Text: strings.Repeat(" ", unit.width), Foreground: cfg.Base})
		}
	}
	return cells
}

// cursorVisible blinks the caret on a multiple of the reveal step so the
// blink rate scales with typing speed instead of needing its own timer.
func cursorVisible(cfg TextConfig, elapsed time.Duration) bool {
	return (elapsed/(cfg.Step*4))%2 == 0
}

func cursorCell(width int, cfg TextConfig) TextCell {
	text := cfg.Cursor
	if pad := width - termtext.Width(cfg.Cursor); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	return TextCell{Text: text, Foreground: cfg.Accent, Bold: true}
}

func gradientWaveCells(units []textCluster, cfg TextConfig, elapsed time.Duration) []TextCell {
	colors := theme.SeamlessGradient(cfg.Base, cfg.Accent, clustersWidth(units))
	if len(colors) == 0 {
		return staticTextCells(units, cfg)
	}
	phase := phaseColumns(elapsed, cfg)
	cells := make([]TextCell, 0, len(units))
	column := 0
	for _, unit := range units {
		cells = append(cells, TextCell{
			Text:       unit.text,
			Foreground: colors[wrapIndex(column+phase, len(colors))],
			Bold:       cfg.Bold,
		})
		column += unit.width
	}
	return cells
}

// shimmerCells sweeps a highlight head across the label and keeps travelling
// past the end for shimmerRest columns, which reads as a pause between passes
// rather than a strobe.
func shimmerCells(units []textCluster, cfg TextConfig, elapsed time.Duration) []TextCell {
	width := clustersWidth(units)
	head := wrapIndex(phaseColumns(elapsed, cfg), width+shimmerRest)
	cells := make([]TextCell, 0, len(units))
	column := 0
	for _, unit := range units {
		distance := column - head
		if distance < 0 {
			distance = -distance
		}
		cell := TextCell{Text: unit.text, Foreground: cfg.Base, Bold: cfg.Bold}
		if distance <= shimmerBand {
			intensity := 1 - float64(distance)/float64(shimmerBand+1)
			cell.Foreground = theme.Mix(cfg.Base, cfg.Accent, intensity)
			cell.Bold = cfg.Bold || distance == 0
		}
		cells = append(cells, cell)
		column += unit.width
	}
	return cells
}

func phaseColumns(elapsed time.Duration, cfg TextConfig) int {
	if cfg.Step <= 0 {
		return cfg.Offset
	}
	if elapsed < 0 {
		elapsed = 0
	}
	return int(elapsed/cfg.Step) + cfg.Offset
}

func wrapIndex(value, length int) int {
	if length <= 0 {
		return 0
	}
	value %= length
	if value < 0 {
		value += length
	}
	return value
}

// mergeTextCells joins neighboring cells that share styling so a frame emits
// one escape sequence per visual run instead of one per grapheme cluster.
func mergeTextCells(cells []TextCell) []TextCell {
	merged := make([]TextCell, 0, len(cells))
	for _, cell := range cells {
		if cell.Text == "" {
			continue
		}
		last := len(merged) - 1
		if last >= 0 && merged[last].Foreground == cell.Foreground && merged[last].Bold == cell.Bold {
			merged[last].Text += cell.Text
			continue
		}
		merged = append(merged, cell)
	}
	return merged
}

func (c TextConfig) withTextDefaults() TextConfig {
	if c.Effect == "" {
		c.Effect = EffectNone
	}
	switch c.Mode {
	case display.MotionOff, display.MotionReduced, display.MotionFast:
	default:
		c.Mode = display.MotionFast
	}
	if c.Cursor == "" {
		c.Cursor = DefaultCursor
	}
	if c.Trail == "" {
		c.Trail = c.Base
	}
	if c.Step <= 0 {
		c.Step = Step(c.Effect, c.Mode)
	}
	return c
}
