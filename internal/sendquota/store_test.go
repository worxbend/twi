package sendquota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/paths"
)

// testStateFile is the state file name in dir, created private if missing
// and held open for the test, as a Store call holds its directory.
func testStateFile(t testing.TB, dir, name string) stateFile {
	t.Helper()
	held, err := openStateDir(dir, "test state directory must be private")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	return stateFile{held, name}
}

// A Store built over an injected environment keeps its journals under that
// environment's state directory, never the process's.
func TestNewEnvStoreUsesTheEnvStateDir(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	store := NewEnvStore(paths.FromEnviron([]string{"XDG_STATE_HOME=" + state}))
	if err := store.AcquireForRole(context.Background(), failFast("account", "channel")); err != nil {
		t.Fatalf("AcquireForRole = %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "twi", sendPermitNamespace)); err != nil {
		t.Fatalf("send journal not under the injected state dir: %v", err)
	}
}

func TestAccountJournalNameFoldsAccountCase(t *testing.T) {
	t.Parallel()
	lower := accountJournalName("viewer")
	if got := accountJournalName("Viewer"); got != lower {
		t.Fatalf("accountJournalName(Viewer) = %q, want %q", got, lower)
	}
	if got := accountJournalName("VIEWER"); got != lower {
		t.Fatalf("accountJournalName(VIEWER) = %q, want %q", got, lower)
	}

	store := testStore(t.TempDir())
	if err := store.AcquireForRole(context.Background(), failFast("Viewer", "alpha")); err != nil {
		t.Fatalf("AcquireForRole(Viewer) = %v", err)
	}
	if err := store.AcquireForRole(context.Background(), failFast("viewer", "alpha")); !errors.Is(err, ErrLimited) {
		t.Fatalf("AcquireForRole(viewer) = %v, want ErrLimited", err)
	}
}

func TestZeroAndNilStoreClockDefaultsToUTCNow(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]*Store{"nil": nil, "zero": {}} {
		before := time.Now().UTC()
		got := s.clock()
		after := time.Now().UTC()
		if got.Location() != time.UTC {
			t.Errorf("%s clock location = %v, want UTC", name, got.Location())
		}
		if got.Before(before) || got.After(after) {
			t.Errorf("%s clock = %v, want within [%v, %v]", name, got, before, after)
		}
	}
}
