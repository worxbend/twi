package irc

import (
	"context"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
)

// sessionFactory builds the IRC session a Client drives. NewClient calls it
// once, and an auth refresh calls it again for the replacement session. The
// session calls onConnect when it registers and onMessage for every message it
// does not answer itself.
type sessionFactory func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession

// clientPorts are the side-effecting collaborators a Client reaches through.
// Each Client gets its own, resolved once by NewClient, so tests inject fakes
// per client instead of swapping package globals.
type clientPorts struct {
	makeSession     sessionFactory
	reserveChannels func(context.Context, string, []string) (*sendquota.ChannelLease, error)
	reservePermit   func(context.Context, string, string) error
}

func portsFrom(cfg Config) clientPorts {
	ports := clientPorts{makeSession: cfg.sessionFactory, reserveChannels: cfg.reserveChannels, reservePermit: cfg.ReservePermit}
	if ports.makeSession == nil {
		ports.makeSession = newManagedChatSession
	}
	if ports.reserveChannels == nil {
		ports.reserveChannels = sendquota.ReserveChannels
	}
	return ports
}

func newManagedChatSession(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
	return newManagedSession(username, token, channels, onConnect, onMessage)
}
