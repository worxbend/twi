package irc

import "context"

// sessionFactory builds the IRC session a Client drives. NewClient calls it
// once, and an auth refresh calls it again for the replacement session.
type sessionFactory func(username, token string, channels []string) chatSession

// clientPorts are the side-effecting collaborators a Client reaches through.
// Each Client gets its own, resolved once by NewClient, so tests inject fakes
// per client instead of swapping package globals.
type clientPorts struct {
	makeSession   sessionFactory
	reservePermit func(context.Context, string, string) error
}

func portsFrom(cfg Config) clientPorts {
	ports := clientPorts{makeSession: cfg.sessionFactory, reservePermit: cfg.ReservePermit}
	if ports.makeSession == nil {
		ports.makeSession = newManagedChatSession
	}
	return ports
}

func newManagedChatSession(username, token string, channels []string) chatSession {
	return newManagedSession(username, token, channels)
}
