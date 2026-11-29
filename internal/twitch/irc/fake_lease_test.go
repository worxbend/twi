package irc

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/sendquota"
)

// blockingLease is a leaseStore whose Add and Remove block until unblock is
// called or their context ends. It stands in for a lease waiting on another
// process's file lock or a slow fsync.
type blockingLease struct {
	release chan struct{}
	once    sync.Once
	// adding receives the channels of each Add as it starts to block.
	adding chan []string
	errors chan error

	mu      sync.Mutex
	removed []string
}

var _ leaseStore = (*blockingLease)(nil)

func newBlockingLease() *blockingLease {
	return &blockingLease{release: make(chan struct{}), adding: make(chan []string, 1), errors: make(chan error)}
}

// reserve is a channelReserver that hands out this lease.
func (l *blockingLease) reserve(context.Context, string, []string) (leaseStore, error) {
	return l, nil
}

func (l *blockingLease) unblock() { l.once.Do(func() { close(l.release) }) }

func (l *blockingLease) Add(ctx context.Context, channels []string) error {
	l.adding <- slices.Clone(channels)
	return l.wait(ctx)
}

func (l *blockingLease) Remove(ctx context.Context, channel string) error {
	l.mu.Lock()
	l.removed = append(l.removed, channel)
	l.mu.Unlock()
	return l.wait(ctx)
}

func (l *blockingLease) wait(ctx context.Context) error {
	select {
	case <-l.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *blockingLease) removals() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.removed)
}

func (l *blockingLease) Errors() <-chan error { return l.errors }
func (l *blockingLease) ReclaimedCount() int  { return 0 }
func (l *blockingLease) Close() error         { return nil }

// tempChannelLeases reserves channel leases under a per-test directory, so
// Connect never writes lease files into the real XDG state directory.
func tempChannelLeases(t *testing.T) channelReserver {
	t.Helper()
	// The Store creates its lease directory under the root itself, mode 0700,
	// as its private-dir check requires; t.TempDir is not private enough.
	return reserveLeases(sendquota.NewStore(t.TempDir(), nil).ReserveChannels)
}
