package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/twitch"
)

const streamInfoRequestTimeout = 5 * time.Second

// streamInfoTitleRow heads the tab's placeholder states (loading, error,
// unavailable) the same way the field list is headed when loaded.
const streamInfoTitleRow = " Stream Info"

// streamInfoField is one editable row on the Stream Info tab.
type streamInfoField int

const (
	streamInfoFieldTitle streamInfoField = iota
	streamInfoFieldCategory
	streamInfoFieldLanguage
	streamInfoFieldTags
	streamInfoFieldCount
)

var streamInfoFieldLabels = [streamInfoFieldCount]string{
	streamInfoFieldTitle:    "Title",
	streamInfoFieldCategory: "Category",
	streamInfoFieldLanguage: "Language",
	streamInfoFieldTags:     "Tags",
}

// streamInfoState drives the Stream Info tab: the fields hold the
// user-editable working values (seeded from the last successful load or
// save), while original holds the last confirmed Twitch-side snapshot so
// saving only sends fields that actually changed.
type streamInfoState struct {
	loading  bool
	loaded   bool
	loadErr  string
	original twitch.ChannelInfo

	title          string
	category       string
	categoryGameID string // Twitch game ID for category, set only via the category picker
	language       string
	tags           string // comma-separated for display/edit

	selected streamInfoField
	editing  bool
	editor   lineEditor

	saving        bool
	saveErr       string
	saveOK        bool
	saveNoChanges bool
}

type streamInfoLoadedMsg struct {
	broadcasterID string
	info          twitch.ChannelInfo
	err           error
}

type streamInfoSavedMsg struct {
	info      twitch.ChannelInfo
	err       error
	noChanges bool
}

// scheduleStreamInfoLoad fetches the logged-in broadcaster's current channel
// info the first time the Stream Info tab opens (or after a failed load).
// Repeat opens reuse the already-resolved broadcaster ID instead of looking
// it up again.
func (m *shellModel) scheduleStreamInfoLoad() tea.Cmd {
	if m.services.channelManager == nil {
		m.streamInfo.loadErr = "Stream Info requires Twitch API credentials (client ID + OAuth token); run `twi login`."
		return nil
	}
	if m.streamInfo.loading {
		return nil
	}
	m.streamInfo.loading = true
	m.streamInfo.loadErr = ""

	channelManager := m.services.channelManager
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, streamInfoRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return streamInfoLoadedMsg{err: err}
		}

		info, err := channelManager.GetChannelInformation(ctx, id)
		if err != nil {
			return streamInfoLoadedMsg{broadcasterID: id, err: err}
		}
		return streamInfoLoadedMsg{broadcasterID: id, info: info}
	}
}

func (m shellModel) applyStreamInfoLoaded(msg streamInfoLoadedMsg) shellModel {
	m.streamInfo.loading = false
	if msg.broadcasterID != "" {
		m.selfBroadcasterID = msg.broadcasterID
	}
	if msg.err != nil {
		m.streamInfo.loadErr = streamInfoErrorMessage(msg.err)
		return m
	}
	m.streamInfo.loadErr = ""
	m.streamInfo.loaded = true
	m.seedStreamInfoFields(msg.info)
	return m
}

// scheduleStreamInfoSave diffs the working field values against the last
// confirmed snapshot and sends only the changed fields to Twitch. The
// category's Twitch game ID is always already known - it's only ever set by
// picking a real category in the category picker (category_picker.go), never
// typed - so no name->ID resolution is needed here.
func (m *shellModel) scheduleStreamInfoSave() tea.Cmd {
	if m.services.channelManager == nil || m.streamInfo.saving {
		return nil
	}
	if m.selfBroadcasterID == "" {
		m.streamInfo.saveErr = "Cannot save yet: stream info has not finished loading. Reopen the tab (alt+2) to retry."
		return nil
	}

	original := m.streamInfo.original
	title := strings.TrimSpace(m.streamInfo.title)
	category := strings.TrimSpace(m.streamInfo.category)
	categoryGameID := m.streamInfo.categoryGameID
	language := strings.TrimSpace(m.streamInfo.language)
	tags := parseStreamInfoTags(m.streamInfo.tags)
	broadcasterID := m.selfBroadcasterID
	channelManager := m.services.channelManager

	m.streamInfo.saving = true
	m.streamInfo.saveErr = ""
	m.streamInfo.saveOK = false
	m.streamInfo.saveNoChanges = false

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, streamInfoRequestTimeout)
		defer cancel()

		update := twitch.ChannelInfoUpdate{}
		next := original
		if title != original.Title {
			update.Title = &title
			next.Title = title
		}
		if language != original.Language {
			update.Language = &language
			next.Language = language
		}
		if !slices.Equal(tags, original.Tags) {
			update.Tags = &tags
			next.Tags = tags
		}
		if category != original.GameName {
			id := categoryGameID
			update.GameID = &id
			next.GameID = id
			next.GameName = category
		}

		if update.IsEmpty() {
			return streamInfoSavedMsg{info: next, noChanges: true}
		}
		if err := channelManager.ModifyChannelInformation(ctx, broadcasterID, update); err != nil {
			return streamInfoSavedMsg{err: err}
		}
		return streamInfoSavedMsg{info: next}
	}
}

func (m shellModel) applyStreamInfoSaved(msg streamInfoSavedMsg) shellModel {
	m.streamInfo.saving = false
	if msg.err != nil {
		m.streamInfo.saveErr = streamInfoErrorMessage(msg.err)
		m.streamInfo.saveOK = false
		return m
	}
	m.streamInfo.saveErr = ""
	m.streamInfo.saveOK = !msg.noChanges
	m.streamInfo.saveNoChanges = msg.noChanges
	m.seedStreamInfoFields(msg.info)
	return m
}

// seedStreamInfoFields resets the working field values (and the confirmed
// snapshot they are diffed against on save) from a Twitch-side ChannelInfo,
// after either a successful load or a successful save.
func (m *shellModel) seedStreamInfoFields(info twitch.ChannelInfo) {
	m.streamInfo.original = info
	m.streamInfo.title = info.Title
	m.streamInfo.category = info.GameName
	m.streamInfo.categoryGameID = info.GameID
	m.streamInfo.language = info.Language
	m.streamInfo.tags = strings.Join(info.Tags, ", ")
}

// wrapIndentedText greedily word-wraps text into lines no wider than width,
// each prefixed with a leading space to match the tab's other lines. Twitch
// API error bodies and long guidance messages can easily exceed one line at
// typical terminal widths, so fitLine's single-line truncation would hide
// the actionable part of the message.
func wrapIndentedText(text string, width int) []string {
	width = clampMin(width-1, 1)
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	current := ""
	for _, word := range words {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if current != "" && uniseg.StringWidth(candidate) > width {
			lines = append(lines, " "+current)
			current = word
			continue
		}
		current = candidate
	}
	if current != "" {
		lines = append(lines, " "+current)
	}
	return lines
}

// streamInfoErrorMessage turns a Twitch channel-info error into user-facing
// text. A 401 from Get/Modify Channel Information means the current token
// predates (or otherwise lacks) channel:manage:broadcast - re-running `twi
// login` is the actual fix, so say so directly instead of showing the raw
// Twitch JSON body.
func streamInfoErrorMessage(err error) string {
	if twitch.IsMissingScope(err) {
		return "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+2)."
	}
	return err.Error()
}

func parseStreamInfoTags(raw string) []string {
	parts := strings.Split(raw, ",")
	tags := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			tags = append(tags, part)
		}
	}
	return tags
}

// handleStreamInfoKey handles all keys while the Stream Info tab is active
// and no overlay (palette/inspect/theme/emotes) is open; see the KeyMsg
// dispatch order in Update.
func (m shellModel) handleStreamInfoKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	if m.streamInfo.editing {
		switch msg.String() {
		case "esc":
			m.streamInfo.editing = false
			m.streamInfo.editor = lineEditor{}
		case "enter":
			m.commitStreamInfoEdit()
		default:
			m.streamInfo.editor.handleKey(msg)
		}
		return m, nil
	}

	switch msg.String() {
	case "up":
		m.moveStreamInfoSelection(-1)
	case "down", "tab":
		m.moveStreamInfoSelection(1)
	case "enter":
		if m.streamInfo.selected == streamInfoFieldCategory {
			if !m.streamInfo.loaded || m.streamInfo.loading {
				return m, nil
			}
			return m, m.openCategoryPicker()
		}
		m.startStreamInfoEdit()
	case "ctrl+s":
		if cmd := m.scheduleStreamInfoSave(); cmd != nil {
			return m, cmd
		}
	case "esc":
		m.streamInfo.saveErr = ""
		m.streamInfo.saveOK = false
		m.streamInfo.saveNoChanges = false
	}
	return m, nil
}

func (m *shellModel) moveStreamInfoSelection(delta int) {
	selected := (int(m.streamInfo.selected) + delta + int(streamInfoFieldCount)) % int(streamInfoFieldCount)
	m.streamInfo.selected = streamInfoField(selected)
}

func (m *shellModel) startStreamInfoEdit() {
	if !m.streamInfo.loaded || m.streamInfo.loading {
		return
	}
	m.streamInfo.editing = true
	m.streamInfo.editor = lineEditor{maxRunes: streamInfoFieldMaxRunes(m.streamInfo.selected)}
	m.streamInfo.editor.insert(m.streamInfoFieldValue(m.streamInfo.selected))
}

// streamInfoFieldMaxRunes caps the title at Twitch's limit: Modify Channel
// Information rejects a longer one ("Title exceeds the 140 character
// limit"). Language and tags stay uncapped; Twitch validates those.
func streamInfoFieldMaxRunes(field streamInfoField) int {
	if field == streamInfoFieldTitle {
		return 140
	}
	return 0
}

func (m *shellModel) commitStreamInfoEdit() {
	m.setStreamInfoFieldValue(m.streamInfo.selected, m.streamInfo.editor.String())
	m.streamInfo.editing = false
	m.streamInfo.editor = lineEditor{}
}

func (m shellModel) streamInfoFieldValue(field streamInfoField) string {
	switch field {
	case streamInfoFieldTitle:
		return m.streamInfo.title
	case streamInfoFieldCategory:
		return m.streamInfo.category
	case streamInfoFieldLanguage:
		return m.streamInfo.language
	case streamInfoFieldTags:
		return m.streamInfo.tags
	default:
		return ""
	}
}

func (m *shellModel) setStreamInfoFieldValue(field streamInfoField, value string) {
	switch field {
	case streamInfoFieldTitle:
		m.streamInfo.title = value
	case streamInfoFieldCategory:
		m.streamInfo.category = value
	case streamInfoFieldLanguage:
		m.streamInfo.language = value
	case streamInfoFieldTags:
		m.streamInfo.tags = value
	}
}

func (m shellModel) streamInfoView(layout shellLayout) string {
	contentWidth := layout.width
	if layout.streamInfoFramed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := m.streamInfoLines(contentWidth, layout.streamInfoContentHeight)
	content := strings.Join(m.styleFormLines(lines, contentWidth), "\n")
	if !layout.streamInfoFramed {
		return fitBlock(content, layout.width, layout.streamInfoHeight)
	}
	return m.renderPane(paneSpec{
		icon:          "📺",
		title:         "Stream Info",
		content:       content,
		width:         layout.width,
		contentHeight: layout.streamInfoContentHeight,
		padding:       1,
		accent:        m.theme.Success,
		focused:       true,
	})
}

func (m shellModel) streamInfoLines(width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case m.services.channelManager == nil:
		lines = []formLine{
			{text: streamInfoTitleRow, kind: formHeader},
			{text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", kind: formError},
			{text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", kind: formQuiet},
		}
	case m.streamInfo.loading && !m.streamInfo.loaded:
		lines = []formLine{{text: streamInfoTitleRow, kind: formHeader}, {text: " Loading current stream info...", kind: formQuiet}}
	case m.streamInfo.loadErr != "":
		lines = append(formLines(formHeader, streamInfoTitleRow), formLines(formError, wrapIndentedText("Load failed: "+m.streamInfo.loadErr, width)...)...)
		lines = append(lines, formLine{text: " Reopen the tab (alt+2) to retry.", kind: formQuiet})
	default:
		lines = m.streamInfoFieldLines(width)
	}

	out := padFormLines(lines, width, height)
	return out
}

func (m shellModel) streamInfoFieldLines(width int) []formLine {
	var lines []formLine
	switch {
	case m.streamInfo.saving:
		lines = formLines(formHeader, " Stream Info (saving...)")
	case m.streamInfo.saveErr != "":
		lines = formLines(formError, wrapIndentedText("Stream Info: save failed: "+m.streamInfo.saveErr, width)...)
	case m.streamInfo.saveNoChanges:
		lines = formLines(formHeader, " Stream Info: no changes to save")
	case m.streamInfo.saveOK:
		lines = formLines(formSuccess, " Stream Info: saved")
	default:
		lines = formLines(formHeader, " Stream Info (enter=edit/select category, ctrl+s=save, esc=dismiss)")
	}

	for field := streamInfoField(0); field < streamInfoFieldCount; field++ {
		prefix, kind := "  ", formField
		value := m.streamInfoFieldValue(field)
		if m.streamInfo.selected == field {
			prefix, kind = pickerSelectedPrefix, formSelected
			if m.streamInfo.editing {
				value = m.streamInfo.editor.String() + "█"
			}
		}
		lines = append(lines, formLine{text: fmt.Sprintf("%s%s: %s", prefix, streamInfoFieldLabels[field], value), kind: kind})
	}
	return lines
}
