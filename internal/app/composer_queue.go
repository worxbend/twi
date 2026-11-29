package app

import "strings"

// failWith records why a send did not go through and undoes the queue. The
// message that failed and everything still waiting behind it go back into the
// composer, along with the reply they were aimed at, so the user can fix the
// problem and press enter again rather than retyping. When the restored draft
// runs into the cap, a cap note joins the failure instead of replacing it.
func (s *channelState) failWith(state composerSendState, feedback string, sent queuedComposerSend) {
	texts, reply := s.sending.drainUnsentComposerSends(sent)
	if s.restoreComposerText(texts...) {
		feedback += "; " + draftCappedFeedback
	}
	s.sending.report(state, feedback)
	s.composer.replyTo = reply
}

// restoreComposerText puts recovered text back into the composer, ahead of
// anything the user has typed since. Empty pieces are dropped, and a single
// space joins what is left, so a restored draft reads as one line. capped
// reports whether Twitch's limit cut the restored draft.
func (s *channelState) restoreComposerText(texts ...string) (capped bool) {
	if s == nil {
		return false
	}
	text := strings.TrimSpace(strings.Join(texts, " "))
	if text == "" {
		return false
	}
	if strings.TrimSpace(s.composer.text) != "" {
		text += " " + s.composer.text
	}
	return s.composer.setDraft(text)
}
