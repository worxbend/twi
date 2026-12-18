package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectionQuotaWindowBoundary(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	start := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	if delay, err := reserveConnectionAt(state, 20, start); err != nil || delay != 0 {
		t.Fatalf("initial delay %s err %v", delay, err)
	}
	if delay, err := reserveConnectionAt(state, 1, start.Add(10*time.Second-time.Nanosecond)); err != nil || delay != time.Nanosecond {
		t.Fatalf("before boundary delay %s err %v", delay, err)
	}
	if delay, err := reserveConnectionAt(state, 20, start.Add(10*time.Second)); err != nil || delay != 0 {
		t.Fatalf("boundary delay %s err %v", delay, err)
	}
}

func TestReserveConnectionAtSortsOutOfOrderTimestamps(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	start := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	permits := make([]time.Time, 20)
	for i := range 19 {
		permits[i] = start.Add(8 * time.Second)
	}
	// Place the earliest timestamp last to prove reserveConnectionAt sorts before indexing.
	permits[19] = start.Add(1 * time.Second)
	data, err := json.Marshal(permits)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJournal(state, data); err != nil {
		t.Fatal(err)
	}

	now := start.Add(9 * time.Second)
	delay, err := reserveConnectionAt(state, 1, now)
	if err != nil {
		t.Fatalf("reserveConnectionAt: %v", err)
	}
	if want := 2 * time.Second; delay != want {
		t.Fatalf("delay = %s, want %s", delay, want)
	}
}
func TestConnectionQuotaKindsRemainIndependent(t *testing.T) {
	store := testStore(t.TempDir())
	if err := store.AcquireConnection(context.Background(), "account", ConnectionJoins, 20); err != nil {
		t.Fatal(err)
	}
	if err := store.AcquireConnection(context.Background(), "account", ConnectionAuth, 20); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := store.AcquireConnection(deadline, "account", ConnectionJoins, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked join cancellation: %v", err)
	}
}
func TestConnectionQuotaProcessHelper(t *testing.T) {
	root := os.Getenv("TWI_CONNECTION_QUOTA_TEST_DIR")
	if root == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := testStore(root).AcquireConnection(ctx, "account", ConnectionJoins, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("child escaped parent reservations: %v", err)
	}
}
func TestConnectionQuotaSharesProcessReservations(t *testing.T) {
	root := t.TempDir()
	store := testStore(root)
	if err := store.AcquireConnection(context.Background(), "account", ConnectionJoins, 20); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestConnectionQuotaProcessHelper$")
	child.Env = append(os.Environ(), "TWI_CONNECTION_QUOTA_TEST_DIR="+root)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child %v %s", err, output)
	}
}
