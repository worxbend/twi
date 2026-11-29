package app

import (
	"fmt"

	"github.com/worxbend/twi/internal/twitch"
)

// draftCappedFeedback tells the user the draft stopped at Twitch's limit.
var draftCappedFeedback = fmt.Sprintf("message capped at %d characters", twitch.MaxChatMessageRunes)

// composerDraft is one channel's unsent composer input: the text typed so
// far and the message it replies to, if any.
type composerDraft struct {
	text    string
	replyTo *composerReplyContext
}

// draftEditor is the line editor over this channel's draft. The draft keeps
// Twitch's limit as its cap, so it never holds more than one message can
// carry and never ends inside a grapheme cluster.
func (d *composerDraft) draftEditor() lineEditor {
	return lineEditor{text: d.text, maxRunes: twitch.MaxChatMessageRunes}
}

// appendDraft adds text to the end of the draft. capped reports whether the
// cap cut any of it, so the caller can say so.
func (d *composerDraft) appendDraft(text string) (capped bool) {
	draft := d.draftEditor()
	capped = draft.insert(text)
	d.text = draft.String()
	return capped
}

// setDraft replaces the draft. capped reports whether the cap cut the new
// text, so the caller can say so.
func (d *composerDraft) setDraft(text string) (capped bool) {
	d.clearDraft()
	return d.appendDraft(text)
}

// restoreDraft replaces the draft with text recovered from failed sends.
// The feedback already names the failure, so a cap note joins it instead of
// replacing it.
func (s *channelState) restoreDraft(text string) {
	if s.composer.setDraft(text) {
		s.sending.feedback += "; " + draftCappedFeedback
	}
}

func (d *composerDraft) clearDraft() {
	d.text = ""
}

// backspaceDraft removes the draft's last grapheme cluster.
func (d *composerDraft) backspaceDraft() {
	draft := d.draftEditor()
	draft.backspace()
	d.text = draft.String()
}

// insertComposerText appends typed or pasted text to the composer.
//
// A bracketed paste arrives as one burst of runes and can carry line breaks
// and more text than Twitch will accept. The transport already refuses to put
// a line break on the wire, but silently sending only part of what the
// composer shows is its own surprise, so both are resolved here where the
// user can still see and edit the result: breaks collapse to spaces, and the
// text stops at Twitch's limit rather than being trimmed later.
func (m *shellModel) insertComposerText(text string) {
	state := m.activeChannelState()
	if state.composer.appendDraft(text) {
		state.sending.feedback = draftCappedFeedback
	}
}
