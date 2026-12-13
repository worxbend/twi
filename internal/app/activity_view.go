package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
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
	contentWidth := max(layout.activityWidth-2, 1)
	rows := layout.columnContentHeight()
	lines := make([]string, 0, rows)

	maxRows := max(rows, 0)
	entries := m.activity.Entries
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
		title:         fmt.Sprintf("Activity · %02d", len(m.activity.Entries)),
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
func activityLogLine(m shellModel, entry widget.ActivityEntry, width int) string {
	if width <= 0 {
		return ""
	}
	glyph, color := widget.ActivityKindGlyph(entry.Kind, m.theme.Palette)
	text := entry.Text
	// The channel prefix only disambiguates when more than one channel is
	// joined; with a single channel it just eats width in a narrow pane.
	if entry.Channel != "" && m.channels.channelCount() > 1 {
		text = "#" + entry.Channel + " " + text
	}

	var builder strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = termtext.Fit(value, min(termtext.Width(value), max(width-used, 0)))
		if value == "" {
			return
		}
		builder.WriteString(widget.StyledText(value, foreground, m.theme.Surface, bold))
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
		builder.WriteString(widget.StyledText(strings.Repeat(" ", width-used), m.theme.Muted, m.theme.Surface, false))
	}
	return builder.String()
}
