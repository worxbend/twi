package app

// sendPipeline is one channel's composer send queue: the send in flight, the
// sends waiting behind it, and the state and feedback the status line shows.
type sendPipeline struct {
	active   *queuedComposerSend
	queue    []queuedComposerSend
	state    composerSendState
	feedback string
}

// report sets the send state and the feedback that explains it.
func (p *sendPipeline) report(state composerSendState, feedback string) {
	p.state = state
	p.feedback = feedback
}

// statusText is the send feedback as the status line labels it, or ""
// before any send has reported.
func (p *sendPipeline) statusText() string {
	if p.feedback == "" {
		return ""
	}
	return "send: " + p.feedback
}

// drainUnsentComposerSends empties the queue of messages waiting to be sent and
// returns their text, newest last, together with the reply context they shared
// (nil when they did not all share one). Callers use it to put a failed batch
// back in front of the user instead of losing what they typed.
func (p *sendPipeline) drainUnsentComposerSends(active queuedComposerSend) ([]string, *composerReplyContext) {
	if p == nil {
		return nil, nil
	}
	texts := make([]string, 0, len(p.queue)+1)
	texts = append(texts, active.restoreText())
	for _, queued := range p.queue {
		texts = append(texts, queued.restoreText())
	}
	reply := commonReplyContext(active, p.queue)
	p.queue = nil
	return texts, reply
}
