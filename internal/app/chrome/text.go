package chrome

import (
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// Thousands formats n with comma separators: 1284 is "1,284".
func Thousands(n int) string {
	digits := strconv.Itoa(n)
	sign := ""
	if n < 0 {
		sign, digits = "-", digits[1:]
	}
	if len(digits) <= 3 {
		return sign + digits
	}
	var b strings.Builder
	b.Grow(len(sign) + len(digits) + len(digits)/3)
	b.WriteString(sign)
	head := len(digits) % 3
	if head == 0 {
		head = 3
	}
	b.WriteString(digits[:head])
	for i := head; i < len(digits); i += 3 {
		b.WriteByte(',')
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

// Elapsed formats d as h:mm:ss, or m:ss under an hour. A negative d is 0:00.
func Elapsed(d time.Duration) string {
	total := int(max(d, 0).Seconds())
	hours, minutes, seconds := total/3600, (total%3600)/60, total%60
	pad := func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	if hours > 0 {
		return strconv.Itoa(hours) + ":" + pad(minutes) + ":" + pad(seconds)
	}
	return strconv.Itoa(minutes) + ":" + pad(seconds)
}

// Pulse reports whether a pulsing badge (LIVE, REC) is on its bright beat at
// now, a frame clock time. The zero time, before the clock's first tick or
// with motion off, is bright, so the badge renders solid instead of dimmed.
func Pulse(now time.Time) bool {
	return now.IsZero() || (now.UnixMilli()/500)%2 == 0
}

// LiveElapsed is the on-air time at now, or zero while either time is unset.
func LiveElapsed(now, since time.Time) time.Duration {
	if now.IsZero() || since.IsZero() {
		return 0
	}
	return now.Sub(since)
}

// Gradient is a moving foreground gradient from Start to End and back,
// offset by Phase cells, drawn on Background.
type Gradient struct {
	Start, End, Background string
	Phase                  int
	Bold                   bool
}

// GradientText colors each grapheme cluster of value along g. The text and
// its width never change, only the color of each cell.
func GradientText(value string, g Gradient) string {
	width := termtext.Width(value)
	if width <= 0 {
		return ""
	}
	colors := theme.SeamlessGradient(g.Start, g.End, width)
	if len(colors) == 0 {
		return value
	}
	// Every cell shares the background, so its SGR attribute is formatted
	// once; a cell formats only its own foreground. The attributes go in
	// widget.StyledText's order, so a cell draws the same bytes it would.
	var shared [1]string
	background := ansi.Style(shared[:0])
	if color := lipgloss.Color(g.Background); color != (lipgloss.NoColor{}) {
		background = background.BackgroundColor(color)
	}
	var attrs [3]string
	var builder strings.Builder
	builder.Grow(len(value) + width*gradientCellBytes)
	cell, n := 0, len(colors)
	for cluster, clusterWidth := range termtext.Clusters(value) {
		foreground := colors[((cell+g.Phase)%n+n)%n]
		cell += clusterWidth
		if strings.ContainsAny(cluster, "\n\r\t") {
			builder.WriteString(widget.StyledText(cluster, foreground, g.Background, g.Bold))
			continue
		}
		style := ansi.Style(attrs[:0])
		if g.Bold {
			style = style.Bold()
		}
		if color := lipgloss.Color(foreground); color != (lipgloss.NoColor{}) {
			style = style.ForegroundColor(color)
		}
		style = append(style, background...)
		if len(style) == 0 {
			builder.WriteString(cluster)
			continue
		}
		builder.WriteString(style.String())
		builder.WriteString(cluster)
		builder.WriteString(ansi.ResetStyle)
	}
	return builder.String()
}

// gradientCellBytes is about what one cell of GradientText costs: a bold
// truecolor foreground and background, and the reset after the cell.
const gradientCellBytes = 48
