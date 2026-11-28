package app

import (
	"fmt"

	"github.com/worxbend/twi/internal/twitch"
)

// draftCappedFeedback tells the user the draft stopped at Twitch's limit.
var draftCappedFeedback = fmt.Sprintf("message capped at %d characters", twitch.MaxChatMessageRunes)

// draftEditor is the line editor over this channel's draft. The draft keeps
// Twitch's limit as its cap, so it never holds more than one message can
// carry and never ends inside a grapheme cluster.
func (s *channelState) draftEditor() lineEditor {
	return lineEditor{text: s.composerText, maxRunes: twitch.MaxChatMessageRunes}
}

// appendDraft adds text to the end of the draft. capped reports whether the
// cap cut any of it, so the caller can say so.
func (s *channelState) appendDraft(text string) (capped bool) {
	draft := s.draftEditor()
	capped = draft.insert(text)
	s.composerText = draft.String()
	return capped
}

// setDraft replaces the draft. capped reports whether the cap cut the new
// text, so the caller can say so.
func (s *channelState) setDraft(text string) (capped bool) {
	s.clearDraft()
	return s.appendDraft(text)
}

// restoreDraft replaces the draft with text recovered from failed sends.
// The feedback already names the failure, so a cap note joins it instead of
// replacing it.
func (s *channelState) restoreDraft(text string) {
	if s.setDraft(text) {
		s.sendFeedback += "; " + draftCappedFeedback
	}
}

func (s *channelState) clearDraft() {
	s.composerText = ""
}

// backspaceDraft removes the draft's last grapheme cluster.
func (s *channelState) backspaceDraft() {
	draft := s.draftEditor()
	draft.backspace()
	s.composerText = draft.String()
}
