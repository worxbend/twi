package sendquota

import (
	"context"
	"encoding/json"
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

// fixedNow is the clock every deterministic test Store reads, in this
// process and in the helper processes it starts.
var fixedNow = time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)

func fixedClock() time.Time { return fixedNow }

// testStore is a Store under root on the fixed clock.
func testStore(root string) *Store { return NewStore(root, fixedClock) }

// retryAfter is the wait limit asks for; a nil limit, a recorded permit,
// asks for none.
func retryAfter(limit *LimitError) time.Duration {
	if limit == nil {
		return 0
	}
	return limit.RetryAfter
}

// failFast is a normal-role permit request that does not wait.
func failFast(account, channel string) Permit {
	return Permit{Account: account, Channel: channel, Role: RoleNormal, Policy: FailFast}
}

func TestSharedChannelPermitAndCancellation(t *testing.T) {
	store := testStore(t.TempDir())
	ctx := t.Context()
	if err := store.AcquireForRole(ctx, failFast("user", "alpha")); err != nil {
		t.Fatal(err)
	}
	if err := store.AcquireForRole(ctx, failFast("user", "alpha")); !errors.Is(err, ErrLimited) {
		t.Fatalf("second permit %v", err)
	}
	if err := store.AcquireForRole(ctx, failFast("user", "beta")); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	wait := Permit{Account: "user", Channel: "alpha", Role: RoleNormal, Policy: Wait}
	if err := store.AcquireForRole(deadline, wait); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation %v", err)
	}
}
func TestConcurrentReservationsShareLimit(t *testing.T) {
	store := testStore(t.TempDir())
	var group sync.WaitGroup
	success := make(chan bool, 10)
	for range 10 {
		group.Go(func() {
			success <- store.AcquireForRole(t.Context(), failFast("same-account", "alpha")) == nil
		})
	}
	group.Wait()
	close(success)
	count := 0
	for ok := range success {
		if ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("reserved %d concurrent permits", count)
	}
}

func TestQuotaGlobalWindowAndIndependentAccounts(t *testing.T) {
	store := testStore(t.TempDir())
	for i := range 20 {
		if err := store.AcquireForRole(t.Context(), failFast("account", fmt.Sprintf("channel%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AcquireForRole(t.Context(), failFast("account", "other")); !errors.Is(err, ErrLimited) {
		t.Fatalf("global permit: %v", err)
	}
	if err := store.AcquireForRole(t.Context(), failFast("different-account", "other")); err != nil {
		t.Fatal(err)
	}
}
func TestQuotaProcessHelper(t *testing.T) {
	root := os.Getenv("TWI_QUOTA_TEST_DIR")
	if root == "" {
		return
	}
	if err := testStore(root).AcquireForRole(t.Context(), failFast("account", "alpha")); !errors.Is(err, ErrLimited) {
		t.Fatalf("child must observe reservation: %v", err)
	}
}
func TestQuotaReservationsSpanProcesses(t *testing.T) {
	root := t.TempDir()
	if err := testStore(root).AcquireForRole(t.Context(), failFast("account", "alpha")); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestQuotaProcessHelper$")
	command.Env = append(os.Environ(), "TWI_QUOTA_TEST_DIR="+root)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("child %v: %s", err, output)
	}
}

func TestQuotaDeterministicWindowBoundaries(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), accountJournalName("account"))
	start := fixedNow
	for i := range 20 {
		if limit, err := reserveRoleAt(state, fmt.Sprintf("channel%d", i), RoleNormal, time.Second, start); err != nil || retryAfter(limit) != 0 {
			t.Fatalf("reserve %d delay %s err %v", i, retryAfter(limit), err)
		}
	}
	if limit, err := reserveRoleAt(state, "new-channel", RoleNormal, time.Second, start.Add(30*time.Second-time.Nanosecond)); err != nil || retryAfter(limit) != time.Nanosecond {
		t.Fatalf("window before boundary delay %s err %v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "new-channel", RoleNormal, time.Second, start.Add(30*time.Second)); err != nil || retryAfter(limit) != 0 {
		t.Fatalf("window boundary delay %s err %v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "new-channel", RoleNormal, time.Second, start.Add(31*time.Second-time.Nanosecond)); err != nil || retryAfter(limit) != time.Nanosecond {
		t.Fatalf("channel before boundary delay %s err %v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "new-channel", RoleNormal, time.Second, start.Add(31*time.Second)); err != nil || retryAfter(limit) != 0 {
		t.Fatalf("channel boundary delay %s err %v", retryAfter(limit), err)
	}
}

// TestStoreReadsItsInjectedClock pins that permits are judged by the Store's
// clock, not the wall clock: a permit stamped at fixedNow blocks a request at
// fixedNow and frees once the injected clock passes the one-second pace.
func TestStoreReadsItsInjectedClock(t *testing.T) {
	root := t.TempDir()
	now := fixedNow
	store := NewStore(root, func() time.Time { return now })
	if err := store.AcquireForRole(t.Context(), failFast("account", "alpha")); err != nil {
		t.Fatal(err)
	}
	if err := store.AcquireForRole(t.Context(), failFast("account", "alpha")); !errors.Is(err, ErrLimited) {
		t.Fatalf("same instant = %v, want ErrLimited", err)
	}
	now = fixedNow.Add(time.Second)
	if err := store.AcquireForRole(t.Context(), failFast("account", "alpha")); err != nil {
		t.Fatalf("after the pace = %v, want nil", err)
	}
}

func TestPermitRecordOmitsZeroExplicitUntil(t *testing.T) {
	t.Parallel()
	zeroRecord := permitRecord{
		Role:    RoleNormal,
		At:      fixedNow,
		Channel: "alpha",
		Until:   fixedNow.Add(time.Second),
	}
	raw, err := json.Marshal(zeroRecord)
	if err != nil {
		t.Fatalf("marshal zero ExplicitUntil: %v", err)
	}
	if strings.Contains(string(raw), "explicit_until") {
		t.Fatalf("zero ExplicitUntil was serialized: %s", raw)
	}

	explicitRecord := zeroRecord
	explicitRecord.ExplicitUntil = fixedNow.Add(5 * time.Second)
	rawExplicit, err := json.Marshal(explicitRecord)
	if err != nil {
		t.Fatalf("marshal explicit ExplicitUntil: %v", err)
	}
	if !strings.Contains(string(rawExplicit), `"explicit_until"`) {
		t.Fatalf("non-zero ExplicitUntil omitted: %s", rawExplicit)
	}
}

func TestAccountWindowDelaySortsOutOfOrderPermits(t *testing.T) {
	t.Parallel()
	recent := make([]time.Time, 20)
	for i := range 19 {
		recent[i] = fixedNow.Add(20 * time.Second)
	}
	// Earliest permit placed last; sorting picks it as the expiring slot.
	recent[19] = fixedNow.Add(5 * time.Second)
	now := fixedNow.Add(25 * time.Second)

	got := accountWindowDelay(recent, RoleNormal, now)
	if want := 10 * time.Second; got != want {
		t.Fatalf("accountWindowDelay = %s, want %s", got, want)
	}
}

func TestSendPermitCanonicalizesChannelKeys(t *testing.T) {
	t.Parallel()
	store := testStore(t.TempDir())
	ctx := t.Context()
	if err := store.AcquireForRole(ctx, failFast("user", " #Alpha ")); err != nil {
		t.Fatalf("initial permit: %v", err)
	}
	if err := store.AcquireForRole(ctx, failFast("user", "alpha")); !errors.Is(err, ErrLimited) {
		t.Fatalf("canonicalized spelling = %v, want ErrLimited", err)
	}

	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), accountJournalName("legacy"))
	legacy, err := json.Marshal(journal{
		Permits: []permitRecord{{At: fixedNow, Channel: " #LegacyRoom ", Until: fixedNow.Add(time.Second), Role: RoleNormal}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJournal(state, legacy); err != nil {
		t.Fatal(err)
	}
	limit, err := reserveRoleAt(state, "legacyroom", RoleNormal, time.Second, fixedNow)
	if err != nil || limit == nil || limit.Reason != ChannelPace {
		t.Fatalf("reserveRoleAt against legacy spelling = %v, %v; want ChannelPace limit", limit, err)
	}
}
