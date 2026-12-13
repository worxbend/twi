package app

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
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

// asyncStatus is where one asynchronous Twitch call (a load or a save)
// stands. The states are exclusive, so the view picks one by its status.
type asyncStatus int

const (
	asyncIdle asyncStatus = iota
	asyncInFlight
	asyncSucceeded
	asyncNoChange
	asyncFailed
)

// asyncResult is one asynchronous call's status. err is the user-facing
// failure text and is set only with asyncFailed.
type asyncResult struct {
	status asyncStatus
	err    string
}

func failedResult(err string) asyncResult {
	return asyncResult{status: asyncFailed, err: err}
}

// streamInfoState drives the Stream Info tab: values hold the user-editable
// working field values (seeded from the last successful load or save),
// while original holds the last confirmed Twitch-side snapshot so saving
// only sends fields that actually changed.
type streamInfoState struct {
	load     asyncResult
	save     asyncResult
	loaded   bool // a load succeeded once; stays true across later reloads
	original broadcast.ChannelInfo

	values         [streamInfoFieldCount]string // tags comma-separated for display/edit
	categoryGameID string                       // Twitch game ID for category, set only via the category picker

	selected streamInfoField
	editing  bool
	editor   widget.LineEditor
}

// seed resets the working field values, and the confirmed snapshot they are
// diffed against on save, from a Twitch-side ChannelInfo after either a
// successful load or a successful save.
func (s *streamInfoState) seed(info broadcast.ChannelInfo) {
	s.original = info
	s.values[streamInfoFieldTitle] = info.Title
	s.values[streamInfoFieldCategory] = info.GameName
	s.categoryGameID = info.GameID
	s.values[streamInfoFieldLanguage] = info.Language
	s.values[streamInfoFieldTags] = strings.Join(info.Tags, ", ")
}

// diffChannelInfo returns the changed fields and the snapshot after the save.
func (s *streamInfoState) diffChannelInfo() (update broadcast.ChannelInfoUpdate, next broadcast.ChannelInfo) {
	title := strings.TrimSpace(s.values[streamInfoFieldTitle])
	category := strings.TrimSpace(s.values[streamInfoFieldCategory])
	language := strings.TrimSpace(s.values[streamInfoFieldLanguage])
	tags := parseStreamInfoTags(s.values[streamInfoFieldTags])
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

// editable reports whether the fields hold Twitch data no reload will replace.
func (s *streamInfoState) editable() bool {
	return s.loaded && s.load.status != asyncInFlight
}

func (s *streamInfoState) startEdit() {
	if !s.editable() {
		return
	}
	s.editing = true
	s.editor = widget.LineEditor{MaxRunes: streamInfoFieldMaxRunes(s.selected)}
	s.editor.Insert(s.values[s.selected])
}

func (s *streamInfoState) commitEdit() {
	s.values[s.selected] = s.editor.String()
	s.cancelEdit()
}

func (s *streamInfoState) cancelEdit() {
	s.editing = false
	s.editor = widget.LineEditor{}
}

// setCategory applies a category picker entry: its name and Twitch game ID
// together. The pinned "(no category)" entry has no ID and clears both.
func (s *streamInfoState) setCategory(game broadcast.Game) {
	s.categoryGameID = game.ID
	s.values[streamInfoFieldCategory] = ""
	if game.ID != "" {
		s.values[streamInfoFieldCategory] = game.Name
	}
}

// dismissSaveResult clears a finished save's outcome. A save still in
// flight stays visible until its result arrives.
func (s *streamInfoState) dismissSaveResult() {
	if s.save.status != asyncInFlight {
		s.save = asyncResult{}
	}
}

// handleStreamInfoKey handles all keys while the Stream Info tab is active
// and no overlay (palette/inspect/theme/emotes) is open; see the KeyMsg
// dispatch order in Update.
func handleStreamInfoKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	if m.streamInfo.editing {
		switch msg.String() {
		case "esc":
			m.streamInfo.cancelEdit()
		case "enter":
			m.streamInfo.commitEdit()
		default:
			m.streamInfo.editor.HandleKey(msg)
		}
		return nil
	}

	// Every field fits on the tab, so a page is the whole list.
	count := int(streamInfoFieldCount)
	if next, ok := widget.StepSelection(msg.String(), int(m.streamInfo.selected), count, count); ok {
		m.streamInfo.selected = streamInfoField(next)
		return nil
	}
	switch msg.String() {
	case "enter":
		if m.streamInfo.selected == streamInfoFieldCategory {
			if !m.streamInfo.editable() {
				return nil
			}
			return openCategoryPicker(m)
		}
		m.streamInfo.startEdit()
	case "ctrl+s":
		if cmd := scheduleStreamInfoSave(m); cmd != nil {
			return cmd
		}
	case "esc":
		m.streamInfo.dismissSaveResult()
	}
	return nil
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
