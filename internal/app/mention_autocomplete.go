package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
)

// mentionSuggestionLimit bounds how many completions are offered at once.
// The chips share the composer card's bottom border, which leaves out those
// that do not fit.
const mentionSuggestionLimit = 6

// mentionAutocompleteState tracks the @mention completion popup for the
// active composer draft.
//
// The candidate list itself is never stored: it is derived from the draft and
// the channel roster on every render, so it stays correct as new people talk
// without any invalidation logic. Only the user's own choices - which
// candidate is selected, and whether they dismissed the strip - live here.
type mentionAutocompleteState struct {
	selected int
	// dismissedFor is the prefix the user pressed esc on. The strip stays
	// hidden until the prefix changes, so esc means "not for this word"
	// rather than "never again".
	dismissedFor string
	dismissed    bool
}

// mentionSuggestions returns the completions offered for the current draft,
// or nil when the strip should be hidden.
func mentionSuggestions(m shellModel) []*timeline.Chatter {
	if !composerFocused(m) {
		return nil
	}
	state := activeChannelState(m)
	before, after := state.composer.splitAtCursor()
	if after != "" {
		if r, _ := utf8.DecodeRuneInString(after); !unicode.IsSpace(r) {
			return nil
		}
	}
	prefix, ok := widget.MentionPrefix(before)
	if !ok {
		return nil
	}
	if m.mentionAutocomplete.dismissed && m.mentionAutocomplete.dismissedFor == prefix {
		return nil
	}
	q := widget.NewMatchQuery(prefix)
	matches := state.roster.CompletionsByRank(mentionSuggestionLimit, func(entry *timeline.Chatter) int {
		return int(q.MatchAny(entry.Login, entry.DisplayName))
	})
	// Offering a single candidate that already equals what was typed is
	// noise - there is nothing left to complete.
	if len(matches) == 1 && strings.EqualFold(matches[0].Login, prefix) {
		return nil
	}
	return matches
}

// mentionSelectedIndex clamps the stored selection against the live candidate
// list, which can shrink as the user keeps typing.
func mentionSelectedIndex(m shellModel, matches []*timeline.Chatter) int {
	if len(matches) == 0 {
		return 0
	}
	selected := m.mentionAutocomplete.selected
	if selected < 0 || selected >= len(matches) {
		return 0
	}
	return selected
}

func moveMentionSelection(m *shellModel, delta int) {
	matches := mentionSuggestions(*m)
	if len(matches) == 0 {
		return
	}
	count := len(matches)
	m.mentionAutocomplete.selected = (mentionSelectedIndex(*m, matches) + delta + count) % count
}

// acceptMentionSuggestion replaces the @prefix left of the cursor with the
// selected chatter's mention name and a trailing space (unless one already
// follows the cursor), so the user can keep typing.
func acceptMentionSuggestion(m *shellModel) bool {
	matches := mentionSuggestions(*m)
	if len(matches) == 0 {
		return false
	}
	entry := matches[mentionSelectedIndex(*m, matches)]
	state := activeChannelState(*m)
	before, after := state.composer.splitAtCursor()
	lead, _, ok := strings.CutLast(before, "@")
	if !ok {
		return false
	}
	ed := state.composer.draftEditor()
	ed.SetText(lead + after)
	ed.SetCursor(len(lead))
	suffix := " "
	if strings.HasPrefix(after, " ") {
		suffix = ""
	}
	capped := ed.Insert("@" + entry.MentionName() + suffix)
	if suffix == "" {
		ed.MoveRight()
	}
	state.composer.syncEditor(ed)
	state.composer.history.ResetBrowse()
	if capped {
		state.composer.notice = draftCappedNotice(m.frames.lastFrameAt)
	}
	m.mentionAutocomplete = mentionAutocompleteState{}
	return true
}

// dismissMentionSuggestions hides the strip for the current word only.
func dismissMentionSuggestions(m *shellModel) bool {
	before, _ := activeChannelState(*m).composer.splitAtCursor()
	prefix, ok := widget.MentionPrefix(before)
	if !ok {
		return false
	}
	if len(mentionSuggestions(*m)) == 0 {
		return false
	}
	m.mentionAutocomplete = mentionAutocompleteState{
		dismissedFor: prefix,
		dismissed:    true,
	}
	return true
}

// resetMentionSelection returns the highlight to the first candidate. It runs
// whenever the draft changes so a stale index never carries over to a
// different candidate list.
func resetMentionSelection(m *shellModel) {
	m.mentionAutocomplete.selected = 0
}
