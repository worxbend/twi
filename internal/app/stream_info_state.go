package app

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
)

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
	original broadcast.ChannelInfo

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

// seedStreamInfoFields resets the working field values (and the confirmed
// snapshot they are diffed against on save) from a Twitch-side ChannelInfo,
// after either a successful load or a successful save.
func (m *shellModel) seedStreamInfoFields(info broadcast.ChannelInfo) {
	m.streamInfo.original = info
	m.streamInfo.title = info.Title
	m.streamInfo.category = info.GameName
	m.streamInfo.categoryGameID = info.GameID
	m.streamInfo.language = info.Language
	m.streamInfo.tags = strings.Join(info.Tags, ", ")
}

// diffChannelInfo returns the changed fields and the snapshot after the save.
func (s streamInfoState) diffChannelInfo() (update broadcast.ChannelInfoUpdate, next broadcast.ChannelInfo) {
	title := strings.TrimSpace(s.title)
	category := strings.TrimSpace(s.category)
	language := strings.TrimSpace(s.language)
	tags := parseStreamInfoTags(s.tags)
	next = s.original
	if title != s.original.Title {
		update.Title = &title
		next.Title = title
	}
	if language != s.original.Language {
		update.Language = &language
		next.Language = language
	}
	if !slices.Equal(tags, s.original.Tags) {
		update.Tags = &tags
		next.Tags = tags
	}
	if category != s.original.GameName {
		update.GameID = &s.categoryGameID
		next.GameID = s.categoryGameID
		next.GameName = category
	}
	return update, next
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
