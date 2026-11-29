package cli

import (
	"strings"
	"testing"
)

func TestHelp(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "--help")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0", run.code)
	}
	for _, want := range []string{"twi chat", "twi setup", "TWI_ENABLE_MOUSE", "TWI_AVATAR_MODE", "TWI_DEBUG_LOG"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("help output missing %q: %q", want, run.stdout)
		}
	}
	if run.stderr != "" {
		t.Fatalf("stderr = %q, want empty", run.stderr)
	}
}
