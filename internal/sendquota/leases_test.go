package sendquota

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func leaseChannels(prefix string, count int) []string {
	channels := make([]string, count)
	for i := range channels {
		channels[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return channels
}
func TestChannelLeasesShareDistinctAccountRooms(t *testing.T) {
	store := testStore(t.TempDir())
	ctx := context.Background()
	first, err := store.ReserveChannels(ctx, "account", leaseChannels("alpha", 70))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := store.ReserveChannels(ctx, "account", leaseChannels("beta", 30))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	duplicate, err := store.ReserveChannels(ctx, "account", []string{"alpha0"})
	if err != nil {
		t.Fatal(err)
	}
	defer duplicate.Close()
	if err = first.Add(ctx, []string{"new"}); !errors.Is(err, ErrChannelLimit) {
		t.Fatalf("101st room: %v", err)
	}
	if err = second.Remove(ctx, "beta29"); err != nil {
		t.Fatal(err)
	}
	if err = first.Add(ctx, []string{"new"}); err != nil {
		t.Fatalf("depart did not release room: %v", err)
	}
	if err = second.Close(); err != nil {
		t.Fatal(err)
	}
	if err = first.Add(ctx, leaseChannels("gamma", 29)); err != nil {
		t.Fatalf("closed reader did not release rooms: %v", err)
	}
	if err = first.Add(ctx, []string{"over"}); !errors.Is(err, ErrChannelLimit) {
		t.Fatalf("account room cap %v", err)
	}
}
func TestLiveLeaseCannotExpireWhenHeartbeatIsStale(t *testing.T) {
	store := testStore(t.TempDir())
	ctx := context.Background()
	lease, err := store.ReserveChannels(ctx, "account", leaseChannels("room", 100))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	journal, err := readLeaseJournal(lease.journal)
	if err != nil {
		t.Fatal(err)
	}
	journal.Leases[0].Heartbeat = fixedNow.Add(-time.Minute)
	if err = writeLeaseJournal(lease.journal, journal); err != nil {
		t.Fatal(err)
	}
	if extra, err := store.ReserveChannels(ctx, "account", []string{"extra"}); !errors.Is(err, ErrChannelLimit) {
		if extra != nil {
			extra.Close()
		}
		t.Fatalf("live stale heartbeat released account slots: %v", err)
	}
}
func TestDeadChannelLeaseKeepsConservativeGrace(t *testing.T) {
	root := t.TempDir()
	store := testStore(root)
	path := testStateFile(t, filepath.Join(root, channelLeaseNamespace), accountJournalName("account"))
	id := strings.Repeat("a", 32)
	for _, test := range []struct {
		age  time.Duration
		want error
	}{{29 * time.Second, ErrChannelLimit}, {31 * time.Second, nil}} {
		journal := channelLeaseJournal{Leases: []channelLeaseRecord{{ID: id, PID: 999999, Channels: leaseChannels("room", 100), Heartbeat: fixedNow.Add(-test.age)}}}
		if err := writeLeaseJournal(path, journal); err != nil {
			t.Fatal(err)
		}
		lease, err := store.ReserveChannels(context.Background(), "account", []string{"extra"})
		if !errors.Is(err, test.want) {
			t.Fatalf("age %s error %v", test.age, err)
		}
		if lease != nil {
			if lease.ReclaimedCount() != 1 {
				t.Fatal("stale reclaim not reported")
			}
			lease.Close()
		}
	}
}
func TestChannelLeaseProcessHelper(t *testing.T) {
	root := os.Getenv("TWI_CHANNEL_LEASE_TEST_DIR")
	if root == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if lease, err := testStore(root).ReserveChannels(ctx, "account", []string{"extra"}); !errors.Is(err, ErrChannelLimit) {
		if lease != nil {
			lease.Close()
		}
		t.Fatalf("child ignored active parent rooms: %v", err)
	}
}
func TestChannelLeasesSpanProcesses(t *testing.T) {
	root := t.TempDir()
	store := testStore(root)
	lease, err := store.ReserveChannels(context.Background(), "account", leaseChannels("room", 100))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestChannelLeaseProcessHelper$")
	child.Env = append(os.Environ(), "TWI_CHANNEL_LEASE_TEST_DIR="+root)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child %v: %s", err, output)
	}
}

// TestChannelLeaseCanonicalizesLikeChannelKey pins the lease journal's
// channel form (NET-017): " #ROOM0 " is the room "room0" already held, so it
// does not count as a 101st room.
func TestChannelLeaseCanonicalizesLikeChannelKey(t *testing.T) {
	store := testStore(t.TempDir())
	lease, err := store.ReserveChannels(context.Background(), "account", leaseChannels("room", 100))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := lease.Add(context.Background(), []string{" #ROOM0 "}); err != nil {
		t.Fatalf("held room counted as new: %v", err)
	}
}

func TestChannelLeaseRemoveCanonicalizesLikeChannelKey(t *testing.T) {
	store := testStore(t.TempDir())
	ctx := context.Background()
	lease, err := store.ReserveChannels(ctx, "account", leaseChannels("room", 100))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := lease.Remove(ctx, " #ROOM0 "); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := lease.Add(ctx, []string{"room100"}); err != nil {
		t.Fatalf("Add after canonicalized Remove failed: %v", err)
	}
}

// TestChannelLeaseRecordOverTheCapIsInvalid pins the journal check that no
// single record holds more than 100 rooms (NET-017).
func TestChannelLeaseRecordOverTheCapIsInvalid(t *testing.T) {
	root := t.TempDir()
	store := testStore(root)
	path := testStateFile(t, filepath.Join(root, channelLeaseNamespace), accountJournalName("account"))
	journal := channelLeaseJournal{Leases: []channelLeaseRecord{{ID: strings.Repeat("a", 32), PID: os.Getpid(), Channels: leaseChannels("room", 101), Heartbeat: fixedNow}}}
	if err := writeLeaseJournal(path, journal); err != nil {
		t.Fatal(err)
	}
	lease, err := store.ReserveChannels(context.Background(), "account", []string{"extra"})
	if lease != nil {
		lease.Close()
	}
	if err == nil || err.Error() != "invalid channel lease record" {
		t.Fatalf("oversized record: %v", err)
	}
}

func TestChannelLeaseConcurrentCloseReturnsSameError(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, channelLeaseNamespace, accountJournalName("account"))
	lease, err := testStore(root).ReserveChannels(context.Background(), "account", []string{"alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	const callers = 4
	start := make(chan struct{})
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			<-start
			errs[i] = lease.Close()
		})
	}
	close(start)
	wg.Wait()

	if errs[0] == nil {
		t.Fatal("Close err = nil on corrupted journal, want error")
	}
	for i := 1; i < callers; i++ {
		if errs[i] != errs[0] {
			t.Fatalf("concurrent Close caller %d err = %v, want same error %v", i, errs[i], errs[0])
		}
	}
	if _, err := os.Stat(path + "-" + lease.id + ".lease"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lease file still present after Close: %v", err)
	}
}

func TestChannelLeaseFailedUpdateLeavesReclaimedAndStaleFilesUntouched(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	lease, err := testStore(root).ReserveChannels(ctx, "account", []string{"alpha"})
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	staleID := strings.Repeat("b", 32)
	staleFile := filepath.Join(root, channelLeaseNamespace, accountJournalName("account")) + "-" + staleID + ".lease"
	if err := os.WriteFile(staleFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	journal, err := readLeaseJournal(lease.journal)
	if err != nil {
		t.Fatal(err)
	}
	journal.Leases = append(journal.Leases, channelLeaseRecord{
		ID: staleID, PID: 999999, Channels: []string{"stale"}, Heartbeat: fixedNow.Add(-31 * time.Second),
	})
	if err := writeLeaseJournal(lease.journal, journal); err != nil {
		t.Fatal(err)
	}

	if err := lease.Add(ctx, leaseChannels("over", 100)); !errors.Is(err, ErrChannelLimit) {
		t.Fatalf("Add over cap = %v, want ErrChannelLimit", err)
	}
	if got := lease.ReclaimedCount(); got != 0 {
		t.Fatalf("ReclaimedCount after failed update = %d, want 0", got)
	}
	if _, err := os.Stat(staleFile); err != nil {
		t.Fatalf("stale .lease file removed on failed update: %v", err)
	}

	if err := lease.Add(ctx, []string{"beta"}); err != nil {
		t.Fatalf("valid Add = %v", err)
	}
	if got := lease.ReclaimedCount(); got != 1 {
		t.Fatalf("ReclaimedCount after committed update = %d, want 1", got)
	}
	if _, err := os.Stat(staleFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale .lease file still present after committed update: %v", err)
	}
}
