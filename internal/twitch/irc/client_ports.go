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
	// quota takes send permits when reservePermit is nil.
	quota *sendquota.Store
}

func portsFrom(cfg Config) clientPorts {
	quota := cfg.Quota
	if quota == nil {
		quota = sendquota.Default()
	}
	ports := clientPorts{makeSession: cfg.sessionFactory, reserveChannels: cfg.reserveChannels, reservePermit: cfg.ReservePermit, quota: quota}
	if ports.makeSession == nil {
		ports.makeSession = managedSessionFactory(quota)
	}
	if ports.reserveChannels == nil {
		ports.reserveChannels = quota.ReserveChannels
	}
	return ports
}

// managedSessionFactory builds managed sessions that take their connection
// permits from quota.
func managedSessionFactory(quota *sendquota.Store) sessionFactory {
	return func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		session := newManagedSession(username, token, channels, onConnect, onMessage)
		session.reserve = connectionPermits(quota, username)
		return session
	}
}
