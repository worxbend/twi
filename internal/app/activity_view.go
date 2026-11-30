package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// activityLogView renders the right-hand activity log column: raids,
// subs/resubs/gift subs (from IRC, via activityLog.recordMessage), and new
// followers (from polling and diffing Get Channel Followers, via
// activityLog.recordNewFollowers) - most recent entries at the bottom, matching
// chat's own bottom-anchored scroll convention.
func activityLogView(m shellModel, layout shellLayout) string {
	if layout.activityWidth <= 0 {
		return ""
	}
	contentWidth := clampMin(layout.activityWidth-2, 1)
	rows := layout.columnContentHeight()
	lines := make([]string, 0, rows)

	maxRows := clampMin(rows, 0)
	entries := m.activity.entries
	if len(entries) > maxRows {
		entries = entries[len(entries)-maxRows:]
	}
	for _, entry := range entries {
		lines = append(lines, activityLogLine(m, entry, contentWidth))
	}
	for len(lines) < rows {
		lines = append(lines, termtext.Fit("", contentWidth))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}

	return renderPane(m, paneSpec{
		icon:          m.paneIcon(paneActivity),
		title:         fmt.Sprintf("Activity · %02d", len(m.activity.entries)),
		content:       strings.Join(lines, "\n"),
		width:         layout.activityWidth,
		contentHeight: rows,
		accent:        m.frameAccent(),
	})
}

// activityLogLine renders one activity row as "HH:MM ◆ text", where the
// glyph and its color identify the event kind. The pane is narrow, so the
// timestamp is dropped before the glyph and the glyph before the text as
// width shrinks - the text is the part that always survives.
func activityLogLine(m shellModel, entry activityEntry, width int) string {
	if width <= 0 {
		return ""
	}
	glyph, color := activityKindGlyph(entry.Kind, m.theme.Palette)
	text := entry.Text
	// The channel prefix only disambiguates when more than one channel is
	// joined; with a single channel it just eats width in a narrow pane.
	if entry.Channel != "" && len(m.channels.channelNames()) > 1 {
		text = "#" + entry.Channel + " " + text
	}

	var builder strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = termtext.Fit(value, min(termtext.Width(value), clampMin(width-used, 0)))
		if value == "" {
			return
		}
		builder.WriteString(styledText(value, foreground, m.theme.Surface, bold))
		used += termtext.Width(value)
	}

	if width >= 18 && !entry.At.IsZero() {
		write(" "+entry.At.Local().Format("15:04"), m.theme.Muted, false)
	}
	if width >= 12 {
		write(" "+glyph, color, true)
	}
	write(" "+text, m.theme.Foreground, false)
	if used < width {
		builder.WriteString(styledText(strings.Repeat(" ", width-used), m.theme.Muted, m.theme.Surface, false))
	}
	return builder.String()
}

func activityKindGlyph(kind activityKind, palette theme.Palette) (string, string) {
	switch kind {
	case activityFollow:
		return "♥", palette.Success
	case activityIRCEvent:
		return "★", palette.Accent
	case activityClip:
		return "✂", palette.Warning
	case activityCheer:
		return "◈", palette.Warning
	case activityStreamStatus:
		return "●", palette.Success
	case activityMembership:
		return "⇄", palette.Muted
	default:
		return "·", palette.Muted
	}
}
