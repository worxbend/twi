package app

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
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
	loading bool
	loaded  bool
	loadErr string
	markers []broadcast.StreamMarker

	selected int

	creating  bool
	createErr string
	createOK  bool
	editing   bool // typing a description for a new marker
	editor    lineEditor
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
		m.markers.loadErr = "Misc requires Twitch API credentials (client ID + OAuth token); run `twi login`."
		return nil
	}
	if m.markers.loading {
		return nil
	}
	m.markers.loading = true
	m.markers.loadErr = ""

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		markers, err := session.Markers(ctx, 0)
		return streamMarkersLoadedMsg{markers: markers, err: err}
	})
}

func onStreamMarkersLoaded(m *shellModel, msg streamMarkersLoadedMsg) {
	m.markers.loading = false
	if msg.err != nil {
		m.markers.loadErr = streamMarkersErrorMessage(msg.err)
		return
	}
	m.markers.loadErr = ""
	m.markers.loaded = true
	m.markers.markers = msg.markers
	if m.markers.selected >= len(m.markers.markers) {
		m.markers.selected = 0
	}
}

// scheduleCreateMarker marks the current moment in the broadcaster's active
// stream with an optional description. Twitch rejects this when the
// broadcaster isn't currently live; that error surfaces as-is in createErr.
func scheduleCreateMarker(m *shellModel, description string) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureMarkers) || m.markers.creating {
		return nil
	}

	m.markers.creating = true
	m.markers.createErr = ""
	m.markers.createOK = false

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		marker, err := session.CreateMarker(ctx, description)
		if err != nil {
			return streamMarkerCreatedMsg{err: err}
		}
		return streamMarkerCreatedMsg{marker: marker}
	})
}

func onStreamMarkerCreated(m *shellModel, msg streamMarkerCreatedMsg) {
	m.markers.creating = false
	if msg.err != nil {
		m.markers.createErr = streamMarkersErrorMessage(msg.err)
		m.markers.createOK = false
		return
	}
	m.markers.createErr = ""
	m.markers.createOK = true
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
	return helixUserMessage(err, "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+3).",
		helixErrorCase{Matches: broadcast.IsNoVideoFound, Message: "Stream markers are not available: you are not currently live. Start streaming, then reopen this tab (alt+3)."})
}

func handleStreamMarkersKey(m shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	if m.markers.editing {
		switch msg.String() {
		case "esc":
			m.markers.editing = false
			m.markers.editor = lineEditor{}
		case "enter":
			description := m.markers.editor.String()
			m.markers.editing = false
			m.markers.editor = lineEditor{}
			return m, scheduleCreateMarker(&m, description)
		default:
			m.markers.editor.HandleKey(msg)
		}
		return m, nil
	}

	switch msg.String() {
	case "up":
		moveMarkerSelection(&m, -1)
	case "down", "tab":
		moveMarkerSelection(&m, 1)
	case "enter":
		if !m.markers.loaded || m.markers.loading || m.markers.creating {
			return m, nil
		}
		m.markers.editing = true
		m.markers.editor = lineEditor{MaxRunes: markerDescriptionMaxRunes}
		m.markers.createErr = ""
		m.markers.createOK = false
	case "esc":
		m.markers.createErr = ""
		m.markers.createOK = false
	}
	return m, nil
}

func moveMarkerSelection(m *shellModel, delta int) {
	if len(m.markers.markers) == 0 {
		m.markers.selected = 0
		return
	}
	m.markers.selected += delta
	if m.markers.selected < 0 {
		m.markers.selected = len(m.markers.markers) - 1
	}
	if m.markers.selected >= len(m.markers.markers) {
		m.markers.selected = 0
	}
}

func streamMarkersView(m shellModel, layout shellLayout) string {
	contentWidth := layout.width
	if layout.body.framed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := streamMarkersLines(m, contentWidth, layout.body.contentHeight)
	content := strings.Join(styleFormLines(tokens(m), lines, contentWidth), "\n")
	if !layout.body.framed {
		return fitBlock(content, layout.width, layout.body.height)
	}
	return renderPane(m, paneSpec{
		icon:          m.paneIcon(paneMarkers),
		title:         "Stream Markers",
		content:       content,
		width:         layout.width,
		contentHeight: layout.body.contentHeight,
		padding:       1,
		accent:        m.frameAccent(),
		focused:       true,
	})
}

func streamMarkersLines(m shellModel, width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureMarkers):
		lines = []formLine{
			{Text: streamMarkersPaneHeader, Kind: formHeader},
			{Text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", Kind: formError},
			{Text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", Kind: formQuiet},
		}
	case m.markers.loading && !m.markers.loaded:
		lines = []formLine{{Text: streamMarkersPaneHeader, Kind: formHeader}, {Text: " Loading markers...", Kind: formQuiet}}
	case m.markers.loadErr != "":
		lines = append(formLines(formHeader, streamMarkersPaneHeader), formLines(formError, termtext.WrapIndented("Load failed: "+m.markers.loadErr, " ", width)...)...)
		lines = append(lines, formLine{Text: " Reopen the tab (alt+3) to retry.", Kind: formQuiet})
	default:
		lines = streamMarkerListLines(m, width, height)
	}

	out := padFormLines(lines, width, height)
	return out
}

func streamMarkerListLines(m shellModel, width, height int) []formLine {
	var header formLine
	switch {
	case m.markers.editing:
		header = formLine{Text: " New marker description (enter=save, esc=cancel): " + m.markers.editor.String() + "█", Kind: formHeader}
	case m.markers.creating:
		header = formLine{Text: streamMarkersPaneHeader + " (creating marker...)", Kind: formHeader}
	case m.markers.createErr != "":
		return append(formLines(formHeader, streamMarkersPaneHeader), formLines(formError, termtext.WrapIndented("Create failed: "+m.markers.createErr, " ", width)...)...)
	case m.markers.createOK:
		header = formLine{Text: streamMarkersPaneHeader + " (marker created!)", Kind: formSuccess}
	default:
		header = formLine{Text: streamMarkersPaneHeader + " (enter=add marker, up/down=select)", Kind: formHeader}
	}
	lines := []formLine{header}
	if len(m.markers.markers) == 0 {
		lines = append(lines, formLine{Text: "  no markers yet for the current stream/video", Kind: formQuiet})
		return lines
	}
	// The pane draws a window around the selection rather than truncating the
	// tail, so moving the selection past the visible rows scrolls the list.
	visible := height - len(lines)
	start := listWindowStart(m.markers.selected, len(m.markers.markers), visible)
	for i := start; i < len(m.markers.markers) && i < start+visible; i++ {
		marker := m.markers.markers[i]
		prefix, kind := "  ", formField
		if i == m.markers.selected {
			prefix, kind = pickerSelectedPrefix, formSelected
		}
		description := marker.Description
		if description == "" {
			description = "(no description)"
		}
		lines = append(lines, formLine{Text: fmt.Sprintf("%s%s  %s", prefix, formatMarkerPosition(marker.PositionSeconds), description), Kind: kind})
	}
	return lines
}

func formatMarkerPosition(totalSeconds int) string {
	if totalSeconds < 0 {
		totalSeconds = 0
	}
	hours := totalSeconds / 3600
	minutes := (totalSeconds % 3600) / 60
	seconds := totalSeconds % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}
