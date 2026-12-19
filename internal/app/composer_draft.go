package app

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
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

// composerDraft is one channel's composer: the text typed so far, the cursor
// offset from the end, sent-message history, the message it replies to, and
// the status-line notice for actions that are not a chat send. Clearing the
// text leaves the notice and sent history intact.
type composerDraft struct {
	text          string
	cursorFromEnd int
	history       widget.InputHistory
	replyTo       *composerReplyContext
	notice        widget.StatusNotice
}

// draftEditor is the line editor over this channel's draft. The draft keeps
// Twitch's limit as its cap, so it never holds more than one message can
// carry and never splits a grapheme cluster.
func (d *composerDraft) draftEditor() widget.LineEditor {
	ed := widget.LineEditor{Text: d.text, MaxRunes: twitch.MaxChatMessageRunes}
	ed.SetCursorFromEnd(d.cursorFromEnd)
	return ed
}

func (d *composerDraft) syncEditor(ed widget.LineEditor) {
	d.text = ed.String()
	d.cursorFromEnd = ed.CursorFromEnd()
}

func (d *composerDraft) splitAtCursor() (before, after string) {
	ed := d.draftEditor()
	return ed.BeforeCursor(), ed.AfterCursor()
}

// appendDraft inserts text at the cursor. capped reports whether the cap cut
// any of it, so the caller can say so.
func (d *composerDraft) appendDraft(text string) (capped bool) {
	ed := d.draftEditor()
	capped = ed.Insert(text)
	d.syncEditor(ed)
	d.history.ResetBrowse()
	return capped
}

// setDraft replaces the draft and places the cursor at the end. capped
// reports whether the cap cut the new text, so the caller can say so.
func (d *composerDraft) setDraft(text string) (capped bool) {
	d.clearDraft()
	return d.appendDraft(text)
}

func (d *composerDraft) clearDraft() {
	d.text = ""
	d.cursorFromEnd = 0
	d.history.ResetBrowse()
}

// handleKey applies shared LineEditor cursor and editing keys to the draft.
func (d *composerDraft) handleKey(msg tea.KeyPressMsg) (handled, capped bool) {
	before := d.text
	ed := d.draftEditor()
	handled, capped = ed.ApplyKey(msg)
	if !handled {
		return false, false
	}
	d.syncEditor(ed)
	if d.text != before {
		d.history.ResetBrowse()
	}
	return true, capped
}

func (d *composerDraft) historyPrev() bool {
	next, ok := d.history.Previous(d.text)
	if !ok {
		return false
	}
	d.text = next
	d.cursorFromEnd = 0
	return true
}

func (d *composerDraft) historyNext() bool {
	next, ok := d.history.Next()
	if !ok {
		return false
	}
	d.text = next
	d.cursorFromEnd = 0
	return true
}

// insertComposerText inserts typed or pasted text at the composer's cursor.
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
