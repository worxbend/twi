//go:build unix

package sendquota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

// TestPrivateStateMessages pins the messages for each private-file rule the
// quota, connection and lease state enforces (ADR 0013).
func TestPrivateStateMessages(t *testing.T) {
	ctx := context.Background()
	acquire := stateCall{sendPermitNamespace, func(s *Store) error { return s.AcquireForRole(ctx, failFast("user", "alpha")) }}
	connect := stateCall{connectionPermitNamespace, func(s *Store) error { return s.AcquireConnection(ctx, "user", ConnectionJoins, 1) }}
	reserve := stateCall{channelLeaseNamespace, func(s *Store) error {
		lease, err := s.ReserveChannels(ctx, "user", []string{"alpha"})
		if err == nil {
			_ = lease.Close()
		}
		return err
	}}
	tests := []struct {
		name    string
		prepare func(t *testing.T, dir string)
		run     stateCall
		want    string
	}{
		{"open quota directory", chmodDir(0o750), acquire, "quota directory must be private and not a symlink"},
		{"open connection directory", chmodDir(0o750), connect, "connection quota directory must be private"},
		{"open lease directory", chmodDir(0o750), reserve, "channel lease directory must be private"},
		{"open quota lock", fileInState(accountFile("user")+".lock", 0o644, ""), acquire, "quota lock must be private regular file"},
		{"open symlinked quota lock", symlinkInState(accountFile("user") + ".lock"), acquire, "quota lock must be private regular file"},
		{"open quota journal", fileInState(accountFile("user"), 0o644, ""), acquire, "quota journal must be private regular file"},
		{"oversized quota journal", fileInState(accountFile("user"), 0o600, strings.Repeat(" ", 65537)), acquire, "quota journal oversized"},
		{"corrupt quota journal", fileInState(accountFile("user"), 0o600, "{"), acquire, "invalid quota journal"},
		{"open connection journal", fileInState(accountFile("user")+"-joins", 0o644, ""), connect, "invalid private connection quota journal"},
		{"corrupt connection journal", fileInState(accountFile("user")+"-joins", 0o600, "{"), connect, "invalid connection quota journal"},
		{"open lease journal", fileInState(accountFile("user"), 0o644, ""), reserve, "invalid private channel lease journal"},
		{"corrupt lease journal", fileInState(accountFile("user"), 0o600, "{"), reserve, "invalid channel lease journal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tc.run.namespace)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.prepare(t, dir)
			err := tc.run.call(testStore(root))
			assertStateMessage(t, err, tc.want)
			assertLocalFailure(t, err)
			if strings.Contains(tc.name, "open ") {
				if !errors.Is(err, privatefs.ErrInsecure) {
					t.Fatalf("%s: errors.Is(err, privatefs.ErrInsecure) = false; err=%v", tc.name, err)
				}
			}
		})
	}
}

// TestStateThroughSymlinkedAncestor pins how state reached through a symlinked
// ancestor directory is judged (DATA-035, T-075): a symlink that only the
// user or root could have placed is followed; one in a group- or
// other-writable directory is not.
func TestStateThroughSymlinkedAncestor(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	shared := filepath.Join(root, "shared")
	for _, dir := range []string{real, shared} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	trusted := filepath.Join(root, "link")
	untrusted := filepath.Join(shared, "link")
	for _, link := range []string{trusted, untrusted} {
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
	}

	if err := testStore(filepath.Join(trusted, "quota")).AcquireForRole(context.Background(), failFast("user", "alpha")); err != nil {
		t.Fatalf("AcquireForRole through a trusted symlink = %v, want nil", err)
	}
	err := testStore(filepath.Join(untrusted, "refused")).AcquireForRole(context.Background(), failFast("user", "alpha"))
	assertStateMessage(t, err, "account state directory must not contain symlinks")
	if _, err := os.Lstat(filepath.Join(real, "refused")); !os.IsNotExist(err) {
		t.Fatalf("refused AcquireForRole created the state directory through the symlink: %v", err)
	}
}

// stateCall is one Store call and the namespace whose directory it uses.
type stateCall struct {
	namespace string
	call      func(s *Store) error
}

// accountFile is the state file name for account: the hex SHA-256 of it.
func accountFile(account string) string {
	hash := sha256.Sum256([]byte(account))
	return hex.EncodeToString(hash[:])
}

func chmodDir(mode os.FileMode) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
	}
}

func fileInState(name string, mode os.FileMode, content string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
}

// symlinkInState puts a symlink at name to a private regular file beside it,
// which the state directory's lock must not follow.
func symlinkInState(name string) func(t *testing.T, dir string) {
	return func(t *testing.T, dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "target"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func assertStateMessage(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

// localFailureError is the behaviour producer and cli match to classify a
// failure as local to this machine.
type localFailureError interface {
	error
	LocalFailure() bool
}

func assertLocalFailure(t *testing.T, err error) {
	t.Helper()
	local, ok := errors.AsType[localFailureError](err)
	if !ok || !local.LocalFailure() {
		t.Fatalf("error %v (%T) does not report LocalFailure() == true", err, err)
	}
}

func TestJournalFileMapReadError(t *testing.T) {
	t.Parallel()
	j := journalFile{limit: 64, insecure: "insecure journal", oversized: "oversized journal", invalid: "invalid journal"}

	tooLarge := j.mapReadError(fmt.Errorf("read: %w", privatefs.ErrTooLarge))
	assertStateMessage(t, tooLarge, "oversized journal")
	assertLocalFailure(t, tooLarge)
	if !errors.Is(tooLarge, privatefs.ErrTooLarge) {
		t.Fatalf("tooLarge lost privatefs.ErrTooLarge: %v", tooLarge)
	}

	insecure := j.mapReadError(fmt.Errorf("read: %w", privatefs.ErrInsecure))
	assertStateMessage(t, insecure, "insecure journal")
	assertLocalFailure(t, insecure)
	if !errors.Is(insecure, privatefs.ErrInsecure) {
		t.Fatalf("insecure lost privatefs.ErrInsecure: %v", insecure)
	}

	if got := j.mapReadError(context.Canceled); !errors.Is(got, context.Canceled) {
		t.Fatalf("mapReadError(context.Canceled) = %v, want context.Canceled", got)
	}
}

func TestJournalWriteCapacityErrorsAreLocalFailures(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "state")

	oversizedPermits := make([]permitRecord, 1200)
	for i := range oversizedPermits {
		oversizedPermits[i] = permitRecord{At: fixedNow, Channel: "alpha", Until: fixedNow.Add(time.Second), Role: RoleNormal}
	}
	err := (journal{Permits: oversizedPermits}).write(testStateFile(t, dir, "quota"))
	assertStateMessage(t, err, "quota journal capacity exceeded")
	assertLocalFailure(t, err)
	if !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("quota write capacity error lost ErrTooLarge: %v", err)
	}

	oversizedTimes := make([]time.Time, 3000)
	for i := range oversizedTimes {
		oversizedTimes[i] = fixedNow
	}
	err = connectionJournal.write(testStateFile(t, dir, "conn"), oversizedTimes, connectionJournal.oversized)
	assertStateMessage(t, err, "invalid private connection quota journal")
	assertLocalFailure(t, err)
	if !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("connection write capacity error lost ErrTooLarge: %v", err)
	}

	err = writeLeaseJournal(testStateFile(t, dir, "lease-big"), channelLeaseJournal{
		Leases: []channelLeaseRecord{{ID: strings.Repeat("a", leaseIDHexLength), PID: 1, Channels: []string{strings.Repeat("a", leaseJournalLimit)}, Heartbeat: fixedNow}},
	})
	assertStateMessage(t, err, "channel lease journal exceeds 1 MiB")
	assertLocalFailure(t, err)
	if !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("lease write capacity error lost ErrTooLarge: %v", err)
	}
}

func TestLeaseStructuralAndCapacityErrorsAreLocalFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		leases []channelLeaseRecord
		want   string
	}{
		{"bad lease record id length", []channelLeaseRecord{{ID: "short", PID: 1, Channels: []string{"alpha"}, Heartbeat: fixedNow}}, "invalid channel lease record"},
		{"non-hex lease identity", []channelLeaseRecord{{ID: strings.Repeat("z", leaseIDHexLength), PID: 1, Channels: []string{"alpha"}, Heartbeat: fixedNow}}, "invalid channel lease identity"},
		{"too many leases on read", makeLeaseRecords(maxChannelLeases + 1), "channel lease journal capacity exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			leases := testStateFile(t, dir, "leases")
			raw, err := json.Marshal(channelLeaseJournal{Leases: tc.leases})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "leases"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err = readLeaseJournal(leases)
			assertStateMessage(t, err, tc.want)
			assertLocalFailure(t, err)
		})
	}

	t.Run("instance capacity exceeded on save", func(t *testing.T) {
		root := t.TempDir()
		journal := testStateFile(t, filepath.Join(root, channelLeaseNamespace), accountJournalName("account"))
		if err := writeLeaseJournal(journal, channelLeaseJournal{Leases: makeLeaseRecords(maxChannelLeases)}); err != nil {
			t.Fatal(err)
		}
		lease, err := testStore(root).ReserveChannels(context.Background(), "account", []string{"alpha"})
		if lease != nil {
			_ = lease.Close()
		}
		assertStateMessage(t, err, "channel lease instance capacity exceeded")
		assertLocalFailure(t, err)
	})
}

func makeLeaseRecords(count int) []channelLeaseRecord {
	records := make([]channelLeaseRecord, count)
	for i := range count {
		records[i] = channelLeaseRecord{
			ID:        fmt.Sprintf("%032x", i+1),
			PID:       1,
			Channels:  []string{"alpha"},
			Heartbeat: fixedNow,
		}
	}
	return records
}
