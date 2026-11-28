package irc

import (
	"sync"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// duplicateWindow is how long Twitch remembers a message well enough to
// reject an identical repeat with msg_duplicate.
const duplicateWindow = 30 * time.Second

// duplicateGuard applies Twitch's duplicate-message rule before a send, so the
// sender learns to change the text instead of Twitch dropping it silently.
//
// It does not count messages: sendquota is the single owner of the 20 and 100
// per 30s allowances, across every twi process on the machine.
//
// check and commit are separate on purpose. A send can still fail after the
// check (permit denied, queue full); recording it then would refuse the retry
// as a repeat of a message that never went out.
type duplicateGuard struct {
	mu   sync.Mutex
	now  func() time.Time
	last map[string]time.Time
}

func newDuplicateGuard(now func() time.Time) *duplicateGuard {
	if now == nil {
		now = time.Now
	}
	return &duplicateGuard{now: now, last: make(map[string]time.Time)}
}

// check returns twitch.ErrDuplicateMessage when text went to destination
// within duplicateWindow. It records nothing.
func (g *duplicateGuard) check(destination, text string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	at, ok := g.last[duplicateKey(destination, text)]
	if ok && g.now().Sub(at) < duplicateWindow {
		return twitch.ErrDuplicateMessage
	}
	return nil
}

// commit records text as sent to destination. Call it only once the line is
// queued on the session.
func (g *duplicateGuard) commit(destination, text string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	g.prune(now)
	g.last[duplicateKey(destination, text)] = now
}

func (g *duplicateGuard) prune(now time.Time) {
	cutoff := now.Add(-duplicateWindow)
	for key, at := range g.last {
		if !at.After(cutoff) {
			delete(g.last, key)
		}
	}
}

func duplicateKey(destination, text string) string {
	return destination + "\x00" + text
}
