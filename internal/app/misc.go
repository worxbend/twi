package app

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	miscRequestTimeout = 5 * time.Second
	miscPaneHeader     = " Misc: Stream Markers"
)

// miscState drives the Misc tab: a list of the broadcaster's own stream
// markers (Twitch Helix "Get Stream Markers", most recent video first) plus
// the ability to create a new one (Twitch Helix "Create Stream Marker",
// which only succeeds while the broadcaster is live).
type miscState struct {
	loading bool
	loaded  bool
	loadErr string
	markers []twitch.StreamMarker

	selected int

	creating   bool
	createErr  string
	createOK   bool
	editing    bool // typing a description for a new marker
	editBuffer string
}

type miscMarkersLoadedMsg struct {
	broadcasterID string
	markers       []twitch.StreamMarker
	err           error
}

type miscMarkerCreatedMsg struct {
	marker twitch.StreamMarker
	err    error
}

// scheduleMiscLoad fetches the logged-in broadcaster's stream markers the
// first time the Misc tab opens (or after a failed load), reusing the
// already-resolved broadcaster ID from shellModel.selfBroadcasterID
// when Stream Info already resolved it.
func (m *shellModel) scheduleMiscLoad() tea.Cmd {
	if m.services.markerManager == nil {
		m.misc.loadErr = "Misc requires Twitch API credentials (client ID + OAuth token); run `twi login`."
		return nil
	}
	if m.misc.loading {
		return nil
	}
	m.misc.loading = true
	m.misc.loadErr = ""

	markerManager := m.services.markerManager
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, miscRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return miscMarkersLoadedMsg{err: err}
		}

		markers, err := markerManager.GetStreamMarkers(ctx, id, 0)
		if err != nil {
			return miscMarkersLoadedMsg{broadcasterID: id, err: err}
		}
		return miscMarkersLoadedMsg{broadcasterID: id, markers: markers}
	}
}

func (m shellModel) applyMiscLoaded(msg miscMarkersLoadedMsg) shellModel {
	m.misc.loading = false
	if msg.broadcasterID != "" {
		m.selfBroadcasterID = msg.broadcasterID
	}
	if msg.err != nil {
		m.misc.loadErr = miscErrorMessage(msg.err)
		return m
	}
	m.misc.loadErr = ""
	m.misc.loaded = true
	m.misc.markers = msg.markers
	if m.misc.selected >= len(m.misc.markers) {
		m.misc.selected = 0
	}
	return m
}

// scheduleCreateMarker marks the current moment in the broadcaster's active
// stream with an optional description. Twitch rejects this when the
// broadcaster isn't currently live; that error surfaces as-is in createErr.
func (m *shellModel) scheduleCreateMarker(description string) tea.Cmd {
	if m.services.markerManager == nil || m.misc.creating {
		return nil
	}
	markerManager := m.services.markerManager
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	m.misc.creating = true
	m.misc.createErr = ""
	m.misc.createOK = false

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, miscRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return miscMarkerCreatedMsg{err: err}
		}
		marker, err := markerManager.CreateStreamMarker(ctx, id, description)
		if err != nil {
			return miscMarkerCreatedMsg{err: err}
		}
		return miscMarkerCreatedMsg{marker: marker}
	}
}

func (m shellModel) applyMiscMarkerCreated(msg miscMarkerCreatedMsg) shellModel {
	m.misc.creating = false
	if msg.err != nil {
		m.misc.createErr = miscErrorMessage(msg.err)
		m.misc.createOK = false
		return m
	}
	m.misc.createErr = ""
	m.misc.createOK = true
	m.misc.markers = append([]twitch.StreamMarker{msg.marker}, m.misc.markers...)
	m.misc.selected = 0
	return m
}

// miscErrorMessage mirrors streamInfoErrorMessage: a 401 from either stream
// marker endpoint means the current token predates (or otherwise lacks)
// channel:manage:broadcast. A 404 from Get/Create Stream Marker means
// Twitch has no video to attach markers to, which in practice always means
// the channel isn't currently live (Twitch only maintains a markers-eligible
// video while a broadcast is in progress).
func miscErrorMessage(err error) string {
	switch {
	case twitch.IsMissingScope(err):
		return "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+3)."
	case twitch.IsNoVideoFound(err):
		return "Stream markers are not available: you are not currently live. Start streaming, then reopen this tab (alt+3)."
	default:
		return err.Error()
	}
}

func (m shellModel) handleMiscKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	if m.misc.editing {
		switch msg.String() {
		case "esc":
			m.misc.editing = false
			m.misc.editBuffer = ""
		case "enter":
			description := m.misc.editBuffer
			m.misc.editing = false
			m.misc.editBuffer = ""
			return m, m.scheduleCreateMarker(description)
		case "backspace":
			if n := len(m.misc.editBuffer); n > 0 {
				_, size := utf8.DecodeLastRuneInString(m.misc.editBuffer)
				m.misc.editBuffer = m.misc.editBuffer[:n-size]
			}
		case "space":
			m.misc.editBuffer += " "
		default:
			if msg.Text == "" {
				break
			}
			m.misc.editBuffer += msg.Text
		}
		return m, nil
	}

	switch msg.String() {
	case "up":
		m.moveMiscSelection(-1)
	case "down", "tab":
		m.moveMiscSelection(1)
	case "enter":
		if !m.misc.loaded || m.misc.loading || m.misc.creating {
			return m, nil
		}
		m.misc.editing = true
		m.misc.editBuffer = ""
		m.misc.createErr = ""
		m.misc.createOK = false
	case "esc":
		m.misc.createErr = ""
		m.misc.createOK = false
	}
	return m, nil
}

func (m *shellModel) moveMiscSelection(delta int) {
	if len(m.misc.markers) == 0 {
		m.misc.selected = 0
		return
	}
	m.misc.selected += delta
	if m.misc.selected < 0 {
		m.misc.selected = len(m.misc.markers) - 1
	}
	if m.misc.selected >= len(m.misc.markers) {
		m.misc.selected = 0
	}
}

func (m shellModel) miscView(layout shellLayout) string {
	contentWidth := layout.width
	if layout.miscFramed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := m.miscLines(contentWidth, layout.miscContentHeight)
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

func (m shellModel) miscLines(width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case m.services.markerManager == nil:
		lines = []formLine{
			{text: miscPaneHeader, kind: formHeader},
			{text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", kind: formError},
			{text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", kind: formQuiet},
		}
	case m.misc.loading && !m.misc.loaded:
		lines = []formLine{{text: miscPaneHeader, kind: formHeader}, {text: " Loading markers...", kind: formQuiet}}
	case m.misc.loadErr != "":
		lines = append(formLines(formHeader, miscPaneHeader), formLines(formError, wrapIndentedText("Load failed: "+m.misc.loadErr, width)...)...)
		lines = append(lines, formLine{text: " Reopen the tab (alt+3) to retry.", kind: formQuiet})
	default:
		lines = m.miscMarkerLines(width, height)
	}

	out := padFormLines(lines, width, height)
	return out
}

func (m shellModel) miscMarkerLines(width, height int) []formLine {
	var header formLine
	switch {
	case m.misc.editing:
		header = formLine{text: " New marker description (enter=save, esc=cancel): " + m.misc.editBuffer + "█", kind: formHeader}
	case m.misc.creating:
		header = formLine{text: miscPaneHeader + " (creating marker...)", kind: formHeader}
	case m.misc.createErr != "":
		return append(formLines(formHeader, miscPaneHeader), formLines(formError, wrapIndentedText("Create failed: "+m.misc.createErr, width)...)...)
	case m.misc.createOK:
		header = formLine{text: miscPaneHeader + " (marker created!)", kind: formSuccess}
	default:
		header = formLine{text: miscPaneHeader + " (enter=add marker, up/down=select)", kind: formHeader}
	}
	lines := []formLine{header}
	if len(m.misc.markers) == 0 {
		lines = append(lines, formLine{text: "  no markers yet for the current stream/video", kind: formQuiet})
		return lines
	}
	// The pane draws a window around the selection rather than truncating the
	// tail, so moving the selection past the visible rows scrolls the list.
	visible := height - len(lines)
	start := paletteWindowStart(m.misc.selected, len(m.misc.markers), visible)
	for i := start; i < len(m.misc.markers) && i < start+visible; i++ {
		marker := m.misc.markers[i]
		prefix, kind := "  ", formField
		if i == m.misc.selected {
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
