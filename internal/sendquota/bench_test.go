package sendquota

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkReserveRoleAt measures one send permit: read, prune and rewrite
// the account journal with its two fsyncs. The clock advances two seconds a
// permit, so every permit is granted and about 15 stay in the window.
func BenchmarkReserveRoleAt(b *testing.B) {
	state := testStateFile(b, filepath.Join(b.TempDir(), "state"), accountJournalName("account"))
	now := fixedNow
	i := 0
	for b.Loop() {
		limit, err := reserveRoleAt(state, fmt.Sprintf("channel%d", i%50), RoleNormal, 0, now)
		if err != nil || limit != nil {
			b.Fatalf("permit %d: limit %v err %v", i, limit, err)
		}
		now = now.Add(2 * time.Second)
		i++
	}
}

// BenchmarkLeaseHeartbeat measures one heartbeat of a 100-room lease: the
// rewrite of the shared account journal under its lock that every lease
// repeats every five seconds.
func BenchmarkLeaseHeartbeat(b *testing.B) {
	lease, err := testStore(b.TempDir()).ReserveChannels(context.Background(), "account", leaseChannels("room", 100))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = lease.Close() })
	for b.Loop() {
		lease.mu.Lock()
		err := lease.saveChannels(context.Background(), lease.channels)
		lease.mu.Unlock()
		if err != nil {
			b.Fatal(err)
		}
	}
}
