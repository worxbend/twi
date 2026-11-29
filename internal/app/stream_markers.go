package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

const (
	streamMarkersRequestTimeout = 5 * time.Second
	streamMarkersPaneHeader     = " Misc: Stream Markers"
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
	broadcasterID string
	markers       []broadcast.StreamMarker
	err           error
}

type streamMarkerCreatedMsg struct {
	marker broadcast.StreamMarker
	err    error
}

// scheduleMarkersLoad fetches the logged-in broadcaster's stream markers the
// first time the Misc tab opens (or after a failed load), reusing the
// already-resolved broadcaster ID from shellModel.selfBroadcasterID
// when Stream Info already resolved it.
func (m *shellModel) scheduleMarkersLoad() tea.Cmd {
	if m.services.markerManager == nil {
		m.markers.loadErr = "Misc requires Twitch API credentials (client ID + OAuth token); run `twi login`."
		return nil
	}
	if m.markers.loading {
		return nil
	}
	m.markers.loading = true
	m.markers.loadErr = ""

	markerManager := m.services.markerManager
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, streamMarkersRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return streamMarkersLoadedMsg{err: err}
		}

		markers, err := markerManager.GetStreamMarkers(ctx, id, 0)
		if err != nil {
			return streamMarkersLoadedMsg{broadcasterID: id, err: err}
		}
		return streamMarkersLoadedMsg{broadcasterID: id, markers: markers}
	}
}

func (m shellModel) applyStreamMarkersLoaded(msg streamMarkersLoadedMsg) shellModel {
	m.markers.loading = false
	if msg.broadcasterID != "" {
		m.selfBroadcasterID = msg.broadcasterID
	}
	if msg.err != nil {
		m.markers.loadErr = streamMarkersErrorMessage(msg.err)
		return m
	}
	m.markers.loadErr = ""
	m.markers.loaded = true
	m.markers.markers = msg.markers
	if m.markers.selected >= len(m.markers.markers) {
		m.markers.selected = 0
	}
	return m
}

// scheduleCreateMarker marks the current moment in the broadcaster's active
// stream with an optional description. Twitch rejects this when the
// broadcaster isn't currently live; that error surfaces as-is in createErr.
func (m *shellModel) scheduleCreateMarker(description string) tea.Cmd {
	if m.services.markerManager == nil || m.markers.creating {
		return nil
	}
	markerManager := m.services.markerManager
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	m.markers.creating = true
	m.markers.createErr = ""
	m.markers.createOK = false

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, streamMarkersRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return streamMarkerCreatedMsg{err: err}
		}
		marker, err := markerManager.CreateStreamMarker(ctx, id, description)
		if err != nil {
			return streamMarkerCreatedMsg{err: err}
		}
		return streamMarkerCreatedMsg{marker: marker}
	}
}

func (m shellModel) applyStreamMarkerCreated(msg streamMarkerCreatedMsg) shellModel {
	m.markers.creating = false
	if msg.err != nil {
		m.markers.createErr = streamMarkersErrorMessage(msg.err)
		m.markers.createOK = false
		return m
	}
	m.markers.createErr = ""
	m.markers.createOK = true
	m.markers.markers = append([]broadcast.StreamMarker{msg.marker}, m.markers.markers...)
	m.markers.selected = 0
	return m
}

// streamMarkersErrorMessage mirrors streamInfoErrorMessage: a 401 from either stream
// marker endpoint means the current token predates (or otherwise lacks)
// channel:manage:broadcast. A 404 from Get/Create Stream Marker means
// Twitch has no video to attach markers to, which in practice always means
// the channel isn't currently live (Twitch only maintains a markers-eligible
// video while a broadcast is in progress).
func streamMarkersErrorMessage(err error) string {
	return helixUserMessage(err, "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+3).",
		helixErrorCase{matches: broadcast.IsNoVideoFound, message: "Stream markers are not available: you are not currently live. Start streaming, then reopen this tab (alt+3)."})
}

func (m shellModel) handleStreamMarkersKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	if m.markers.editing {
		switch msg.String() {
		case "esc":
			m.markers.editing = false
			m.markers.editor = lineEditor{}
		case "enter":
			description := m.markers.editor.String()
			m.markers.editing = false
			m.markers.editor = lineEditor{}
			return m, m.scheduleCreateMarker(description)
		default:
			m.markers.editor.handleKey(msg)
		}
		return m, nil
	}

	switch msg.String() {
	case "up":
		m.moveMarkerSelection(-1)
	case "down", "tab":
		m.moveMarkerSelection(1)
	case "enter":
		if !m.markers.loaded || m.markers.loading || m.markers.creating {
			return m, nil
		}
		m.markers.editing = true
		m.markers.editor = lineEditor{maxRunes: markerDescriptionMaxRunes}
		m.markers.createErr = ""
		m.markers.createOK = false
	case "esc":
		m.markers.createErr = ""
		m.markers.createOK = false
	}
	return m, nil
}

func (m *shellModel) moveMarkerSelection(delta int) {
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

func (m shellModel) streamMarkersView(layout shellLayout) string {
	contentWidth := layout.width
	if layout.miscFramed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := m.streamMarkersLines(contentWidth, layout.miscContentHeight)
	content := strings.Join(m.styleFormLines(lines, contentWidth), "\n")
	if !layout.miscFramed {
		return fitBlock(content, layout.width, layout.miscHeight)
	}
	return m.renderPane(paneSpec{
		icon:          "⏺",
		title:         "Stream Markers",
		content:       content,
		width:         layout.width,
		contentHeight: layout.miscContentHeight,
		padding:       1,
		accent:        m.theme.Warning,
		focused:       true,
	})
}

func (m shellModel) streamMarkersLines(width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case m.services.markerManager == nil:
		lines = []formLine{
			{text: streamMarkersPaneHeader, kind: formHeader},
			{text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", kind: formError},
			{text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", kind: formQuiet},
		}
	case m.markers.loading && !m.markers.loaded:
		lines = []formLine{{text: streamMarkersPaneHeader, kind: formHeader}, {text: " Loading markers...", kind: formQuiet}}
	case m.markers.loadErr != "":
		lines = append(formLines(formHeader, streamMarkersPaneHeader), formLines(formError, termtext.WrapIndented("Load failed: "+m.markers.loadErr, " ", width)...)...)
		lines = append(lines, formLine{text: " Reopen the tab (alt+3) to retry.", kind: formQuiet})
	default:
		lines = m.streamMarkerListLines(width, height)
	}

	out := padFormLines(lines, width, height)
	return out
}

func (m shellModel) streamMarkerListLines(width, height int) []formLine {
	var header formLine
	switch {
	case m.markers.editing:
		header = formLine{text: " New marker description (enter=save, esc=cancel): " + m.markers.editor.String() + "█", kind: formHeader}
	case m.markers.creating:
		header = formLine{text: streamMarkersPaneHeader + " (creating marker...)", kind: formHeader}
	case m.markers.createErr != "":
		return append(formLines(formHeader, streamMarkersPaneHeader), formLines(formError, termtext.WrapIndented("Create failed: "+m.markers.createErr, " ", width)...)...)
	case m.markers.createOK:
		header = formLine{text: streamMarkersPaneHeader + " (marker created!)", kind: formSuccess}
	default:
		header = formLine{text: streamMarkersPaneHeader + " (enter=add marker, up/down=select)", kind: formHeader}
	}
	lines := []formLine{header}
	if len(m.markers.markers) == 0 {
		lines = append(lines, formLine{text: "  no markers yet for the current stream/video", kind: formQuiet})
		return lines
	}
	// The pane draws a window around the selection rather than truncating the
	// tail, so moving the selection past the visible rows scrolls the list.
	visible := height - len(lines)
	start := paletteWindowStart(m.markers.selected, len(m.markers.markers), visible)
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
		lines = append(lines, formLine{text: fmt.Sprintf("%s%s  %s", prefix, formatMarkerPosition(marker.PositionSeconds), description), kind: kind})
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
