package irc

import (
	"context"
	"strings"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
)

// sessionFactory builds the IRC session a Client drives. NewClient calls it
// once, and an auth refresh calls it again for the replacement session. The
// session calls onConnect when it registers and onMessage for every message it
// does not answer itself.
type sessionFactory func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession

// leaseStore is the channel lease a Client holds for one Connect: the
// channels this account occupies, shared with other local processes.
// *sendquota.ChannelLease implements it.
type leaseStore interface {
	Add(ctx context.Context, channels []string) error
	Remove(ctx context.Context, channel string) error
	Errors() <-chan error
	ReclaimedCount() int
	Close() error
}

// channelReserver leases channels for an account and returns the lease.
type channelReserver func(ctx context.Context, account string, channels []string) (leaseStore, error)

// reserveLeases adapts a sendquota reservation to channelReserver.
func reserveLeases(reserve func(context.Context, string, []string) (*sendquota.ChannelLease, error)) channelReserver {
	return func(ctx context.Context, account string, channels []string) (leaseStore, error) {
		lease, err := reserve(ctx, account, channels)
		if err != nil {
			return nil, err
		}
		return lease, nil
	}
}

// clientPorts are the side-effecting collaborators a Client reaches through.
// Each Client gets its own, resolved once by NewClient, so tests inject fakes
// per client instead of swapping package globals.
type clientPorts struct {
	makeSession     sessionFactory
	reserveChannels channelReserver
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
		ports.reserveChannels = reserveLeases(quota.ReserveChannels)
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

// connectionPermits takes username's IRC connection permits from quota.
func connectionPermits(quota *sendquota.Store, username string) func(context.Context, sendquota.ConnectionKind, int) error {
	account := strings.ToLower(username)
	return func(ctx context.Context, kind sendquota.ConnectionKind, count int) error {
		return quota.AcquireConnection(ctx, account, kind, count)
	}
}
