package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRoleBucketsCountAllMessages(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	now := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	for i := range 20 {
		if limit, err := reserveRoleAt(state, fmt.Sprintf("normal%d", i), RoleNormal, 0, now); err != nil || retryAfter(limit) != 0 {
			t.Fatalf("normal%d wait=%s err=%v", i, retryAfter(limit), err)
		}
	}
	if limit, err := reserveRoleAt(state, "other", RoleNormal, 0, now); err != nil || retryAfter(limit) != 30*time.Second {
		t.Fatalf("normal bucket wait=%s err=%v", retryAfter(limit), err)
	}
	for i := range 80 {
		if limit, err := reserveRoleAt(state, "own", RoleBroadcaster, 0, now); err != nil || retryAfter(limit) != 0 {
			t.Fatalf("privileged%d wait=%s err=%v", i, retryAfter(limit), err)
		}
	}
	for _, role := range []Role{RoleNormal, RoleModerator, RoleVIP, RoleBroadcaster} {
		if limit, err := reserveRoleAt(state, "new", role, 0, now); err != nil || retryAfter(limit) != 30*time.Second {
			t.Fatalf("role=%s wait=%s err=%v", role, retryAfter(limit), err)
		}
	}
	if limit, err := reserveRoleAt(state, "own", RoleVIP, 0, now.Add(30*time.Second-time.Nanosecond)); err != nil || retryAfter(limit) != time.Nanosecond {
		t.Fatalf("before reset wait=%s err=%v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "own", RoleVIP, 0, now.Add(30*time.Second)); err != nil || retryAfter(limit) != 0 {
		t.Fatalf("reset wait=%s err=%v", retryAfter(limit), err)
	}
}

func TestNormalBucketAlsoCountsPrivilegedPermits(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	now := time.Now().UTC()
	for range 20 {
		if limit, err := reserveRoleAt(state, "own", RoleModerator, 0, now); err != nil || retryAfter(limit) != 0 {
			t.Fatal(retryAfter(limit), err)
		}
	}
	if limit, err := reserveRoleAt(state, "normal", RoleNormal, 0, now); err != nil || retryAfter(limit) != 30*time.Second {
		t.Fatalf("normal ignored privilege permits: %s %v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "own", RoleModerator, 0, now); err != nil || retryAfter(limit) != 0 {
		t.Fatal(retryAfter(limit), err)
	}
}

func TestRoleChannelPacingAndExplicitIntervals(t *testing.T) {
	now := time.Now().UTC()
	for _, role := range []Role{RoleBroadcaster, RoleModerator, RoleVIP} {
		t.Run(string(role), func(t *testing.T) {
			state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
			if limit, err := reserveRoleAt(state, "alpha", RoleNormal, 0, now); err != nil || retryAfter(limit) != 0 {
				t.Fatal(retryAfter(limit), err)
			}
			if limit, err := reserveRoleAt(state, "alpha", role, 0, now); err != nil || retryAfter(limit) != 0 {
				t.Fatalf("privilege not exempt: %s %v", retryAfter(limit), err)
			}
			if limit, err := reserveRoleAt(state, "alpha", RoleNormal, 0, now.Add(time.Second-time.Nanosecond)); err != nil || retryAfter(limit) != time.Nanosecond {
				t.Fatalf("normal exemption leaked: %s %v", retryAfter(limit), err)
			}
			if limit, err := reserveRoleAt(state, "alpha", role, 5*time.Second, now.Add(time.Second)); err != nil || retryAfter(limit) != 4*time.Second {
				t.Fatalf("caller interval relaxed: %s %v", retryAfter(limit), err)
			}
			if limit, err := reserveRoleAt(state, "alpha", role, 2*time.Second, now.Add(2*time.Second)); err != nil || retryAfter(limit) != 0 {
				t.Fatal(retryAfter(limit), err)
			}
			if limit, err := reserveRoleAt(state, "alpha", RoleBroadcaster, 0, now.Add(3*time.Second)); err != nil || retryAfter(limit) != time.Second {
				t.Fatalf("prior caller interval lost: %s %v", retryAfter(limit), err)
			}
		})
	}
}

func TestLegacyJournalCooldownAndUnknownRoleFailClosed(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	now := time.Now().UTC()
	data, err := json.Marshal(journal{Permits: []permitRecord{{At: now, Channel: "alpha", Until: now.Add(5 * time.Second)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = writeJournal(state, data); err != nil {
		t.Fatal(err)
	}
	if limit, err := reserveRoleAt(state, "alpha", RoleVIP, 0, now); err != nil || retryAfter(limit) != 5*time.Second {
		t.Fatalf("legacy cooldown lost %s %v", retryAfter(limit), err)
	}
	if _, err := reserveRoleAt(state, "beta", Role("claimed-admin"), 0, now); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, err := reserveRoleAt(state, "beta", RoleVIP, -time.Second, now); err == nil {
		t.Fatal("negative interval accepted")
	}
}

func TestMixedRoleProcessHelper(t *testing.T) {
	root := os.Getenv("TWI_ROLE_QUOTA_DIR")
	if root == "" {
		return
	}
	store := testStore(root)
	vip := Permit{Account: "mixed-account", Channel: "own", Role: RoleVIP, Policy: FailFast}
	for i := range 80 {
		if err := store.AcquireForRole(context.Background(), vip); err != nil {
			t.Fatalf("privileged%d: %v", i, err)
		}
	}
	if err := store.AcquireForRole(context.Background(), vip); !errors.Is(err, ErrLimited) {
		t.Fatalf("privileged overflow: %v", err)
	}
	if err := store.AcquireForRole(context.Background(), failFast("mixed-account", "normal")); !errors.Is(err, ErrLimited) {
		t.Fatalf("normal overflow: %v", err)
	}
}
func TestMixedRoleReservationsRemainSharedAfterProcessExit(t *testing.T) {
	root := t.TempDir()
	store := testStore(root)
	for i := range 20 {
		if err := store.AcquireForRole(context.Background(), failFast("mixed-account", fmt.Sprintf("channel%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	child := exec.Command(os.Args[0], "-test.run=^TestMixedRoleProcessHelper$")
	child.Env = append(os.Environ(), "TWI_ROLE_QUOTA_DIR="+root)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child %v: %s", err, output)
	}
	own := Permit{Account: "mixed-account", Channel: "own", Role: RoleBroadcaster, Policy: FailFast}
	if err := store.AcquireForRole(context.Background(), own); !errors.Is(err, ErrLimited) {
		t.Fatalf("exited child permits lost: %v", err)
	}
	if err := store.AcquireForRole(context.Background(), failFast("separate-account", "normal")); err != nil {
		t.Fatal(err)
	}
}

func TestMixedBucketWaitUsesRequiredExpiryCount(t *testing.T) {
	state := testStateFile(t, filepath.Join(t.TempDir(), "state"), "permits")
	start := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	for i := range 100 {
		if limit, err := reserveRoleAt(state, "own", RoleBroadcaster, 0, start.Add(time.Duration(i)*100*time.Millisecond)); err != nil || retryAfter(limit) != 0 {
			t.Fatal(retryAfter(limit), err)
		}
	}
	now := start.Add(10 * time.Second)
	if limit, err := reserveRoleAt(state, "normal", RoleNormal, 0, now); err != nil || retryAfter(limit) != 28*time.Second {
		t.Fatalf("normal must await81 expiries: %s %v", retryAfter(limit), err)
	}
	if limit, err := reserveRoleAt(state, "own", RoleVIP, 0, now); err != nil || retryAfter(limit) != 20*time.Second {
		t.Fatalf("privileged must await1 expiry: %s %v", retryAfter(limit), err)
	}
}
