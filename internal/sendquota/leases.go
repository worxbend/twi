package sendquota

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

var ErrChannelLimit = errors.New("account concurrent channel limit exceeded")
var ErrLeaseClosed = errors.New("channel lease closed")

const (
	leaseStaleAfter        = 30 * time.Second
	leaseHeartbeatInterval = 5 * time.Second
	leaseUpdateTimeout     = 3 * time.Second
	leaseNonceBytes        = 16
	leaseIDHexLength       = leaseNonceBytes * 2
	maxChannelLeases       = 1000
	leaseJournalLimit      = 1 << 20
)

var leaseJournal = journalFile{
	limit:     leaseJournalLimit,
	insecure:  "invalid private channel lease journal",
	oversized: "invalid private channel lease journal",
	invalid:   "invalid channel lease journal",
}

type channelLeaseRecord struct {
	ID        string    `json:"id"`
	PID       int       `json:"pid"`
	Channels  []string  `json:"channels"`
	Heartbeat time.Time `json:"heartbeat"`
}
type channelLeaseJournal struct {
	Leases []channelLeaseRecord `json:"leases"`
}

// ChannelLease reserves distinct account rooms across both IRC and EventSub readers.
// Dead process reservations survive for 30s. Live OS locks prevent false expiry
// during a paused process or a slow heartbeat, even when its timestamp is stale.
type ChannelLease struct {
	mu        sync.Mutex
	path, id  string
	now       func() time.Time
	channels  []string
	release   func()
	cancel    context.CancelFunc
	done      chan struct{}
	errors    chan error
	closed    bool
	reclaimed int
	closeOnce sync.Once
	closeErr  error
}

// ReserveChannels leases channels for account until Close. The lease counts
// against the account's room cap across every process sharing the Store.
func (s *Store) ReserveChannels(ctx context.Context, account string, channels []string) (*ChannelLease, error) {
	dir, err := s.dir(channelLeaseNamespace)
	if err != nil {
		return nil, err
	}
	if err := ensureStateDir(dir, "channel lease directory must be private"); err != nil {
		return nil, err
	}
	nonce := make([]byte, leaseNonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(nonce)
	path := accountJournalPath(dir, account)
	release, err := lock(ctx, path+"-"+id+".lease")
	if err != nil {
		return nil, err
	}
	lease := &ChannelLease{path: path, id: id, now: s.clock, release: release, errors: make(chan error, 1), done: make(chan struct{})}
	if err = lease.saveChannels(ctx, channels); err != nil {
		release()
		_ = os.Remove(path + "-" + id + ".lease")
		return nil, err
	}
	heartbeat, cancel := context.WithCancel(context.Background())
	lease.cancel = cancel
	go lease.heartbeat(heartbeat)
	return lease, nil
}
func (l *ChannelLease) Errors() <-chan error { return l.errors }
func (l *ChannelLease) Add(ctx context.Context, channels []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrLeaseClosed
	}
	return l.saveChannels(ctx, slices.Concat(l.channels, channels))
}
func (l *ChannelLease) Remove(ctx context.Context, channel string) error {
	channel = twitch.ChannelKey(channel)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrLeaseClosed
	}
	next := make([]string, 0, len(l.channels))
	for _, existing := range l.channels {
		if existing != channel {
			next = append(next, existing)
		}
	}
	return l.saveChannels(ctx, next)
}
func (l *ChannelLease) Close() error {
	l.closeOnce.Do(func() {
		if l.cancel != nil {
			l.cancel()
			<-l.done
		}
		ctx, stop := context.WithTimeout(context.Background(), leaseUpdateTimeout)
		defer stop()
		l.mu.Lock()
		defer l.mu.Unlock()
		l.closed = true
		l.closeErr = l.clearLease(ctx)
		if l.release != nil {
			l.release()
		}
		_ = os.Remove(l.path + "-" + l.id + ".lease")
	})
	return l.closeErr
}
func (l *ChannelLease) heartbeat(ctx context.Context) {
	defer close(l.done)
	ticker := time.NewTicker(leaseHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.mu.Lock()
			if l.closed {
				l.mu.Unlock()
				return
			}
			bounded, cancel := context.WithTimeout(ctx, leaseUpdateTimeout)
			err := l.saveChannels(bounded, l.channels)
			cancel()
			l.mu.Unlock()
			if err != nil {
				select {
				case l.errors <- err:
				default:
				}
				return
			}
		}
	}
}

func (l *ChannelLease) saveChannels(ctx context.Context, channels []string) error {
	canonical := canonicalizeChannels(channels)
	return l.mutateJournal(ctx, func(kept []channelLeaseRecord, now time.Time) ([]channelLeaseRecord, []string) {
		record := channelLeaseRecord{ID: l.id, PID: os.Getpid(), Channels: canonical, Heartbeat: now}
		return append(kept, record), canonical
	})
}

func (l *ChannelLease) clearLease(ctx context.Context) error {
	return l.mutateJournal(ctx, func(kept []channelLeaseRecord, _ time.Time) ([]channelLeaseRecord, []string) {
		return kept, nil
	})
}

func (l *ChannelLease) mutateJournal(ctx context.Context, next func([]channelLeaseRecord, time.Time) ([]channelLeaseRecord, []string)) error {
	release, err := lock(ctx, l.path+".lock")
	if err != nil {
		return err
	}
	defer release()
	journal, err := readLeaseJournal(l.path)
	if err != nil {
		return err
	}
	now := l.now()
	kept, reclaimedIDs, err := partitionLeases(l.path, l.id, journal.Leases, now)
	if err != nil {
		return err
	}
	kept, channels := next(kept, now)
	if countDistinctRooms(kept) > twitch.MaxJoinedChannels {
		return ErrChannelLimit
	}
	if len(kept) > maxChannelLeases {
		return localStateError{message: "channel lease instance capacity exceeded"}
	}
	if err = writeLeaseJournal(l.path, channelLeaseJournal{Leases: kept}); err != nil {
		return err
	}
	l.channels = channels
	l.reclaimed += len(reclaimedIDs)
	for _, id := range reclaimedIDs {
		_ = os.Remove(l.path + "-" + id + ".lease")
	}
	return nil
}

func partitionLeases(path, selfID string, leases []channelLeaseRecord, now time.Time) ([]channelLeaseRecord, []string, error) {
	kept := make([]channelLeaseRecord, 0, len(leases))
	var reclaimedIDs []string
	for _, record := range leases {
		if record.ID == selfID {
			continue
		}
		if now.Sub(record.Heartbeat) >= leaseStaleAfter {
			held, err := leaseLockHeld(path + "-" + record.ID + ".lease")
			if err != nil {
				return nil, nil, err
			}
			if !held {
				reclaimedIDs = append(reclaimedIDs, record.ID)
				continue
			}
		}
		kept = append(kept, record)
	}
	return kept, reclaimedIDs, nil
}

func canonicalizeChannels(channels []string) []string {
	canonical := make([]string, 0, len(channels))
	seen := make(map[string]bool, len(channels))
	for _, channel := range channels {
		channel = twitch.ChannelKey(channel)
		if channel != "" && !seen[channel] {
			seen[channel] = true
			canonical = append(canonical, channel)
		}
	}
	return canonical
}

func countDistinctRooms(leases []channelLeaseRecord) int {
	rooms := map[string]bool{}
	for _, record := range leases {
		for _, channel := range record.Channels {
			rooms[channel] = true
		}
	}
	return len(rooms)
}
func readLeaseJournal(path string) (channelLeaseJournal, error) {
	var journal channelLeaseJournal
	if err := leaseJournal.read(path, &journal); err != nil {
		return journal, err
	}
	if len(journal.Leases) > maxChannelLeases {
		return journal, localStateError{message: "channel lease journal capacity exceeded"}
	}
	for _, record := range journal.Leases {
		if len(record.ID) != leaseIDHexLength || len(record.Channels) > twitch.MaxJoinedChannels {
			return journal, localStateError{message: "invalid channel lease record"}
		}
		if _, err := hex.DecodeString(record.ID); err != nil {
			return journal, localStateError{message: "invalid channel lease identity"}
		}
	}
	return journal, nil
}
func writeLeaseJournal(path string, journal channelLeaseJournal) error {
	return leaseJournal.write(path, journal, "channel lease journal exceeds 1 MiB")
}

func (l *ChannelLease) ReclaimedCount() int { l.mu.Lock(); defer l.mu.Unlock(); return l.reclaimed }
