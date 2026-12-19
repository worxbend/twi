package app

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

const (
	streamMarkersPaneHeader = " Misc: Stream Markers"
	// markerDescriptionMaxRunes is Twitch's limit: Create Stream Marker
	// accepts a description of at most 140 characters.
	markerDescriptionMaxRunes = 140
)

// streamMarkersState drives the Misc tab: a list of the broadcaster's own stream
// markers (Twitch Helix "Get Stream Markers", most recent video first) plus
// the ability to create a new one (Twitch Helix "Create Stream Marker",
// which only succeeds while the broadcaster is live).
type streamMarkersState struct {
	load    asyncResult
	create  asyncResult
	loaded  bool
	markers []broadcast.StreamMarker

	selected int

	editing bool // typing a description for a new marker
	editor  widget.LineEditor
}

type streamMarkersLoadedMsg struct {
	markers []broadcast.StreamMarker
	err     error
}

type streamMarkerCreatedMsg struct {
	marker broadcast.StreamMarker
	err    error
}

// scheduleMarkersLoad fetches the logged-in broadcaster's stream markers the
// first time the Misc tab opens (or after a failed load). The broadcast
// session reuses the broadcaster ID when Stream Info already resolved it.
func scheduleMarkersLoad(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureMarkers) {
		m.markers.load = failedResult("Misc requires Twitch API credentials (client ID + OAuth token); run `twi login`.")
		return nil
	}
	if m.markers.load.status == asyncInFlight {
		return nil
	}
	m.markers.load = asyncResult{status: asyncInFlight}

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		markers, err := session.Markers(ctx, 0)
		return streamMarkersLoadedMsg{markers: markers, err: err}
	})
}

func onStreamMarkersLoaded(m *shellModel, msg streamMarkersLoadedMsg) {
	if msg.err != nil {
		m.markers.load = failedResult(streamMarkersErrorMessage(msg.err))
		return
	}
	m.markers.load = asyncResult{status: asyncSucceeded}
	m.markers.loaded = true
	m.markers.markers = msg.markers
	if m.markers.selected >= len(m.markers.markers) {
		m.markers.selected = 0
	}
}

// scheduleCreateMarker marks the current moment in the broadcaster's active
// stream with an optional description. Twitch rejects this when the
// broadcaster isn't currently live; that error surfaces as-is in create.err.
func scheduleCreateMarker(m *shellModel, description string) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureMarkers) || m.markers.create.status == asyncInFlight {
		return nil
	}

	m.markers.create = asyncResult{status: asyncInFlight}

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		marker, err := session.CreateMarker(ctx, description)
		return streamMarkerCreatedMsg{marker: marker, err: err}
	})
}

func onStreamMarkerCreated(m *shellModel, msg streamMarkerCreatedMsg) {
	if msg.err != nil {
		m.markers.create = failedResult(streamMarkersErrorMessage(msg.err))
		return
	}
	m.markers.create = asyncResult{status: asyncSucceeded}
	m.markers.markers = append([]broadcast.StreamMarker{msg.marker}, m.markers.markers...)
	m.markers.selected = 0
}

// streamMarkersErrorMessage mirrors streamInfoErrorMessage: a 401 from either stream
// marker endpoint means the current token predates (or otherwise lacks)
// channel:manage:broadcast. A 404 from Get/Create Stream Marker means
// Twitch has no video to attach markers to, which in practice always means
// the channel isn't currently live (Twitch only maintains a markers-eligible
// video while a broadcast is in progress).
func streamMarkersErrorMessage(err error) string {
	return widget.HelixUserMessage(err, "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+3).",
		widget.HelixErrorCase{Matches: broadcast.IsNoVideoFound, Message: "Stream markers are not available: you are not currently live. Start streaming, then reopen this tab (alt+3)."})
}

func handleStreamMarkersKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	if m.markers.editing {
		switch msg.String() {
		case "esc":
			m.markers.editing = false
			m.markers.editor = widget.LineEditor{}
		case "enter":
			description := m.markers.editor.String()
			m.markers.editing = false
			m.markers.editor = widget.LineEditor{}
			return scheduleCreateMarker(m, description)
		default:
			m.markers.editor.HandleKey(msg)
		}
		return nil
	}

	switch msg.String() {
	case "up":
		moveMarkerSelection(m, -1)
	case "down", "tab":
		moveMarkerSelection(m, 1)
	case "enter":
		if !m.markers.loaded || m.markers.load.status == asyncInFlight || m.markers.create.status == asyncInFlight {
			return nil
		}
		m.markers.editing = true
		m.markers.editor = widget.LineEditor{MaxRunes: markerDescriptionMaxRunes}
		m.markers.create = asyncResult{}
	case "esc":
		if m.markers.create.status != asyncInFlight {
			m.markers.create = asyncResult{}
		}
	}
	return nil
}

func moveMarkerSelection(m *shellModel, delta int) {
	n := len(m.markers.markers)
	if n == 0 {
		m.markers.selected = 0
		return
	}
	m.markers.selected = (m.markers.selected + delta + n) % n
}

func streamMarkersView(m shellModel, layout shellLayout) string {
	lines := streamMarkersLines(m, bodyFormContentWidth(layout), layout.body.contentHeight)
	return renderBodyFormPane(m, layout, chrome.PaneMarkers, "Stream Markers", lines)
}

func streamMarkersLines(m shellModel, width, height int) []widget.FormLine {
	if height <= 0 {
		return nil
	}

	var lines []widget.FormLine
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureMarkers):
		lines = append(widget.FormLines(widget.FormHeader, streamMarkersPaneHeader), broadcastUnavailableLines()...)
	case m.markers.load.status == asyncInFlight && !m.markers.loaded:
		lines = []widget.FormLine{{Text: streamMarkersPaneHeader, Kind: widget.FormHeader}, {Text: " Loading markers...", Kind: widget.FormQuiet}}
	case m.markers.load.status == asyncFailed:
		lines = append(widget.FormLines(widget.FormHeader, streamMarkersPaneHeader), broadcastLoadFailedLines(m.markers.load.err, "alt+3", width)...)
	default:
		lines = streamMarkerListLines(m, width, height)
	}
	return widget.PadFormLines(lines, width, height)
}

func streamMarkerListLines(m shellModel, width, height int) []widget.FormLine {
	var header widget.FormLine
	switch {
	case m.markers.editing:
		header = widget.FormLine{Text: " New marker description (enter=save, esc=cancel): " + m.markers.editor.BeforeCursor() + "█" + m.markers.editor.AfterCursor(), Kind: widget.FormHeader}
	case m.markers.create.status == asyncInFlight:
		header = widget.FormLine{Text: streamMarkersPaneHeader + " (creating marker...)", Kind: widget.FormHeader}
	case m.markers.create.status == asyncFailed:
		return append(widget.FormLines(widget.FormHeader, streamMarkersPaneHeader), widget.FormLines(widget.FormError, termtext.WrapIndented("Create failed: "+m.markers.create.err, " ", width)...)...)
	case m.markers.create.status == asyncSucceeded:
		header = widget.FormLine{Text: streamMarkersPaneHeader + " (marker created!)", Kind: widget.FormSuccess}
	default:
		header = widget.FormLine{Text: streamMarkersPaneHeader + " (enter=add marker, up/down=select)", Kind: widget.FormHeader}
	}
	lines := []widget.FormLine{header}
	if len(m.markers.markers) == 0 {
		lines = append(lines, widget.FormLine{Text: "  no markers yet for the current stream/video", Kind: widget.FormQuiet})
		return lines
	}
	// The pane draws a window around the selection rather than truncating the
	// tail, so moving the selection past the visible rows scrolls the list.
	visible := height - len(lines)
	start := widget.ListWindowStart(m.markers.selected, len(m.markers.markers), visible)
	for i := start; i < len(m.markers.markers) && i < start+visible; i++ {
		marker := m.markers.markers[i]
		prefix, kind := "  ", widget.FormField
		if i == m.markers.selected {
			prefix, kind = widget.PickerSelectedPrefix, widget.FormSelected
		}
		description := marker.Description
		if description == "" {
			description = "(no description)"
		}
		lines = append(lines, widget.FormLine{Text: fmt.Sprintf("%s%s  %s", prefix, formatMarkerPosition(marker.PositionSeconds), description), Kind: kind})
	}
	return lines
}

func formatMarkerPosition(totalSeconds int) string {
	totalSeconds = max(totalSeconds, 0)
	hours, minutes, seconds := totalSeconds/3600, (totalSeconds%3600)/60, totalSeconds%60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}
