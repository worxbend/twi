// Package timeline holds the rules of one channel's chat timeline: how an
// arriving message settles or reveals, how finished reveals settle, and how
// a moderation event redacts what is already shown. It also holds a
// channel's chatter Roster and the predicates the chat filters match
// messages with; the shell keeps the filters' labels and shortcuts.
//
// It owns no Bubble Tea type and no layout. The shell keeps the timeline's
// storage (it implements Store and Moderated), measures and renders rows for
// it (View), and turns a Result into the commands it schedules.
package timeline

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// Service applies the timeline rules. Its zero value is ready to use. It is
// a value the shell copies with its model, as Bubble Tea copies the model on
// every update.
type Service struct {
	// revealSeq numbers reveal IDs, so a message ID that arrives twice
	// (a resent or replayed message) still names two distinct reveals.
	revealSeq int
}

// Store is a timeline that messages and finished reveals settle into.
type Store interface {
	// ScrollOffset is how many rows the reader has scrolled up from the
	// live tail; zero means they follow it.
	ScrollOffset() int
	SetScrollOffset(offset int)
	// Reveals is the queue of the timeline's reveals in flight.
	Reveals() *reveal.Queue
	// AppendSettled adds message to the settled history, within the
	// timeline's scrollback limit.
	AppendSettled(message twitch.ChatMessage)
	// QueueReveal records message as animating in under the reveal id.
	QueueReveal(id string, message twitch.ChatMessage)
	// SettleReveal takes id out of the animating set and returns its
	// message, or false when id is no longer animating.
	SettleReveal(id string) (twitch.ChatMessage, bool)
}

// Moderated is a timeline a moderation event can redact.
type Moderated interface {
	// Clear empties the settled history and the reveals in flight.
	Clear()
	// MarkDeleted marks every message matching pred as deleted.
	MarkDeleted(pred func(twitch.ChatMessage) bool)
}

// RowCounter measures a timeline as drawn: its total chat rows.
type RowCounter interface {
	RowCount() int
}

// View is the on-screen timeline as the shell draws it.
type View interface {
	RowCounter
	// RenderRows renders message as the rows its reveal animates.
	RenderRows(message twitch.ChatMessage) []render.Row
}

// SelfRoster is a channel's chatter roster as the user's own USERSTATE
// feeds it.
type SelfRoster interface {
	// ObserveSelf records the user's identity under login without counting
	// a chat message.
	ObserveSelf(login string, state twitch.UserState, at time.Time)
}

// ApplyUserState feeds the user's own USERSTATE to the channel's roster, so
// their role shows up in @mention completion and author metadata like
// anyone else's. The login is the one USERSTATE names, else fallbackLogin
// (the signed-in login); with neither there is nobody to record.
func (s *Service) ApplyUserState(roster SelfRoster, state twitch.UserState, fallbackLogin string, at time.Time) {
	login := strings.TrimSpace(state.AuthorLogin)
	if login == "" {
		login = strings.TrimSpace(fallbackLogin)
	}
	if login == "" {
		return
	}
	roster.ObserveSelf(login, state, at)
}
