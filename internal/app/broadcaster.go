package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
)

// helixCommand runs call against session in a Bubble Tea command, bounded by
// the shell's lifetime and twitchRequestTimeout, and delivers the message
// call returns. It is a function, not a shellModel method, to keep that
// type's method count down (budget).
func helixCommand(lifetime context.Context, session *broadcast.Session, call func(context.Context, *broadcast.Session) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()
		return call(ctx, session)
	}
}
