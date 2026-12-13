package app

import (
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

// draftCappedFeedback tells the user the draft stopped at Twitch's limit.
var draftCappedFeedback = fmt.Sprintf("message capped at %d characters", twitch.MaxChatMessageRunes)

// draftCappedNotice is the notice raised at frame clock time at when typing,
// a paste or a completion runs into Twitch's limit.
func draftCappedNotice(at time.Time) widget.StatusNotice {
	return widget.StatusNotice{Kind: widget.NoticeInfo, Text: draftCappedFeedback, At: at}
}

// composerDraft is one channel's composer: the text typed so far, the
// message it replies to, and the status-line notice for actions that are
// not a chat send. Clearing the text leaves the notice.
type composerDraft struct {
	text    string
	replyTo *composerReplyContext
	notice  widget.StatusNotice
}

// draftEditor is the line editor over this channel's draft. The draft keeps
// Twitch's limit as its cap, so it never holds more than one message can
// carry and never ends inside a grapheme cluster.
func (d *composerDraft) draftEditor() widget.LineEditor {
	return widget.LineEditor{Text: d.text, MaxRunes: twitch.MaxChatMessageRunes}
}

// appendDraft adds text to the end of the draft. capped reports whether the
// cap cut any of it, so the caller can say so.
func (d *composerDraft) appendDraft(text string) (capped bool) {
	draft := d.draftEditor()
	capped = draft.Insert(text)
	d.text = draft.String()
	return capped
}

// setDraft replaces the draft. capped reports whether the cap cut the new
// text, so the caller can say so.
func (d *composerDraft) setDraft(text string) (capped bool) {
	d.clearDraft()
	return d.appendDraft(text)
}

func (d *composerDraft) clearDraft() {
	d.text = ""
}

// backspaceDraft removes the draft's last grapheme cluster.
func (d *composerDraft) backspaceDraft() {
	draft := d.draftEditor()
	draft.Backspace()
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
func insertComposerText(m *shellModel, text string) {
	state := activeChannelState(*m)
	if state.composer.appendDraft(text) {
		state.composer.notice = draftCappedNotice(m.frames.lastFrameAt)
	}
}
