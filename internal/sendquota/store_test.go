package sendquota

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/paths"
)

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
